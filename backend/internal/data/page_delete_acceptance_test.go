package data

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"

	"poncis/backend/internal/biz"
	"poncis/backend/internal/biz/automation"
	"poncis/backend/internal/biz/delivery"
	"poncis/backend/internal/biz/editing"
	"poncis/backend/internal/data/postgres"
	"poncis/backend/internal/data/storage"
)

// Only this small acceptance entry initializes the explicit disposable database. It never
// connects to the development database or calls a real provider/storage service.
func TestPageRemovalPostgresAtomicity(t *testing.T) {
	dsn := os.Getenv("PONCIS_PAGE_DELETE_TEST_DSN")
	if dsn == "" {
		t.Skip("requires a disposable PONCIS_PAGE_DELETE_TEST_DSN")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil || cfg.ConnConfig.Database != "poncis_ddd_page_delete_test" {
		t.Fatal("requires the explicit disposable poncis_ddd_page_delete_test database")
	}
	cfg.ConnConfig.RuntimeParams["search_path"] = "app,public"
	cfg.MaxConns = 1
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	var tables int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM pg_tables WHERE schemaname='app'`).Scan(&tables); err != nil {
		t.Fatal(err)
	}
	if tables != 0 {
		t.Fatal("requires a fresh disposable app schema")
	}
	pageDeleteExec(t, ctx, pool, `CREATE SCHEMA IF NOT EXISTS app`)
	if err := postgres.Initialize(ctx, pool, postgres.Options{Schema: "app"}); err != nil {
		t.Fatal(err)
	}
	actorID, teamID, workID, projectID := fixtureID(), fixtureID(), fixtureID(), fixtureID()
	pageDeleteExec(t, ctx, pool, `INSERT INTO users(id,name,email,password_hash) VALUES($1,'synthetic editor','page-delete@example.invalid','synthetic')`, actorID)
	pageDeleteExec(t, ctx, pool, `INSERT INTO teams(id,name) VALUES($1,'synthetic team')`, teamID)
	pageDeleteExec(t, ctx, pool, `INSERT INTO project_sets(id,team_id,name,source_language,target_language) VALUES($1,$2,'synthetic work','ja','zh-CN')`, workID, teamID)
	pageDeleteExec(t, ctx, pool, `INSERT INTO projects(id,project_set_id,name) VALUES($1,$2,'synthetic chapter')`, projectID, workID)
	var targetID, baseID int64
	if err := pool.QueryRow(ctx, `SELECT id FROM targets WHERE project_id=$1`, projectID).Scan(&targetID); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `SELECT id FROM term_bases WHERE project_set_id=$1`, workID).Scan(&baseID); err != nil {
		t.Fatal(err)
	}
	repo, err := NewEditingRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	documents, err := editing.NewDocumentService(repo)
	if err != nil {
		t.Fatal(err)
	}
	workers := river.NewWorkers()
	river.AddWorker(workers, &PrefillWorker{})
	river.AddWorker(workers, &AnalysisWorker{})
	river.AddWorker(workers, &AnalysisBatchWorker{})
	river.AddWorker(workers, &PrefillBatchWorker{})
	river.AddWorker(workers, &ExportWorker{})
	queue, err := river.NewClient(riverpgxv5.New(pool), &river.Config{Schema: "app", Workers: workers})
	if err != nil {
		t.Fatal(err)
	}
	actor := biz.Actor{ID: actorID}
	fileID, siblingID, assetID := fixtureID(), fixtureID(), fixtureID()
	versions := []int64{fixtureID(), fixtureID(), fixtureID()}
	sources := []int64{fixtureID(), fixtureID(), fixtureID()}
	translations := []int64{fixtureID(), fixtureID(), fixtureID()}
	comments := []int64{fixtureID(), fixtureID(), fixtureID()}
	prefills := []int64{fixtureID(), fixtureID(), fixtureID()}
	analyses := []int64{fixtureID(), fixtureID()}
	scopedExport, wholeExport, termID := fixtureID(), fixtureID(), fixtureID()
	pageDeleteExec(t, ctx, pool, `INSERT INTO assets(id,project_id,purpose,name,display_name,oss_region,oss_bucket,oss_key,status) VALUES($1,$2,'source_image','synthetic.png','synthetic','local','local','synthetic.png','ready')`, assetID, projectID)
	pageDeleteExec(t, ctx, pool, `INSERT INTO files(id,project_id,name,display_name,kind,order_key) VALUES($1,$3,'remove.png','remove','image',10),($2,$3,'retain.png','retain','image',20)`, fileID, siblingID, projectID)
	for i, version := range versions {
		owner, number := fileID, i+1
		var previous *int64
		if i == 1 {
			previous = &versions[0]
		}
		if i == 2 {
			owner, number = siblingID, 1
		}
		pageDeleteExec(t, ctx, pool, `INSERT INTO file_versions(id,file_id,project_id,version_no,previous_version_id,asset_id) VALUES($1,$2,$3,$4,$5,$6)`, version, owner, projectID, number, previous, assetID)
		pageDeleteExec(t, ctx, pool, `INSERT INTO sources(id,file_version_id,project_id,content) VALUES($1,$2,$3,'synthetic original')`, sources[i], version, projectID)
		pageDeleteExec(t, ctx, pool, `INSERT INTO translations(id,source_id,project_id,target_id,contributor_id,content,selected,selector_id,selected_at,source_text_version) VALUES($1,$2,$3,$4,$5,'synthetic selected text',true,$5,now(),1)`, translations[i], sources[i], projectID, targetID, actorID)
		pageDeleteExec(t, ctx, pool, `INSERT INTO source_history(source_id,content,source_version,editor_name) VALUES($1,'synthetic original',1,'synthetic editor')`, sources[i])
		pageDeleteExec(t, ctx, pool, `INSERT INTO comments(id,source_id,project_id,target_id,content,user_id) VALUES($1,$2,$3,$4,'synthetic note',$5)`, comments[i], sources[i], projectID, targetID, actorID)
		pageDeleteExec(t, ctx, pool, `INSERT INTO prefill_tasks(id,project_id,file_version_id,target_id,initiated_by,input_json,request_key) VALUES($1,$2,$3,$4,$5,'{}',$6)`, prefills[i], projectID, version, targetID, actorID, strconv.Itoa(i))
		// The sibling history deliberately references the other page's task: retain its history,
		// clearing only this optional attribution when the referenced task is deleted.
		pageDeleteExec(t, ctx, pool, `INSERT INTO translation_history(translation_id,content,selected,translation_version,editor_name,task_id) VALUES($1,'synthetic selected text',true,1,'synthetic editor',$2)`, translations[i], prefills[0])
		if _, err := queue.Insert(ctx, PrefillArgs{TaskID: prefills[i]}, nil); err != nil {
			t.Fatal(err)
		}
	}
	pageDeleteExec(t, ctx, pool, `UPDATE files SET active_version_id=CASE id WHEN $1 THEN $3::bigint ELSE $4::bigint END WHERE id=ANY($2::bigint[])`, fileID, []int64{fileID, siblingID}, versions[1], versions[2])
	for i, id := range analyses {
		pageDeleteExec(t, ctx, pool, `INSERT INTO analysis_tasks(id,project_id,file_id,file_version_id,initiated_by,arguments,input_json) VALUES($1,$2,$3,$4,$5,'{}','{}')`, id, projectID, fileID, versions[i], actorID)
		if _, err := queue.Insert(ctx, AnalysisArgs{TaskID: id}, nil); err != nil {
			t.Fatal(err)
		}
	}
	frozenExportSnapshot := fmt.Sprintf(`{"version":2,"mode":"draft","project":{"id":"%d","name":"frozen chapter"},"files":[{"file_id":"%d","path":"page.png","kind":"image","sources":[{"source_id":"%d","requirement":"required","content":"frozen translation"}]}]}`, projectID, fileID, sources[0])
	for _, id := range []int64{scopedExport, wholeExport} {
		var scope *int64
		if id == scopedExport {
			scope = &fileID
		}
		pageDeleteExec(t, ctx, pool, `INSERT INTO export_tasks(id,project_id,target_id,scope_file_id,mode,format,input_snapshot_json,created_by,request_key) VALUES($1,$2,$3,$4,'draft','zip',$7::jsonb,$5,$6)`, id, projectID, targetID, scope, actorID, strconv.FormatInt(id, 10), frozenExportSnapshot)
		if _, err := queue.Insert(ctx, ExportArgs{TaskID: id}, nil); err != nil {
			t.Fatal(err)
		}
	}
	pageDeleteExec(t, ctx, pool, `INSERT INTO terms(id,term_base_id,source,target,last_editor_name) VALUES($1,$2,'shared original','shared target','synthetic editor')`, termID, baseID)
	pageDeleteExec(t, ctx, pool, `INSERT INTO term_history(term_id,source,target,tip,editor_name,term_version) VALUES($1,'shared original','shared target','','synthetic editor',1)`, termID)
	removedObjects := []int64{fileID, versions[0], versions[1], sources[0], sources[1], translations[0], translations[1], comments[0], comments[1], prefills[0], prefills[1], analyses[0], analyses[1]}
	for _, object := range append(removedObjects, scopedExport, siblingID) {
		pageDeleteExec(t, ctx, pool, `INSERT INTO outbox(project_id,object_id,kind) VALUES($1,$2,'synthetic')`, projectID, object)
	}
	fullSnapshot := func() string {
		t.Helper()
		var value string
		if err := pool.QueryRow(ctx, `SELECT jsonb_build_object(
		'files',(SELECT jsonb_agg(to_jsonb(v) ORDER BY id) FROM files v WHERE project_id=$1),
		'versions',(SELECT jsonb_agg(to_jsonb(v) ORDER BY id) FROM file_versions v WHERE project_id=$1),
		'sources',(SELECT jsonb_agg(to_jsonb(v) ORDER BY id) FROM sources v WHERE project_id=$1),
		'translations',(SELECT jsonb_agg(to_jsonb(v) ORDER BY id) FROM translations v WHERE project_id=$1),
		'original_history',(SELECT jsonb_agg(to_jsonb(v) ORDER BY id) FROM source_history v),
		'translation_history',(SELECT jsonb_agg(to_jsonb(v) ORDER BY id) FROM translation_history v),
		'comments',(SELECT jsonb_agg(to_jsonb(v) ORDER BY id) FROM comments v WHERE project_id=$1),
		'prefills',(SELECT jsonb_agg(to_jsonb(v) ORDER BY id) FROM prefill_tasks v WHERE project_id=$1),
		'analyses',(SELECT jsonb_agg(to_jsonb(v) ORDER BY id) FROM analysis_tasks v WHERE project_id=$1),
		'exports',(SELECT jsonb_agg(to_jsonb(v) ORDER BY id) FROM export_tasks v WHERE project_id=$1),
		'outbox',(SELECT jsonb_agg(to_jsonb(v) ORDER BY id) FROM outbox v WHERE project_id=$1),
		'jobs',(SELECT jsonb_agg(to_jsonb(v) ORDER BY id) FROM river_job v))::text`, projectID).Scan(&value); err != nil {
			t.Fatal(err)
		}
		return value
	}
	before := fullSnapshot()
	t.Run("stale-version-keeps-aggregate", func(t *testing.T) {
		err := documents.DeleteFile(ctx, actor, editing.FileDelete{ID: fileID, ExpectedVersion: 2})
		var failure *biz.Error
		if !errors.As(err, &failure) || failure.Code != biz.CodeConflict {
			t.Fatalf("stale delete did not report conflict: %v", err)
		}
		if fullSnapshot() != before {
			t.Fatal("stale delete changed the aggregate or queued work")
		}
	})
	t.Run("final-notification-failure-rolls-back", func(t *testing.T) {
		pageDeleteExec(t, ctx, pool, `CREATE FUNCTION app.reject_page_delete_notify() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN IF NEW.object_id=`+strconv.FormatInt(fileID, 10)+` AND NEW.kind='file' THEN RAISE EXCEPTION 'synthetic final notification failure'; END IF; RETURN NEW; END $$`)
		pageDeleteExec(t, ctx, pool, `CREATE TRIGGER reject_page_delete_notify BEFORE INSERT ON outbox FOR EACH ROW EXECUTE FUNCTION app.reject_page_delete_notify()`)
		err := documents.DeleteFile(ctx, actor, editing.FileDelete{ID: fileID, ExpectedVersion: 1})
		pageDeleteExec(t, ctx, pool, `DROP TRIGGER reject_page_delete_notify ON outbox; DROP FUNCTION app.reject_page_delete_notify()`)
		var cause *pgconn.PgError
		if !errors.As(err, &cause) || cause.Message != "synthetic final notification failure" {
			t.Fatalf("delete did not reach the injected final notification failure: %v", err)
		}
		if fullSnapshot() != before {
			t.Fatal("failed delete leaked removed records, attribution or jobs")
		}
	})
	t.Run("all-versions-cleaned-shared-data-retained", func(t *testing.T) {
		var retainedBefore string
		retainedQuery := `SELECT jsonb_build_object(
		'file',(SELECT to_jsonb(v) FROM files v WHERE id=$1),
		'version',(SELECT to_jsonb(v) FROM file_versions v WHERE id=$2),
		'source',(SELECT to_jsonb(v) FROM sources v WHERE id=$3),
		'translation',(SELECT to_jsonb(v) FROM translations v WHERE id=$4),
		'comments',(SELECT jsonb_agg(to_jsonb(v) ORDER BY id) FROM comments v WHERE source_id=$3),
		'source_history',(SELECT jsonb_agg(to_jsonb(v) ORDER BY id) FROM source_history v WHERE source_id=$3),
		'translation_history',(SELECT jsonb_agg(to_jsonb(v)-'task_id' ORDER BY id) FROM translation_history v WHERE translation_id=$4),
		'prefill',(SELECT to_jsonb(v) FROM prefill_tasks v WHERE id=$5),
		'whole_export',(SELECT to_jsonb(v) FROM export_tasks v WHERE id=$6),
		'term',(SELECT to_jsonb(v) FROM terms v WHERE id=$7),
		'term_history',(SELECT jsonb_agg(to_jsonb(v) ORDER BY id) FROM term_history v WHERE term_id=$7),
		'asset',(SELECT to_jsonb(v) FROM assets v WHERE id=$8),
		'outbox',(SELECT jsonb_agg(to_jsonb(v) ORDER BY id) FROM outbox v WHERE object_id=$1),
		'jobs',(SELECT jsonb_agg(to_jsonb(v) ORDER BY id) FROM river_job v WHERE args->>'task_id'=ANY($9::text[])))::text`
		retainedArgs := []any{siblingID, versions[2], sources[2], translations[2], prefills[2], wholeExport, termID, assetID, []string{strconv.FormatInt(prefills[2], 10), strconv.FormatInt(wholeExport, 10)}}
		if err := pool.QueryRow(ctx, retainedQuery, retainedArgs...).Scan(&retainedBefore); err != nil {
			t.Fatal(err)
		}
		if err := documents.DeleteFile(ctx, actor, editing.FileDelete{ID: fileID, ExpectedVersion: 1}); err != nil {
			t.Fatal(err)
		}
		for table, want := range map[string]int{"files": 1, "file_versions": 1, "sources": 1, "source_history": 1, "translations": 1, "translation_history": 1, "comments": 1, "prefill_tasks": 1, "analysis_tasks": 0, "export_tasks": 2, "river_job": 3} {
			var count int
			if err := pool.QueryRow(ctx, `SELECT count(*) FROM `+table).Scan(&count); err != nil || count != want {
				t.Fatalf("%s remaining count=%d want=%d, error=%v", table, count, want, err)
			}
		}
		var frozenExport, exportJobs int
		if err := pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM export_tasks WHERE id=$1 AND scope_file_id IS NULL AND input_snapshot_json=$3::jsonb),(SELECT count(*) FROM river_job WHERE kind='export' AND args->>'task_id'=$2)`, scopedExport, strconv.FormatInt(scopedExport, 10), frozenExportSnapshot).Scan(&frozenExport, &exportJobs); err != nil || frozenExport != 1 || exportJobs != 1 {
			t.Fatal("page removal deleted an accepted frozen export or its queued work", frozenExport, exportJobs, err)
		}
		var retainedAfter string
		if err := pool.QueryRow(ctx, retainedQuery, retainedArgs...).Scan(&retainedAfter); err != nil || retainedAfter != retainedBefore {
			t.Fatalf("sibling, shared term/history, asset or project export changed: %v", err)
		}
		var attributed, notifications, oldNotifications int
		if err := pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM translation_history WHERE task_id IS NOT NULL),(SELECT count(*) FROM outbox WHERE object_id=$1 AND kind='file'),(SELECT count(*) FROM outbox WHERE object_id=ANY($2::bigint[]) AND kind<>'file')`, fileID, removedObjects).Scan(&attributed, &notifications, &oldNotifications); err != nil || attributed != 0 || notifications != 1 || oldNotifications != 0 {
			t.Fatal("dependent attribution/outbox not cleaned or delete notification missing", attributed, notifications, oldNotifications, err)
		}
	})
	t.Run("inference-cannot-resurrect-a-deleted-page", func(t *testing.T) {
		verifyDeletedPageInference(t, ctx, pool, queue, documents, actor, projectID, targetID)
	})
	t.Run("manual-file-lock-notification-and-deletion-do-not-deadlock", func(t *testing.T) {
		verifyPageDeleteLockOrder(t, ctx, pool, cfg, documents, actor, projectID)
	})
	t.Run("existing-document-commands-remain-compatible", func(t *testing.T) {
		verifyDocuments(t, ctx, pool, actorID, projectID, targetID)
	})
}

func TestRemovedTaskWorkerErrorBoundary(t *testing.T) {
	missing := &biz.Error{Code: biz.CodeNotFound, Message: "synthetic missing resource"}
	storageFailure := errors.New("synthetic storage failure")
	for _, test := range []struct {
		name            string
		run, read, want error
		readCalled      bool
	}{
		{name: "success", read: missing},
		{name: "deleted-task", run: missing, read: missing, readCalled: true},
		{name: "missing-resource-task-retained", run: missing, want: missing, readCalled: true},
		{name: "failed-confirmation", run: missing, read: storageFailure, want: missing, readCalled: true},
		{name: "provider-failure", run: storageFailure, read: missing, want: storageFailure},
		{name: "cancelled-context", run: context.Canceled, read: missing, want: context.Canceled},
	} {
		t.Run(test.name, func(t *testing.T) {
			called := false
			actual := finishRemovedTask(test.run, func() error { called = true; return test.read })
			if actual != test.want || called != test.readCalled {
				t.Fatalf("worker result=%v, read=%v; want result=%v, read=%v", actual, called, test.want, test.readCalled)
			}
		})
	}
}

func pageDeleteExec(t *testing.T, ctx context.Context, pool *pgxpool.Pool, query string, args ...any) {
	t.Helper()
	if _, err := pool.Exec(ctx, query, args...); err != nil {
		t.Fatal(err)
	}
}

func verifyDeletedPageInference(t *testing.T, ctx context.Context, pool *pgxpool.Pool, queue *river.Client[pgx.Tx], documents *editing.DocumentService, actor biz.Actor, projectID, targetID int64) {
	t.Helper()
	repo, err := NewAutomationRepository(pool, queue)
	if err != nil {
		t.Fatal(err)
	}
	store, err := storage.NewStorage(storage.Config{StorageProvider: "local", LocalStorageDir: t.TempDir(), PublicURL: "http://example.test", SessionSecret: strings.Repeat("s", 32)}, false)
	if err != nil {
		t.Fatal(err)
	}
	image := []byte("synthetic image bytes")
	assetID := fixtureID()
	ref := delivery.ObjectRef{Region: "local", Bucket: "local", Key: "page-delete/" + strconv.FormatInt(assetID, 10)}
	if _, err := store.Put(ctx, ref, bytes.NewReader(image), delivery.PutMetadata{Size: int64(len(image)), ContentType: "image/png", Checksum: fmt.Sprintf("%x", sha256.Sum256(image))}); err != nil {
		t.Fatal(err)
	}
	pageDeleteExec(t, ctx, pool, `INSERT INTO assets(id,project_id,purpose,name,display_name,oss_region,oss_bucket,oss_key,size_bytes,content_type,status) VALUES($1,$2,'source_image','synthetic.png','synthetic','local','local',$3,$4,'image/png','ready')`, assetID, projectID, ref.Key, len(image))
	for _, kind := range []string{"prefill", "analysis"} {
		t.Run(kind, func(t *testing.T) {
			fileKind := "text"
			var imageID *int64
			if kind == "analysis" {
				fileKind, imageID = "image", &assetID
			}
			file, err := documents.CreateFile(ctx, actor, editing.FileDraft{ProjectID: projectID, Kind: fileKind, Name: kind})
			if err != nil {
				t.Fatal(err)
			}
			version, err := documents.NewVersion(ctx, actor, editing.VersionDraft{FileID: file.ID, AssetID: imageID, ExpectedVersion: file.Version})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := documents.AddSource(ctx, actor, editing.SourceDraft{VersionID: version.ID, Source: editing.Source{Content: "synthetic original"}}); err != nil {
				t.Fatal(err)
			}
			generator := &inferenceProbe{t: t, pool: pool}
			analyzer := &pageAnalysisProbe{inferenceProbe: &inferenceProbe{t: t, pool: pool}, x: 0.3}
			service, err := automation.NewService(repo, store, analyzer, generator)
			if err != nil {
				t.Fatal(err)
			}
			remove := func() {
				live, err := documents.File(ctx, file.ID)
				if err != nil {
					t.Fatal(err)
				}
				if err := documents.DeleteFile(ctx, actor, editing.FileDelete{ID: file.ID, ExpectedVersion: live.Version}); err != nil {
					t.Fatal(err)
				}
			}
			var taskID int64
			if kind == "prefill" {
				ids, err := service.Start(ctx, automation.Admission{Actor: actor, CanEditTranslation: true}, projectID, "delete-during-prefill", automation.StartInput{TargetID: targetID, ScopeFileID: &file.ID})
				if err != nil || len(ids) != 1 {
					t.Fatal("prefill not admitted", ids, err)
				}
				taskID = ids[0]
				generator.beforeReturn = remove
				err = (&PrefillWorker{Service: service}).Work(ctx, &river.Job[PrefillArgs]{Args: PrefillArgs{TaskID: taskID}})
			} else {
				var sourceSet int64
				if err := pool.QueryRow(ctx, `SELECT source_set_version FROM file_versions WHERE id=$1`, version.ID).Scan(&sourceSet); err != nil {
					t.Fatal(err)
				}
				call, startErr := service.Analyze(ctx, automation.Admission{Actor: actor, CanEditSource: true}, file.ID, "delete-during-analysis", automation.AnalyzeArguments{FileVersionID: version.ID, SourceSetVersion: sourceSet, Mode: "both"})
				if startErr != nil {
					t.Fatal(startErr)
				}
				taskID = call.ID
				analyzer.beforeReturn = remove
				err = (&AnalysisWorker{Service: service}).Work(ctx, &river.Job[AnalysisArgs]{Args: AnalysisArgs{TaskID: taskID}})
			}
			if err != nil {
				t.Fatal("removed running task returned a retryable failure", err)
			}
			var files, sources, tasks, jobs int
			if err := pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM files WHERE id=$1),(SELECT count(*) FROM sources WHERE file_version_id=$2),(SELECT count(*) FROM prefill_tasks WHERE id=$3)+(SELECT count(*) FROM analysis_tasks WHERE id=$3),(SELECT count(*) FROM river_job WHERE args->>'task_id'=$4)`, file.ID, version.ID, taskID, strconv.FormatInt(taskID, 10)).Scan(&files, &sources, &tasks, &jobs); err != nil || files+sources+tasks+jobs != 0 {
				t.Fatal("late response resurrected deleted data or queue work", files, sources, tasks, jobs, err)
			}
		})
	}
}

