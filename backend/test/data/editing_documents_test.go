package data_test

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"

	"poncis/backend/internal/biz"
	"poncis/backend/internal/biz/editing"
	"poncis/backend/internal/biz/tasks"
	"poncis/backend/internal/data/postgres"
	editingdata "poncis/backend/internal/data/postgres/editing"
	tasksdata "poncis/backend/internal/data/postgres/tasks"
	queuedata "poncis/backend/internal/data/queue"
)

// verifyDocuments exercises the flat page lifecycle on the disposable single-connection DB:
// creation, comments, no-text rules, clearing, deletion and the archived-project boundary.
func verifyDocuments(t *testing.T, ctx context.Context, pool *pgxpool.Pool, actorID int64, chapterID int64) {
	t.Helper()
	repo, err := editingdata.NewEditingRepository(pool)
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
	_, err = service.CreateFile(ctx, actor, editing.PageDraft{ProjectID: chapterID, Name: "documents", Kind: "folder"})
	reject(err, biz.CodeInvalid)
	page, err := service.CreateFile(ctx, actor, editing.PageDraft{ProjectID: chapterID, Name: "page.txt", Kind: "text"})
	if err != nil {
		t.Fatal(err)
	}
	original, err := service.AddSource(ctx, actor, editing.SourceDraft{PageID: page.ID, Source: editing.Source{Raw: "original", Order: 1}})
	if err != nil {
		t.Fatal(err)
	}
	note, err := service.AddComment(ctx, actor, editing.CommentDraft{SourceID: original.ID, Content: "note"})
	if err != nil || note.UserID == nil || *note.UserID != actorID {
		t.Fatal(note, err)
	}
	note, err = service.EditComment(ctx, actor, note, editing.CommentEdit{ID: note.ID, Content: "edited", ExpectedVersion: note.Version})
	if err != nil || note.Version != 2 {
		t.Fatal(note, err)
	}
	details, err := service.PageDetails(ctx, page.ID)
	if err != nil || len(details.Sources) != 1 || details.Page.Kind != "text" {
		t.Fatal(details, err)
	}
	// A newer empty save is the current value; an older non-empty record must not revive counts,
	// in page progress or project progress.
	editor, err := editing.NewService(repo)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = saveTestTranslation(t, ctx, editor, actor, chapterID, page.ID, original.ID, "old translation"); err != nil {
		t.Fatal(err)
	}
	if _, err = saveTestProof(t, ctx, editor, actor, chapterID, page.ID, original.ID, "old proof"); err != nil {
		t.Fatal(err)
	}
	if progress, err := service.Progress(ctx, editing.ProgressQuery{ProjectID: chapterID, PageID: &page.ID}); err != nil || progress.TranslatedCount != 1 || progress.ProofreadCount != 1 {
		t.Fatalf("old text was not counted: %+v %v", progress, err)
	}
	if _, err = saveTestTranslation(t, ctx, editor, actor, chapterID, page.ID, original.ID, ""); err != nil {
		t.Fatal(err)
	}
	if _, err = saveTestProof(t, ctx, editor, actor, chapterID, page.ID, original.ID, ""); err != nil {
		t.Fatal(err)
	}
	if progress, err := service.Progress(ctx, editing.ProgressQuery{ProjectID: chapterID, PageID: &page.ID}); err != nil || progress.TranslatedCount != 0 || progress.ProofreadCount != 0 {
		t.Fatalf("newest empty save did not decide progress: %+v %v", progress, err)
	}
	if progress, err := service.Progress(ctx, editing.ProgressQuery{ProjectID: chapterID}); err != nil || progress.TranslatedCount != 0 || progress.ProofreadCount != 0 {
		t.Fatalf("project progress revived old text: %+v %v", progress, err)
	}
	// A comment edit reports the final attribution failure and rolls the whole write back.
	exec(`CREATE FUNCTION app.test_reject_document_edit() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN IF NEW.project_id='` + strconv.FormatInt(page.ProjectID, 10) + `' THEN RAISE EXCEPTION 'synthetic final document failure' USING ERRCODE='23514'; END IF; RETURN NEW; END $$`)
	exec(`CREATE TRIGGER test_reject_document_edit BEFORE INSERT OR UPDATE ON project_user_edit FOR EACH ROW EXECUTE FUNCTION app.test_reject_document_edit()`)
	_, err = service.EditComment(ctx, actor, note, editing.CommentEdit{ID: note.ID, Content: "must not persist", ExpectedVersion: note.Version})
	var cause *pgconn.PgError
	if !errors.As(err, &cause) || cause.Message != "synthetic final document failure" {
		t.Fatalf("final attribution failure not surfaced: %v", err)
	}
	saved, err := repo.Comment(ctx, note.ID)
	if err != nil || saved.Content != note.Content || saved.Version != note.Version {
		t.Fatal("failed edit leaked", saved, err)
	}
	exec(`DROP TRIGGER test_reject_document_edit ON project_user_edit`)
	exec(`DROP FUNCTION app.test_reject_document_edit()`)
	// Deleting one line removes its saved texts and notes, compacts the page order and leaves the
	// page itself in place.
	first, err := service.AddSource(ctx, actor, editing.SourceDraft{PageID: page.ID, Source: editing.Source{Raw: "first", Order: 1}})
	if err != nil {
		t.Fatal(err)
	}
	second, err := service.AddSource(ctx, actor, editing.SourceDraft{PageID: page.ID, Source: editing.Source{Raw: "second", Order: 2}})
	if err != nil {
		t.Fatal(err)
	}
	thirdSource, err := service.AddSource(ctx, actor, editing.SourceDraft{PageID: page.ID, Source: editing.Source{Raw: "third", Order: 3}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = saveTestTranslation(t, ctx, editor, actor, chapterID, page.ID, second.ID, "second translation"); err != nil {
		t.Fatal(err)
	}
	if _, err = saveTestProof(t, ctx, editor, actor, chapterID, page.ID, second.ID, "second proof"); err != nil {
		t.Fatal(err)
	}
	if _, err = service.AddComment(ctx, actor, editing.CommentDraft{SourceID: second.ID, Content: "second note"}); err != nil {
		t.Fatal(err)
	}
	if err = service.DeleteSource(ctx, actor, second.ID); err != nil {
		t.Fatal("delete source", err)
	}
	remaining, err := service.PageDetails(ctx, page.ID)
	if err != nil || len(remaining.Sources) != 3 {
		t.Fatalf("deleted page detail: %+v %v", remaining, err)
	}
	for i, source := range remaining.Sources {
		if source.Order != int64(i+1) || source.ID == second.ID {
			t.Fatalf("source order was not compacted around the deletion: %+v", remaining.Sources)
		}
	}
	if translations, err := repo.Translations(ctx, second.ID); err != nil || len(translations) != 0 {
		t.Fatalf("deleted source kept translations: %+v %v", translations, err)
	}
	if proofs, err := repo.Proofs(ctx, second.ID); err != nil || len(proofs) != 0 {
		t.Fatalf("deleted source kept proofs: %+v %v", proofs, err)
	}
	var orphanComments int
	if err = pool.QueryRow(ctx, `SELECT count(*) FROM comment WHERE source_id=$1`, second.ID).Scan(&orphanComments); err != nil || orphanComments != 0 {
		t.Fatalf("deleted source kept comments: %d %v", orphanComments, err)
	}
	if _, err = repo.Source(ctx, second.ID); err == nil {
		t.Fatal("deleted source remained readable")
	}
	_ = first
	_ = thirdSource
	// The page's remaining lines are cleared through the same deletion rule.
	details, err = service.PageDetails(ctx, page.ID)
	if err != nil {
		t.Fatal(err)
	}
	expectations := make([]editing.SourceExpectation, 0, len(details.Sources))
	for _, source := range details.Sources {
		expectations = append(expectations, editing.SourceExpectation{ID: source.ID})
	}
	cleared, err := service.ClearSources(ctx, actor, editing.ClearSourcesCommand{PageID: page.ID, Sources: expectations})
	if err != nil || len(cleared.RemovedIDs) != len(expectations) {
		t.Fatal("clear sources", cleared, err)
	}
	progress, err := service.Progress(ctx, editing.ProgressQuery{ProjectID: chapterID, PageID: &page.ID})
	if err != nil || progress.RequiredCount != 0 {
		t.Fatal("cleared page still counts required lines", progress, err)
	}
	page, err = service.Page(ctx, page.ID)
	if err != nil {
		t.Fatal(err)
	}
	live, err := service.AddSource(ctx, actor, editing.SourceDraft{PageID: page.ID, Source: editing.Source{Raw: "live original", Order: 1}})
	if err != nil {
		t.Fatal(err)
	}
	verifyArchivedProjectEditing(t, ctx, pool, actor, repo, service, page.ID, live.ID, note)
	// Deleting a page cancels unfinished work and removes jobs while keeping the task history.
	queue, err := river.NewClient(riverpgxv5.New(pool), &river.Config{Schema: "app"})
	if err != nil {
		t.Fatal(err)
	}
	analysisID, prefillID := fixtureID(), fixtureID()
	if err := postgres.InTx(ctx, pool, func(tx postgres.Tx) error {
		for _, task := range []struct {
			id   int64
			kind string
		}{{analysisID, tasks.KindAnalysis}, {prefillID, tasks.KindPrefill}} {
			if _, err := tx.Exec(ctx, `INSERT INTO app.task(id,status,queued_at)
 VALUES($1,'queued',app.now_ms())`, task.id); err != nil {
				return err
			}
			if _, err := tasksdata.Record(ctx, tx, tasks.Record{Kind: task.kind, Scope: "page",
				ProjectID: page.ProjectID, PageID: page.ID, ActorID: actor.ID,
				Targets: []tasks.Target{{TaskID: task.id, ProjectID: page.ProjectID, PageID: page.ID}}}); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if _, err = queue.Insert(ctx, queuedata.TaskArgs{TaskID: analysisID}, nil); err != nil {
		t.Fatal(err)
	}
	if _, err = queue.Insert(ctx, queuedata.TaskArgs{TaskID: prefillID}, nil); err != nil {
		t.Fatal(err)
	}
	if err := service.DeleteFile(ctx, actor, editing.PageDelete{ID: page.ID}); err != nil {
		t.Fatal("explicit page cleanup failed", err)
	}
	var jobs, bound int
	if err := pool.QueryRow(ctx, `SELECT
 (SELECT count(*) FROM app.river_job WHERE kind='task' AND args->>'task_id'=ANY($1::text[])),
 (SELECT count(*) FROM app.task WHERE id=ANY($2::bigint[]) AND status='cancelled' AND finished_at IS NOT NULL)`,
		[]string{strconv.FormatInt(analysisID, 10), strconv.FormatInt(prefillID, 10)},
		[]int64{analysisID, prefillID}).Scan(&jobs, &bound); err != nil || jobs != 0 || bound != 2 {
		t.Fatalf("page deletion lost cancelled tasks or left jobs: %d/%d %v", jobs, bound, err)
	}
	verifyPageDeleted(t, ctx, pool, page.ID, live.ID)
}

func verifyArchivedProjectEditing(t *testing.T, ctx context.Context, pool *pgxpool.Pool, actor biz.Actor, repo *editingdata.EditingRepository, docs *editing.DocumentService, pageID, sourceID int64, note editing.Comment) {
	t.Helper()
	page, err := repo.Page(ctx, pageID)
	if err != nil {
		t.Fatal(err)
	}
	editor, err := editing.NewService(repo)
	if err != nil {
		t.Fatal(err)
	}
	translated, err := saveTestTranslation(t, ctx, editor, actor, page.ProjectID, pageID, sourceID, "preserved translation")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = saveTestProof(t, ctx, editor, actor, page.ProjectID, pageID, sourceID, "preserved proof"); err != nil {
		t.Fatal(err)
	}
	freshNote, err := docs.AddComment(ctx, actor, editing.CommentDraft{SourceID: sourceID, Content: "fresh note"})
	if err != nil {
		t.Fatal(err)
	}
	cleanup, err := docs.CreateFile(ctx, actor, editing.PageDraft{ProjectID: page.ProjectID, Name: "archived-cleanup.txt", Kind: "text"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(ctx, `UPDATE project SET status='archived' WHERE id=$1`, page.ProjectID); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if _, err := pool.Exec(ctx, `UPDATE project SET status='active' WHERE id=$1`, page.ProjectID); err != nil {
			t.Fatal(err)
		}
	}()
	name, content := "changed.txt", "must remain untouched"
	for _, action := range []struct {
		name string
		run  func() error
	}{
		{"save translation", func() error {
			_, err := saveTestTranslation(t, ctx, editor, actor, page.ProjectID, pageID, sourceID, content)
			return err
		}},
		{"edit translation", func() error {
			_, err := saveTestTranslation(t, ctx, editor, actor, page.ProjectID, pageID, sourceID, content)
			return err
		}},
		{"save proof", func() error {
			_, err := saveTestProof(t, ctx, editor, actor, page.ProjectID, pageID, sourceID, content)
			return err
		}},
		{"edit source", func() error {
			_, err := saveTestSource(t, ctx, editor, actor, page.ProjectID, pageID, sourceID, editing.SourcePatch{Raw: &content})
			return err
		}},
		{"add comment", func() error {
			_, err := docs.AddComment(ctx, actor, editing.CommentDraft{SourceID: sourceID, Content: content})
			return err
		}},
		{"edit comment", func() error {
			_, err := docs.EditComment(ctx, actor, freshNote, editing.CommentEdit{ID: freshNote.ID, Content: content, ExpectedVersion: freshNote.Version})
			return err
		}},
		{"create page", func() error {
			_, err := docs.CreateFile(ctx, actor, editing.PageDraft{ProjectID: page.ProjectID, Name: name, Kind: "text"})
			return err
		}},
		{"rename page", func() error {
			_, err := docs.EditFile(ctx, actor, editing.PageEdit{ID: pageID, DisplayName: &name})
			return err
		}},
		{"add source", func() error {
			_, err := docs.AddSource(ctx, actor, editing.SourceDraft{PageID: pageID, Source: editing.Source{Raw: content}})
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
	if _, err = docs.PageDetails(ctx, pageID); err != nil {
		t.Fatal("archived pages no longer readable", err)
	}
	if err = docs.DeleteFile(ctx, actor, editing.PageDelete{ID: cleanup.ID}); err != nil {
		t.Fatal("explicit page cleanup rejected in an archived project", err)
	}
	translations, err := editor.Translations(ctx, translated.SourceID)
	stored, found := savedTranslationByID(translations, translated.ID)
	if err != nil || !found || stored.Content != translated.Content {
		t.Fatal("rejected archive write changed shared translation", stored, err)
	}
}

func verifyPageDeleted(t *testing.T, ctx context.Context, pool *pgxpool.Pool, pageID, sourceID int64) {
	t.Helper()
	var pages, sources, comments, translations, proofs int
	if err := pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM page WHERE id=$1),(SELECT count(*) FROM source WHERE id=$2),(SELECT count(*) FROM comment WHERE source_id=$2),(SELECT count(*) FROM translation WHERE source_id=$2),(SELECT count(*) FROM proof WHERE source_id=$2)`, pageID, sourceID).Scan(&pages, &sources, &comments, &translations, &proofs); err != nil || pages+sources+comments+translations+proofs != 0 {
		t.Fatal("page deletion left dependent rows", pages, sources, comments, translations, proofs, err)
	}
}

// Pause after the original query, while another connection atomically saves all three texts.
type pageReadBarrier struct {
	once          sync.Once
	read, release chan struct{}
}

func (b *pageReadBarrier) TraceQueryStart(ctx context.Context, _ *pgx.Conn, data pgx.TraceQueryStartData) context.Context {
	if strings.Contains(data.SQL, "source_detail") {
		return context.WithValue(ctx, b, true)
	}
	return ctx
}
func (b *pageReadBarrier) TraceQueryEnd(ctx context.Context, _ *pgx.Conn, _ pgx.TraceQueryEndData) {
	if ctx.Value(b) == true {
		b.once.Do(func() {
			close(b.read)
			select {
			case <-b.release:
			case <-ctx.Done():
			}
		})
	}
}
func verifyPageReadSnapshot(t *testing.T, ctx context.Context, pool *pgxpool.Pool, project int64) {
	t.Helper()
	for _, kind := range []string{"source", "sources", "details"} {
		t.Run(kind, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
			defer cancel()
			pageID, sourceID := fixtureID(), fixtureID()
			if _, err := pool.Exec(ctx, `INSERT INTO app.page(id,project_id,name,display_name,kind) VALUES($1,$2,$3,'old','image')`, pageID, project, "snapshot-"+kind); err != nil {
				t.Fatal(err)
			}
			if _, err := pool.Exec(ctx, `INSERT INTO app.source(id,page_id,"order",raw) VALUES($1,$2,1,'old')`, sourceID, pageID); err != nil {
				t.Fatal(err)
			}
			for _, table := range []string{"translation", "proof"} {
				if _, err := pool.Exec(ctx, `INSERT INTO app.`+table+`(source_id,content,creator_name) VALUES($1,'old','fixture')`, sourceID); err != nil {
					t.Fatal(err)
				}
			}
			barrier := &pageReadBarrier{read: make(chan struct{}), release: make(chan struct{})}
			defer func() {
				select {
				case <-barrier.release:
				default:
					close(barrier.release)
				}
			}()
			config := pool.Config()
			config.ConnConfig.Tracer = barrier
			reader, err := pgxpool.NewWithConfig(ctx, config)
			if err != nil {
				t.Fatal(err)
			}
			defer reader.Close()
			repo, _ := editingdata.NewEditingRepository(reader)
			type result struct {
				sources []editing.Source
				err     error
			}
			done := make(chan result, 1)
			go func() {
				var sources []editing.Source
				var err error
				switch kind {
				case "source":
					var source editing.Source
					source, err = repo.Source(ctx, sourceID)
					sources = []editing.Source{source}
				case "sources":
					sources, err = repo.PageSources(ctx, pageID)
				case "details":
					var detail editing.PageDetails
					detail, err = repo.PageDetails(ctx, pageID)
					sources = detail.Sources
				}
				done <- result{sources, err}
			}()
			select {
			case <-barrier.read:
			case <-ctx.Done():
				t.Fatal("snapshot read did not reach barrier")
			}
			tx, err := pool.Begin(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if _, err = tx.Exec(ctx, `UPDATE app.source SET raw='new' WHERE id=$1`, sourceID); err != nil {
				t.Fatal(err)
			}
			for _, table := range []string{"translation", "proof"} {
				if _, err = tx.Exec(ctx, `INSERT INTO app.`+table+`(source_id,content,creator_name) VALUES($1,'new','fixture')`, sourceID); err != nil {
					t.Fatal(err)
				}
			}
			if err = tx.Commit(ctx); err != nil {
				t.Fatal(err)
			}
			close(barrier.release)
			value := <-done
			if value.err != nil || len(value.sources) != 1 {
				t.Fatal(value.err, value.sources)
			}
			source := value.sources[0]
			if source.Raw != "old" || source.Translation == nil || source.Proof == nil || source.Translation.Content != "old" || source.Proof.Content != "old" {
				t.Fatal("mixed saved snapshots", source)
			}
		})
	}
}
