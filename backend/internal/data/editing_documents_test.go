package data

import (
	"context"
	"errors"
	"poncis/backend/internal/biz"
	"poncis/backend/internal/biz/editing"
	"strconv"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// This acceptance exercises the whole document lifecycle on the disposable single-connection DB.
func verifyDocuments(t *testing.T, ctx context.Context, pool *pgxpool.Pool, actorID int64, chapterID int64, targetID int64) {
	t.Helper()
	repo, err := NewEditingRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	service, err := editing.NewDocumentService(repo)
	if err != nil {
		t.Fatal(err)
	}
	actor := biz.Actor{ID: actorID}
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	reject := func(err error, code biz.Code) {
		t.Helper()
		var failure *biz.Error
		if !errors.As(err, &failure) || failure.Code != code {
			t.Fatalf("expected %s: %v", code, err)
		}
	}
	_, err = service.CreateFile(ctx, actor, editing.FileDraft{ProjectID: chapterID, Name: "documents", Kind: "folder"})
	reject(err, biz.CodeInvalid)
	// Historical directory rows are injected only as a compatibility fixture; document commands
	// create flat pages and never offer a folder or a directory move.
	folder := editing.File{ID: fixtureID(), ProjectID: chapterID, Name: "documents", Kind: "folder", Version: 1}
	exec(`INSERT INTO files(id,project_id,name,display_name,kind) VALUES($1,$2,$3,$3,'folder')`, folder.ID, chapterID, folder.Name)
	child, err := service.CreateFile(ctx, actor, editing.FileDraft{ProjectID: chapterID, Name: "page.txt", Kind: "text"})
	if err != nil {
		t.Fatal(err)
	}
	exec(`UPDATE files SET parent_id=$1 WHERE id=$2`, folder.ID, child.ID)
	old, err := service.NewVersion(ctx, actor, editing.VersionDraft{FileID: child.ID, ExpectedVersion: child.Version})
	if err != nil || old.VersionNo != 1 {
		t.Fatal(old, err)
	}
	if old.CreatedAt == nil {
		t.Fatal("new page timestamp missing")
	}
	exec(`UPDATE file_versions SET created_at=NULL WHERE id=$1`, old.ID)
	nullable, err := repo.FileVersion(ctx, old.ID)
	if err != nil || nullable.CreatedAt != nil {
		t.Fatal("NULL timestamp lost", nullable, err)
	}
	original, err := service.AddSource(ctx, actor, editing.SourceDraft{VersionID: old.ID, Source: editing.Source{Content: "original", OrderKey: 1}})
	if err != nil || original.Version != 1 || original.TextVersion != 1 {
		t.Fatal(original, err)
	}
	missingTarget := fixtureID()
	_, err = service.AddComment(ctx, actor, editing.CommentDraft{SourceID: original.ID, Content: "wrong target", TargetID: &missingTarget})
	reject(err, biz.CodeNotFound)
	note, err := service.AddComment(ctx, actor, editing.CommentDraft{SourceID: original.ID, Content: "note", TargetID: &targetID})
	if err != nil || note.UserID == nil || *note.UserID != actorID {
		t.Fatal(note, err)
	}
	note, err = service.EditComment(ctx, actor, note, editing.CommentEdit{ID: note.ID, Content: "edited", ExpectedVersion: note.Version})
	if err != nil || note.Version != 2 {
		t.Fatal(note, err)
	}
	_, err = service.SetNoText(ctx, actor, editing.NoTextCommand{VersionID: old.ID, NoText: true, ExpectedVersion: 2})
	reject(err, biz.CodeInvalid)
	current, err := repo.File(ctx, child.ID)
	if err != nil {
		t.Fatal(err)
	}
	fresh, err := service.NewVersion(ctx, actor, editing.VersionDraft{FileID: child.ID, ExpectedVersion: current.Version})
	if err != nil || fresh.VersionNo != 2 || fresh.PreviousVersionID == nil || *fresh.PreviousVersionID != old.ID {
		t.Fatal(fresh, err)
	}
	_, err = service.EditComment(ctx, actor, note, editing.CommentEdit{ID: note.ID, Content: "historical write", ExpectedVersion: note.Version})
	reject(err, biz.CodeConflict)
	_, err = service.AddSource(ctx, actor, editing.SourceDraft{VersionID: old.ID, Source: editing.Source{Content: "historical write"}})
	reject(err, biz.CodeConflict)
	current, err = repo.File(ctx, child.ID)
	if err != nil {
		t.Fatal(err)
	}
	current, err = service.Activate(ctx, actor, editing.Activation{FileID: child.ID, VersionID: old.ID, ExpectedVersion: current.Version})
	if err != nil || current.ParentID == nil || *current.ParentID != folder.ID || current.ActiveVersionID == nil || *current.ActiveVersionID != old.ID {
		t.Fatal(current, err)
	}
	progress, err := service.Progress(ctx, editing.ProgressQuery{ProjectID: chapterID, TargetID: targetID, FileID: &folder.ID})
	if err != nil || progress.RequiredCount != 1 {
		t.Fatal(progress, err)
	}
	// Existing archived rows remain readable during the compatibility period; the API no longer
	// offers per-file archival or restoration.
	exec(`UPDATE files SET archived=true WHERE id=$1`, folder.ID)
	progress, err = service.Progress(ctx, editing.ProgressQuery{ProjectID: chapterID, TargetID: targetID, FileID: &folder.ID})
	if err != nil || progress.RequiredCount != 0 {
		t.Fatal("archived subtree counted", progress, err)
	}
	_, err = service.EditComment(ctx, actor, note, editing.CommentEdit{ID: note.ID, Content: "archived write", ExpectedVersion: note.Version})
	reject(err, biz.CodeConflict)
	exec(`UPDATE files SET archived=false WHERE id=$1`, folder.ID)
	_, err = service.EditComment(ctx, actor, note, editing.CommentEdit{ID: note.ID, ExpectedVersion: note.Version, Remove: true})
	if err != nil {
		t.Fatal(err)
	}
	comments, err := service.Comments(ctx, original.ID)
	if err != nil || len(comments) != 0 || comments == nil {
		t.Fatal(comments, err)
	}
	exec(`CREATE FUNCTION app.test_reject_document_notify() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN IF NEW.object_id='` + strconv.FormatInt(original.ID, 10) + `' THEN RAISE EXCEPTION 'synthetic final document failure' USING ERRCODE='23514'; END IF; RETURN NEW; END $$`)
	exec(`CREATE TRIGGER test_reject_document_notify BEFORE INSERT ON outbox FOR EACH ROW EXECUTE FUNCTION app.test_reject_document_notify()`)
	// AddComment notifies its new identity. Editing notifies the original identity and must roll back.
	note, err = service.AddComment(ctx, actor, editing.CommentDraft{SourceID: original.ID, Content: "rollback note"})
	if err != nil {
		t.Fatal(err)
	}
	_, err = service.EditComment(ctx, actor, note, editing.CommentEdit{ID: note.ID, Content: "must not persist", ExpectedVersion: note.Version})
	if err == nil {
		t.Fatal("final notification failure accepted")
	}
	saved, err := repo.Comment(ctx, note.ID)
	if err != nil || saved.Content != note.Content || saved.Version != note.Version {
		t.Fatal("failed edit leaked", saved, err)
	}
	exec(`DROP TRIGGER test_reject_document_notify ON outbox`)
	exec(`DROP FUNCTION app.test_reject_document_notify()`)
	verifyArchivedProjectEditing(t, ctx, pool, actor, repo, service, child.ID, old.ID, original.ID, targetID, note)
}

func verifyArchivedProjectEditing(t *testing.T, ctx context.Context, pool *pgxpool.Pool, actor biz.Actor, repo *EditingRepository, docs *editing.DocumentService, fileID, versionID, sourceID, targetID int64, note editing.Comment) {
	t.Helper()
	file, err := repo.File(ctx, fileID)
	if err != nil {
		t.Fatal(err)
	}
	version, err := repo.FileVersion(ctx, versionID)
	if err != nil {
		t.Fatal(err)
	}
	editor, err := editing.NewService(repo)
	if err != nil {
		t.Fatal(err)
	}
	source, err := editor.Source(ctx, sourceID)
	if err != nil {
		t.Fatal(err)
	}
	translated, err := editor.SaveTranslation(ctx, actor, editing.SaveTranslationCommand{SourceID: sourceID, TargetID: targetID, Content: "preserved translation"})
	if err != nil {
		t.Fatal(err)
	}
	cleanup, err := docs.CreateFile(ctx, actor, editing.FileDraft{ProjectID: file.ProjectID, Name: "archived-cleanup.txt", Kind: "text"})
	if err != nil {
		t.Fatal(err)
	}
	// An archive UPDATE must wait for an admitted document transaction, including a human edit.
	// This uses a second isolated pool rather than holding up the single-connection fixture pool.
	parallel, err := pgxpool.NewWithConfig(ctx, pool.Config())
	if err != nil {
		t.Fatal(err)
	}
	defer parallel.Close()
	err = repo.Within(ctx, actor.ID, func(w editing.Writer) error {
		if _, err := w.LoadSource(ctx, sourceID); err != nil {
			return err
		}
		tx, err := parallel.Begin(ctx)
		if err != nil {
			return err
		}
		defer tx.Rollback(ctx)
		if _, err = tx.Exec(ctx, `SET LOCAL lock_timeout='100ms'`); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `UPDATE projects SET status='archived' WHERE id=$1`, file.ProjectID)
		var blocked *pgconn.PgError
		if !errors.As(err, &blocked) || blocked.Code != "55P03" {
			return errors.New("project archival bypassed the document write-state lock")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(ctx, `UPDATE projects SET status='archived' WHERE id=$1`, file.ProjectID); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if _, err := pool.Exec(ctx, `UPDATE projects SET status='active' WHERE id=$1`, file.ProjectID); err != nil {
			t.Fatal(err)
		}
	}()
	name, content := "changed.txt", "must remain untouched"
	for _, action := range []struct {
		name string
		run  func() error
	}{
		{"save translation", func() error {
			_, err := editor.SaveTranslation(ctx, actor, editing.SaveTranslationCommand{SourceID: sourceID, TargetID: targetID, Content: content})
			return err
		}},
		{"edit translation", func() error {
			_, err := editor.EditTranslation(ctx, actor, editing.EditTranslationCommand{ID: translated.ID, Content: content})
			return err
		}},
		{"proofread", func() error {
			_, err := editor.Proofread(ctx, actor, editing.ProofreadCommand{ID: translated.ID, Selected: true, ExpectedVersion: translated.Version})
			return err
		}},
		{"edit source", func() error {
			_, err := editor.EditSource(ctx, actor, editing.EditSourceCommand{ID: sourceID, Patch: editing.SourcePatch{ExpectedVersion: source.Version, Content: &content}})
			return err
		}},
		{"add comment", func() error {
			_, err := docs.AddComment(ctx, actor, editing.CommentDraft{SourceID: sourceID, Content: content})
			return err
		}},
		{"edit comment", func() error {
			_, err := docs.EditComment(ctx, actor, note, editing.CommentEdit{ID: note.ID, Content: content, ExpectedVersion: note.Version})
			return err
		}},
		{"create file", func() error {
			_, err := docs.CreateFile(ctx, actor, editing.FileDraft{ProjectID: file.ProjectID, Name: name, Kind: "text"})
			return err
		}},
		{"rename file", func() error {
			_, err := docs.EditFile(ctx, actor, editing.FileEdit{ID: fileID, ExpectedVersion: file.Version, DisplayName: &name})
			return err
		}},
		{"new version", func() error {
			_, err := docs.NewVersion(ctx, actor, editing.VersionDraft{FileID: fileID, ExpectedVersion: file.Version})
			return err
		}},
		{"activate version", func() error {
			_, err := docs.Activate(ctx, actor, editing.Activation{FileID: fileID, VersionID: versionID, ExpectedVersion: file.Version})
			return err
		}},
		{"page state", func() error {
			_, err := docs.SetNoText(ctx, actor, editing.NoTextCommand{VersionID: versionID, ExpectedVersion: version.SourceSetVersion})
			return err
		}},
		{"add source", func() error {
			_, err := docs.AddSource(ctx, actor, editing.SourceDraft{VersionID: versionID, Source: editing.Source{Content: content}})
			return err
		}},
	} {
		t.Run("archived "+action.name, func(t *testing.T) {
			var failure *biz.Error
			if err := action.run(); !errors.As(err, &failure) || failure.Code != biz.CodeConflict {
				t.Fatal("archived project accepted a content/structure change", err)
			}
		})
	}
	if _, err = docs.FileDetails(ctx, fileID); err != nil {
		t.Fatal("archived documents no longer readable", err)
	}
	if err = docs.DeleteFile(ctx, actor, editing.FileDelete{ID: cleanup.ID, ExpectedVersion: cleanup.Version}); err != nil {
		t.Fatal("archival removed explicit page cleanup", err)
	}
	stored, err := editor.Translation(ctx, translated.ID)
	if err != nil || stored.Content != translated.Content || stored.Version != translated.Version || stored.Selected {
		t.Fatal("rejected archive write changed shared translation", stored, err)
	}
}