func verifyPageDeleteLockOrder(t *testing.T, ctx context.Context, observer *pgxpool.Pool, cfg *pgxpool.Config, documents *editing.DocumentService, actor biz.Actor, projectID int64) {
	t.Helper()
	file, err := documents.CreateFile(ctx, actor, editing.FileDraft{ProjectID: projectID, Kind: "text", Name: "lock order"})
	if err != nil {
		t.Fatal(err)
	}
	parallelCfg := cfg.Copy()
	parallelCfg.MaxConns = 2
	parallelCfg.ConnConfig.RuntimeParams["application_name"] = "page-delete-lock-order"
	pool, err := pgxpool.NewWithConfig(ctx, parallelCfg)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	repo, err := NewEditingRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	deleter, err := editing.NewDocumentService(repo)
	if err != nil {
		t.Fatal(err)
	}
	bounded, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	tx, err := pool.Begin(bounded)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(context.Background())
	if _, err := tx.Exec(bounded, `SELECT id FROM files WHERE id=$1 FOR UPDATE`, file.ID); err != nil {
		t.Fatal(err)
	}
	result := make(chan error, 1)
	go func() {
		result <- deleter.DeleteFile(bounded, actor, editing.FileDelete{ID: file.ID, ExpectedVersion: file.Version})
	}()
	for {
		var waiting bool
		if err := observer.QueryRow(bounded, `SELECT EXISTS(SELECT 1 FROM pg_stat_activity WHERE datname=current_database() AND application_name='page-delete-lock-order' AND wait_event_type='Lock' AND query LIKE '%files%')`).Scan(&waiting); err != nil {
			t.Fatal("delete never reached the file lock", err)
		}
		if waiting {
			break
		}
		select {
		case err := <-result:
			t.Fatal("delete did not wait for the existing file writer", err)
		case <-bounded.Done():
			t.Fatal("delete did not reach its file lock")
		case <-time.After(10 * time.Millisecond):
		}
	}
	// This FK takes project KEY SHARE after the file lock. Directory serialization must allow
	// it to finish while deletion already holds its chapter lock and waits for this file.
	if err := postgres.Notify(bounded, tx, projectID, file.ID, "file"); err != nil {
		t.Fatal("ordinary file notification deadlocked against deletion", err)
	}
	if err := tx.Commit(bounded); err != nil {
		t.Fatal(err)
	}
	if err := <-result; err != nil {
		t.Fatal("delete failed after the ordinary writer committed", err)
	}
}

