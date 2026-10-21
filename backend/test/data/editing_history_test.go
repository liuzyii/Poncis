package data_test

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"poncis/backend/internal/biz"
	"poncis/backend/internal/biz/editing"
	editingdata "poncis/backend/internal/data/postgres/editing"
)

// verifyEditingHistorySnapshotsAndRetention keeps the unique retention, byline and current-value
// coverage: translation and proofreading records are independent append-only lists, each retains
// the newest five records of one source, and the newest record is the current value.
func verifyEditingHistorySnapshotsAndRetention(t *testing.T, ctx context.Context, pool *pgxpool.Pool) {
	t.Helper()
	execute := func(statement string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, statement, args...); err != nil {
			t.Fatal(err)
		}
	}
	actorID, teamID, setID, projectID, pageID := fixtureID(), fixtureID(), fixtureID(), fixtureID(), fixtureID()
	execute(`INSERT INTO usr(id,name,email,password_hash) VALUES($1,'Original editor',$2,'synthetic')`, actorID, fmt.Sprintf("records-%d@example.invalid", actorID))
	execute(`INSERT INTO team(id,name) VALUES($1,'records team')`, teamID)
	seedWork(t, ctx, pool, setID, teamID, "records work", "ja", "zh-CN")
	execute(`INSERT INTO project(id,project_set_id,name) VALUES($1,$2,'records chapter')`, projectID, setID)
	execute(`INSERT INTO page(id,project_id,name,display_name,kind) VALUES($1,$2,'page.txt','page','text')`, pageID, projectID)
	repository, err := editingdata.NewEditingRepository(pool)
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
		PageID: pageID, Source: editing.Source{Raw: "原文", Order: 1},
	})
	if err != nil {
		t.Fatal(err)
	}
	readTranslations := func() []editing.Translation {
		t.Helper()
		var count int
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM translation WHERE source_id=$1`, original.ID).Scan(&count); err != nil || count != 5 {
			t.Fatalf("database retained %d translation records, want 5: %v", count, err)
		}
		records, err := repository.Translations(ctx, original.ID)
		if err != nil || len(records) != 5 {
			t.Fatalf("translation record read: %+v, %v", records, err)
		}
		for index := 1; index < len(records); index++ {
			if records[index-1].ID <= records[index].ID {
				t.Fatal("saved records must be returned newest first by record ID")
			}
		}
		return records
	}
	var saved editing.Translation
	for index := 1; index <= 7; index++ {
		saved, err = saveTestTranslation(t, ctx, service, actor, projectID, pageID, original.ID, fmt.Sprintf("译文 %d", index))
		if err != nil {
			t.Fatal(err)
		}
	}
	records := readTranslations()
	if records[0].ID != saved.ID || records[0].CreatorName != "Original editor" || records[0].ProjectID != projectID {
		t.Fatalf("newest saved record is not current or lost its byline: %+v", records[0])
	}
	for index, content := range []string{"译文 7", "译文 6", "译文 5", "译文 4", "译文 3"} {
		if records[index].Content != content || records[index].ProjectID != projectID {
			t.Fatalf("latest five translation records lost: %+v", records)
		}
	}
	// The byline is the account name at this transaction; renaming the account never rewrites a
	// saved record.
	execute(`UPDATE usr SET name='Proofreader' WHERE id=$1`, actorID)
	latest, err := saveTestTranslation(t, ctx, service, actor, projectID, pageID, original.ID, "最新译文")
	if err != nil {
		t.Fatal(err)
	}
	records = readTranslations()
	if records[0].ID != latest.ID || records[0].Content != "最新译文" || records[0].CreatorName != "Proofreader" {
		t.Fatalf("rename was not captured at the transaction boundary: %+v", records)
	}
	if records[1].CreatorName != "Original editor" || records[4].Content != "译文 4" {
		t.Fatalf("retention or earlier byline changed: %+v", records)
	}
	// An empty saved text is still the current value: the newest record is selected first and its
	// content only inspected afterwards.
	cleared, err := saveTestTranslation(t, ctx, service, actor, projectID, pageID, original.ID, "")
	if err != nil {
		t.Fatal(err)
	}
	records = readTranslations()
	if records[0].ID != cleared.ID || records[0].Content != "" {
		t.Fatalf("an empty saved text must remain current: %+v", records)
	}
	// Restoring appends a new record with this operation's author and leaves the older record alone.
	previous := records[3]
	restored, err := service.RestoreTranslation(ctx, actor, editing.RestoreTranslationCommand{SourceID: original.ID, RecordID: previous.ID})
	if err != nil {
		t.Fatal(err)
	}
	if restored.ID == previous.ID || restored.Content != previous.Content || restored.CreatedBy == nil || *restored.CreatedBy != actorID {
		t.Fatalf("restore must append a newly attributed record: %+v", restored)
	}
	records = readTranslations()
	if records[0].ID != restored.ID || records[0].Content != previous.Content || records[4].ID != previous.ID || records[4].Content != previous.Content {
		t.Fatalf("restore rewrote or lost the saved record: %+v", records)
	}
	// A record of another source can never be restored through this source.
	otherSource, err := documents.AddSource(ctx, actor, editing.SourceDraft{
		PageID: pageID, Source: editing.Source{Raw: "另一行", Order: 2},
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = service.RestoreTranslation(ctx, actor, editing.RestoreTranslationCommand{SourceID: otherSource.ID, RecordID: previous.ID})
	var failure *biz.Error
	if !errors.As(err, &failure) || failure.Code != biz.CodeNotFound {
		t.Fatalf("restore accepted a record of another source: %v", err)
	}

	// Proofreading records are an independent append-only list with the same retention rule.
	var proof editing.Proof
	for index := 1; index <= 7; index++ {
		proof, err = saveTestProof(t, ctx, service, actor, projectID, pageID, original.ID, fmt.Sprintf("校对 %d", index))
		if err != nil {
			t.Fatal(err)
		}
	}
	var proofCount int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM proof WHERE source_id=$1`, original.ID).Scan(&proofCount); err != nil || proofCount != 5 {
		t.Fatalf("database retained %d proof records, want 5: %v", proofCount, err)
	}
	proofs, err := service.Proofs(ctx, original.ID)
	if err != nil || len(proofs) != 5 || proofs[0].ID != proof.ID || proofs[0].CreatorName != "Proofreader" {
		t.Fatalf("proof record read: %+v, %v", proofs, err)
	}
	for index, content := range []string{"校对 7", "校对 6", "校对 5", "校对 4", "校对 3"} {
		if proofs[index].Content != content {
			t.Fatalf("latest five proof records lost: %+v", proofs)
		}
	}
	readProof, found := savedProofByID(proofs, proof.ID)
	if !found || readProof.Content != "校对 7" || readProof.CreatedBy == nil || *readProof.CreatedBy != actorID {
		t.Fatalf("current proof read: %+v, %v", readProof, found)
	}
	restoreProof := proofs[3]
	restoredProof, err := service.RestoreProof(ctx, actor, editing.RestoreProofCommand{SourceID: original.ID, RecordID: restoreProof.ID})
	if err != nil || restoredProof.ID == restoreProof.ID || restoredProof.Content != "校对 4" || restoredProof.CreatedBy == nil || *restoredProof.CreatedBy != actorID {
		t.Fatalf("proof restore must append a newly attributed record: %+v, %v", restoredProof, err)
	}
	// Proofreading never writes back to the translation.
	records = readTranslations()
	if records[0].Content != previous.Content {
		t.Fatalf("proofreading changed the current translation: %+v", records[0])
	}
	// Page detail mounts the newest saved texts of every line with batched reads.
	sources, err := repository.PageSources(ctx, pageID)
	if err != nil || len(sources) != 2 {
		t.Fatalf("page detail read: %+v, %v", sources, err)
	}
	for _, source := range sources {
		if source.ID != original.ID {
			continue
		}
		if source.Translation == nil || source.Translation.Content != previous.Content || source.Proof == nil || source.Proof.Content != "校对 4" {
			t.Fatalf("page detail did not mount the current saved texts: %+v", source)
		}
	}
}
