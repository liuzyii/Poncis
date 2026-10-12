package data

import (
	"context"
	"fmt"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"poncis/backend/internal/biz"
	"poncis/backend/internal/biz/editing"
)

func verifyEditingHistorySnapshotsAndRetention(t *testing.T, ctx context.Context, pool *pgxpool.Pool) {
	t.Helper()
	execute := func(statement string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, statement, args...); err != nil {
			t.Fatal(err)
		}
	}
	actorID, teamID, setID, projectID, fileID, versionID := fixtureID(), fixtureID(), fixtureID(), fixtureID(), fixtureID(), fixtureID()
	execute(`INSERT INTO users(id,name,email,password_hash) VALUES($1,'Original editor',$2,'synthetic')`, actorID, fmt.Sprintf("history-%d@example.invalid", actorID))
	execute(`INSERT INTO teams(id,name) VALUES($1,'history team')`, teamID)
	execute(`INSERT INTO project_sets(id,team_id,name,source_language,target_language) VALUES($1,$2,'history work','ja','zh-CN')`, setID, teamID)
	execute(`INSERT INTO projects(id,project_set_id,name) VALUES($1,$2,'history chapter')`, projectID, setID)
	execute(`INSERT INTO files(id,project_id,name,display_name,kind) VALUES($1,$2,'page.txt','page','text')`, fileID, projectID)
	execute(`INSERT INTO file_versions(id,file_id,project_id,version_no) VALUES($1,$2,$3,1)`, versionID, fileID, projectID)
	execute(`UPDATE files SET active_version_id=$1 WHERE id=$2`, versionID, fileID)
	var targetID int64
	if err := pool.QueryRow(ctx, `SELECT id FROM targets WHERE project_id=$1`, projectID).Scan(&targetID); err != nil {
		t.Fatal(err)
	}
	repository, err := NewEditingRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	service, err := editing.NewService(repository)
	if err != nil {
		t.Fatal(err)
	}
	documents, err := editing.NewDocumentService(repository)
	if err != nil {
		t.Fatal(err)
	}
	actor := biz.Actor{ID: actorID}
	original, err := documents.AddSource(ctx, actor, editing.SourceDraft{
		VersionID: versionID, Source: editing.Source{Content: "原文", OrderKey: 1},
	})
	if err != nil {
		t.Fatal(err)
	}
	history, err := repository.SourceHistory(ctx, original.ID)
	if err != nil || len(history) != 1 || history[0].EditorName != "Original editor" {
		t.Fatalf("document creation did not capture the editor name: %+v, %v", history, err)
	}
	// Capture the name at the transaction boundary, not independently for each append.
	err = repository.Within(ctx, actorID, func(writer editing.Writer) error {
		if _, err := writer.(*editingWriter).tx.Exec(ctx, `UPDATE users SET name='Renamed editor' WHERE id=$1`, actorID); err != nil {
			return err
		}
		for _, content := range []string{"同事务一", "同事务二"} {
			var err error
			original, err = editing.EditSource(ctx, writer, editing.EditSourceCommand{
				ID: original.ID, Patch: editing.SourcePatch{ExpectedVersion: original.Version, Content: &content},
			})
			if err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	history, err = repository.SourceHistory(ctx, original.ID)
	if err != nil || len(history) != 3 {
		t.Fatalf("same-transaction history: %+v, %v", history, err)
	}
	for _, revision := range history {
		if revision.EditorName != "Original editor" {
			t.Fatalf("rename changed a captured history byline: %+v", revision)
		}
	}
	for index := 4; index <= 8; index++ {
		content := fmt.Sprintf("原文 %d", index)
		original, err = service.EditSource(ctx, actor, editing.EditSourceCommand{
			ID: original.ID, Patch: editing.SourcePatch{ExpectedVersion: original.Version, Content: &content},
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	var sourceCount int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM source_history WHERE source_id=$1`, original.ID).Scan(&sourceCount); err != nil || sourceCount != 5 {
		t.Fatalf("database retained %d original revisions, want 5: %v", sourceCount, err)
	}
	history, err = repository.SourceHistory(ctx, original.ID)
	if err != nil || len(history) != 5 {
		t.Fatalf("original history read: %+v, %v", history, err)
	}
	for index, revision := range history {
		wantVersion := original.Version - 4 + int64(index)
		if revision.SourceVersion == nil || *revision.SourceVersion != wantVersion || revision.EditorName != "Renamed editor" {
			t.Fatalf("original retention lost current snapshot or attribution: %+v", revision)
		}
		if index > 0 && history[index-1].ID >= revision.ID {
			t.Fatal("original history must be returned oldest first by insertion ID")
		}
	}
	if history[4].Content != original.Content {
		t.Fatal("latest original snapshot is missing")
	}
	var current editing.Translation
	for index := 1; index <= 7; index++ {
		current, err = service.SaveTranslation(ctx, actor, editing.SaveTranslationCommand{
			SourceID: original.ID, TargetID: targetID, Content: fmt.Sprintf("译文 %d", index),
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	assertTranslationHistory := func() []editing.TranslationRevision {
		t.Helper()
		var count int
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM translation_history WHERE translation_id=$1`, current.ID).Scan(&count); err != nil || count != 5 {
			t.Fatalf("database retained %d translation revisions, want 5: %v", count, err)
		}
		revisions, err := repository.TranslationHistory(ctx, current.ID)
		if err != nil || len(revisions) != 5 {
			t.Fatalf("translation history read: %+v, %v", revisions, err)
		}
		for index, revision := range revisions {
			wantVersion := current.Version - 4 + int64(index)
			if revision.TranslationVersion == nil || *revision.TranslationVersion != wantVersion {
				t.Fatalf("latest five translation versions lost: %+v", revisions)
			}
			if index > 0 && revisions[index-1].ID >= revision.ID {
				t.Fatal("translation history must be returned oldest first by insertion ID")
			}
		}
		latest := revisions[4]
		if latest.Content != current.Content || latest.Selected == nil || *latest.Selected != current.Selected {
			t.Fatalf("current translation snapshot missing: %+v", latest)
		}
		return revisions
	}
	assertTranslationHistory()
	execute(`UPDATE users SET name='Proofreader' WHERE id=$1`, actorID)
	current, err = service.Proofread(ctx, actor, editing.ProofreadCommand{
		ID: current.ID, ExpectedVersion: current.Version, Selected: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	revisions := assertTranslationHistory()
	if revisions[3].EditorName != "Renamed editor" || revisions[4].EditorName != "Proofreader" {
		t.Fatal("proofreading must snapshot the new name without changing old revisions")
	}
	restoreID, restoreContent := revisions[0].ID, revisions[0].Content
	current, err = service.RestoreTranslation(ctx, actor, editing.RestoreTranslationCommand{
		ID: current.ID, HistoryID: restoreID,
	})
	if err != nil {
		t.Fatal(err)
	}
	revisions = assertTranslationHistory()
	if current.Content != restoreContent || current.Selected || revisions[4].EditorName != "Proofreader" {
		t.Fatal("restoration must append the current unapproved snapshot with the current name")
	}
	var restoredOldIDExists bool
	if err := pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM translation_history WHERE id=$1)`, restoreID).Scan(&restoredOldIDExists); err != nil || restoredOldIDExists {
		t.Fatal("restoration did not replace the oldest retained revision", err)
	}
}