func TestSequentialTaskBatchSkipsTerminalReceiptsAndContinuesRecordedFailures(t *testing.T) {
	ids := []int64{9, 2, 4, 1, 5, 6, 7, 8}
	states := map[int64]string{9: "queued", 2: "succeeded", 4: "failed", 1: "cancelled", 5: "awaiting_save", 7: "queued", 8: "queued"}
	missing := &biz.Error{Code: biz.CodeNotFound, Message: "page task was deleted"}
	read := func(_ context.Context, id int64) (string, error) {
		state, ok := states[id]
		if !ok {
			return "", missing
		}
		return state, nil
	}
	var calls []int64
	run := func(_ context.Context, id int64) error {
		calls = append(calls, id)
		switch id {
		case 9:
			states[id] = "failed"
			return errors.New("recorded provider failure")
		case 7:
			delete(states, id)
			return missing
		default:
			states[id] = "succeeded"
			return nil
		}
	}
	if err := runTaskBatch(context.Background(), ids, read, run); err != nil || !reflect.DeepEqual(calls, []int64{9, 7, 8}) {
		t.Fatal("batch lost canonical order, repeated terminal work, or stopped on a recorded model failure", calls, err)
	}
	calls = nil
	if err := runTaskBatch(context.Background(), ids, read, run); err != nil || len(calls) != 0 {
		t.Fatal("batch replay called paid work again", calls, err)
	}
}

func TestSequentialTaskBatchCancellationResumesUnfinishedPagesAndStoredResults(t *testing.T) {
	states := map[int64]string{3: "queued", 2: "queued", 1: "queued"}
	responses := map[int64]bool{}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	paid := 0
	var calls []int64
	read := func(_ context.Context, id int64) (string, error) { return states[id], nil }
	run := func(ctx context.Context, id int64) error {
		calls = append(calls, id)
		states[id] = "running"
		if !responses[id] {
			paid++
			responses[id] = true
		}
		if id == 2 && len(calls) == 2 {
			cancel()
			return ctx.Err()
		}
		states[id] = "succeeded"
		return nil
	}
	ids := []int64{3, 2, 1}
	if err := runTaskBatch(ctx, ids, read, run); !errors.Is(err, context.Canceled) || !reflect.DeepEqual(calls, []int64{3, 2}) || states[1] != "queued" {
		t.Fatal("cancellation did not stop before the next page", calls, states, err)
	}
	if err := runTaskBatch(context.Background(), ids, read, run); err != nil || !reflect.DeepEqual(calls, []int64{3, 2, 2, 1}) || paid != 3 {
		t.Fatal("resume reran completed work or ignored stored model response", calls, paid, err)
	}
}

func TestSequentialTaskBatchReturnsUnrecordedFailuresForRiverRecovery(t *testing.T) {
	failure := errors.New("receipt storage unavailable")
	for _, readFailure := range []bool{false, true} {
		calls := 0
		read := func(context.Context, int64) (string, error) {
			if readFailure {
				return "", failure
			}
			return "running", nil
		}
		run := func(context.Context, int64) error { calls++; return failure }
		if err := runTaskBatch(context.Background(), []int64{1, 2}, read, run); !errors.Is(err, failure) || calls > 1 {
			t.Fatal("unfinished task was silently consumed or later page started", calls, err)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := runTaskBatch(ctx, []int64{1}, func(context.Context, int64) (string, error) {
		t.Fatal("cancelled batch read a receipt")
		return "", nil
	}, func(context.Context, int64) error { t.Fatal("cancelled batch ran a task"); return nil }); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestBatchWorkersUseRecoverableSlicesWithoutChangingSinglePageTimeout(t *testing.T) {
	if (&AnalysisBatchWorker{}).Timeout(&river.Job[AnalysisBatchArgs]{}) != 10*time.Minute ||
		(&PrefillBatchWorker{}).Timeout(&river.Job[PrefillBatchArgs]{}) != 10*time.Minute {
		t.Fatal("whole chapter jobs need a finite recovery deadline independent of single pages")
	}
	if (&AnalysisWorker{}).Timeout(&river.Job[AnalysisArgs]{}) != 0 || (&PrefillWorker{}).Timeout(&river.Job[PrefillArgs]{}) != 0 {
		t.Fatal("single-page timeout changed")
	}
}

func TestSequentialTaskBatchYieldsBeforeTheNextPaidPageAndResumesReceipts(t *testing.T) {
	states := map[int64]string{3: "succeeded", 2: "queued", 1: "queued"}
	var calls []int64
	read := func(_ context.Context, id int64) (string, error) { return states[id], nil }
	run := func(_ context.Context, id int64) error {
		calls = append(calls, id)
		states[id] = "succeeded"
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	err := runTaskBatch(ctx, []int64{3, 2, 1}, read, run)
	var snooze *river.JobSnoozeError
	if !errors.As(err, &snooze) || snooze.Duration != 0 || len(calls) != 0 || states[2] != "queued" {
		t.Fatal("near-deadline slice started a paid call or consumed pending receipts", calls, states, err)
	}
	if err := runTaskBatch(context.Background(), []int64{3, 2, 1}, read, run); err != nil || !reflect.DeepEqual(calls, []int64{2, 1}) {
		t.Fatal("resumed slice repeated completed work or lost canonical order", calls, err)
	}
}
