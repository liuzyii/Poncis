package data

import (
	"context"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"

	"poncis/backend/internal/biz"
	"poncis/backend/internal/biz/automation"
	"poncis/backend/internal/biz/editing"
	"poncis/backend/internal/data/storage"
)

type inferenceProbe struct {
	t              *testing.T
	pool           *pgxpool.Pool
	calls          int
	beforeGenerate func(automation.TranslationInput)
	beforeReturn   func()
	result         *automation.ModelResult
}

func (model *inferenceProbe) GenerateTranslations(ctx context.Context, input automation.TranslationInput) (automation.ModelResult, automation.ModelMetadata, error) {
	model.t.Helper()
	bounded, cancel := context.WithTimeout(ctx, 300*time.Millisecond)
	defer cancel()
	connection, err := model.pool.Acquire(bounded)
	if err != nil {
		model.t.Fatal("inference holds the only database connection", err)
	}
	connection.Release()
	model.calls++
	if model.beforeGenerate != nil {
		model.beforeGenerate(input)
	}
	items := []automation.Item{}
	for _, source := range input.Sources {
		id := source.ID
		items = append(items, automation.Item{ItemKey: strconv.FormatInt(id, 10), SourceID: &id, Translation: "model text"})
	}
	if model.result != nil {
		items = model.result.Items
	}
	if model.beforeReturn != nil {
		model.beforeReturn()
	}
	return automation.ModelResult{Items: items}, automation.ModelMetadata{Model: "synthetic"}, nil
}

func verifyAutomationWorkflow(t *testing.T, ctx context.Context, pool *pgxpool.Pool, actorID int64, workID int64) {
	t.Helper()
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, query, args...); err != nil {
			t.Fatal(err)
		}
	}
	projectID := fixtureID()
	exec(`INSERT INTO projects(id,project_set_id,name) VALUES($1,$2,'automation workflow')`, projectID, workID)
	var targetID int64
	if err := pool.QueryRow(ctx, `SELECT id FROM targets WHERE project_id=$1`, projectID).Scan(&targetID); err != nil {
		t.Fatal(err)
	}
	makePage := func(name string, order int) (int64, int64) {
		t.Helper()
		fileID, versionID, sourceID := fixtureID(), fixtureID(), fixtureID()
		exec(`INSERT INTO files(id,project_id,name,display_name,kind,order_key) VALUES($1,$2,$3,$3,'text',$4)`, fileID, projectID, name, order)
		exec(`INSERT INTO file_versions(id,file_id,project_id,version_no) VALUES($1,$2,$3,1)`, versionID, fileID, projectID)
		exec(`UPDATE files SET active_version_id=$1 WHERE id=$2`, versionID, fileID)
		exec(`INSERT INTO sources(id,file_version_id,project_id,content) VALUES($1,$2,$3,'original text')`, sourceID, versionID, projectID)
		return fileID, sourceID
	}
	_, firstSource := makePage("first.txt", 10)
	_, secondSource := makePage("second.txt", 20)
	workers := river.NewWorkers()
	river.AddWorker(workers, &PrefillWorker{})
	river.AddWorker(workers, &AnalysisWorker{})
	river.AddWorker(workers, &AnalysisBatchWorker{})
	river.AddWorker(workers, &PrefillBatchWorker{})
	queue, err := river.NewClient(riverpgxv5.New(pool), &river.Config{Schema: "app", Workers: workers})
	if err != nil {
		t.Fatal(err)
	}
	repo, err := NewAutomationRepository(pool, queue)
	if err != nil {
		t.Fatal(err)
	}
	store, err := storage.NewStorage(storage.Config{StorageProvider: "local", LocalStorageDir: t.TempDir(), PublicURL: "http://example.test", SessionSecret: strings.Repeat("s", 32)}, false)
	if err != nil {
		t.Fatal(err)
	}
	model := &inferenceProbe{t: t, pool: pool}
	service, err := automation.NewService(repo, store, nil, model)
	if err != nil {
		t.Fatal(err)
	}
	admission := automation.Admission{Actor: biz.Actor{ID: actorID}, CanEditTranslation: true}
	ids, err := service.Start(ctx, admission, projectID, "multi-page", automation.StartInput{TargetID: targetID})
	if err != nil || len(ids) != 2 {
		t.Fatal("translation-only capability cannot admit two original-text pages", ids, err)
	}
	if err = runPrefillAndApply(ctx, service, ids[0]); err != nil {
		t.Fatal("first translation without an image or current row failed", err)
	}
	var original, translation string
	if err = pool.QueryRow(ctx, `SELECT s.content,t.content FROM sources s JOIN translations t ON t.source_id=s.id AND t.target_id=$2 WHERE s.id=$1`, firstSource, targetID).Scan(&original, &translation); err != nil || original != "original text" || translation != "model text" {
		t.Fatal("prefill changed original instead of shared translation", original, translation, err)
	}
	again, err := service.Start(ctx, admission, projectID, "multi-page", automation.StartInput{TargetID: targetID})
	if err != nil || len(again) != 2 || again[0] != ids[0] || again[1] != ids[1] {
		t.Fatal("chapter receipt changed after a page was filled", again, err)
	}
	editingRepo, err := NewEditingRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	editor, err := editing.NewService(editingRepo)
	if err != nil {
		t.Fatal(err)
	}
	model.beforeReturn = func() {
		if _, err := editor.SaveTranslation(ctx, biz.Actor{ID: actorID}, editing.SaveTranslationCommand{SourceID: secondSource, TargetID: targetID, Content: "manual during inference"}); err != nil {
			t.Fatal(err)
		}
	}
	if err = runPrefillAndApply(ctx, service, ids[1]); err != nil {
		t.Fatal(err)
	}
	model.beforeReturn = nil
	if err = pool.QueryRow(ctx, `SELECT content FROM translations WHERE source_id=$1 AND target_id=$2`, secondSource, targetID).Scan(&translation); err != nil || translation != "manual during inference" {
		t.Fatal("late manual draft overwritten", translation, err)
	}
	task, err := repo.Task(ctx, ids[1])
	if err != nil || task.FilledCount != 0 || task.SkippedCount != 1 || task.Status != "succeeded" {
		t.Fatal("manual edit not reflected in task result", task, err)
	}
	// Failing the final notification must roll back text, but retain the paid response for retry.
	thirdPage, thirdSource := makePage("retry.txt", 30)
	third, err := service.Start(ctx, admission, projectID, "retry-page", automation.StartInput{TargetID: targetID, ScopeFileID: &thirdPage})
	if err != nil || len(third) != 1 {
		t.Fatal(third, err)
	}
	model.beforeReturn = func() {
		exec(`CREATE FUNCTION app.reject_automation_notification() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'synthetic final failure'; END $$; CREATE TRIGGER reject_automation_notification BEFORE INSERT ON outbox FOR EACH ROW EXECUTE FUNCTION app.reject_automation_notification()`)
	}
	before := model.calls
	if err = runPrefillAndApply(ctx, service, third[0]); err == nil {
		t.Fatal("final notification failure swallowed")
	}
	model.beforeReturn = nil
	exec(`DROP TRIGGER reject_automation_notification ON outbox; DROP FUNCTION app.reject_automation_notification()`)
	failed, err := repo.Task(ctx, third[0])
	if err != nil || failed.Status != "failed" || failed.Result == nil {
		t.Fatal("paid response lost on commit failure", failed, err)
	}
	if _, err = service.Retry(ctx, admission.Actor, third[0]); err != nil {
		t.Fatal(err)
	}
	offline, err := automation.NewService(repo, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err = runPrefillAndApply(ctx, offline, third[0]); err != nil || model.calls != before+1 {
		t.Fatal("retry made another paid model call", model.calls, before, err)
	}
	if err = pool.QueryRow(ctx, `SELECT content FROM translations WHERE source_id=$1 AND target_id=$2`, thirdSource, targetID).Scan(&translation); err != nil || translation != "model text" {
		t.Fatal("retained response was not applied", translation, err)
	}
	// Automatic translation admits only nonblank existing originals and batches one page's
	// entries with the project's background and shared project-set glossary. A manual draft
	// arriving during inference still wins over the otherwise usable model response.
	automaticPage, automaticFirst := makePage("automatic-translation.txt", 35)
	var automaticVersion int64
	if err = pool.QueryRow(ctx, `SELECT active_version_id FROM files WHERE id=$1`, automaticPage).Scan(&automaticVersion); err != nil {
		t.Fatal(err)
	}
	automaticSecond, automaticBlank, automaticTerm := fixtureID(), fixtureID(), fixtureID()
	exec(`UPDATE projects SET description='短編ミステリーの会話。固有名は共有術語を優先。' WHERE id=$1`, projectID)
	exec(`UPDATE sources SET content='東京へ。',order_key=10 WHERE id=$1`, automaticFirst)
	exec(`INSERT INTO sources(id,file_version_id,project_id,content,order_key) VALUES($1,$3,$4,'着いた？',20),($2,$3,$4,E' \t ',30)`, automaticSecond, automaticBlank, automaticVersion, projectID)
	exec(`INSERT INTO terms(id,term_base_id,source,target,tip,last_editor_name) SELECT $1,id,'東京','东京','地名','synthetic editor' FROM term_bases WHERE project_set_id=$2`, automaticTerm, workID)
	defer exec(`DELETE FROM terms WHERE id=$1`, automaticTerm)
	automatic, err := service.Start(ctx, admission, projectID, "existing-originals-only", automation.StartInput{TargetID: targetID, ScopeFileID: &automaticPage, ExistingSourcesOnly: true})
	if err != nil || len(automatic) != 1 {
		t.Fatal("automatic translation did not admit its nonblank original entries", automatic, err)
	}
	model.beforeGenerate = func(input automation.TranslationInput) {
		if input.InitialPage || len(input.Sources) != 2 || input.Sources[0].ID != automaticFirst || input.Sources[0].Content != "東京へ。" || input.Sources[1].ID != automaticSecond || input.Sources[1].Content != "着いた？" {
			t.Fatal("automatic translation included a blank original or lost batch order", input.Sources)
		}
		if input.Context == nil || input.Context.Project.Name != "automation workflow" || input.Context.Project.Description != "短編ミステリーの会話。固有名は共有術語を優先。" || input.Context.CurrentPage.FileID != automaticPage {
			t.Fatal("automatic translation lost the frozen project name, description or current page", input.Context)
		}
		foundTerm := false
		for _, term := range input.Terms {
			if term.ID == automaticTerm && term.Source == "東京" && term.Target == "东京" && term.Tip == "地名" {
				foundTerm = true
			}
		}
		if !foundTerm {
			t.Fatal("automatic translation lost the shared project-set glossary", input.Terms)
		}
	}
	model.beforeReturn = func() {
		if _, err := editor.SaveTranslation(ctx, biz.Actor{ID: actorID}, editing.SaveTranslationCommand{SourceID: automaticSecond, TargetID: targetID, Content: "manual during automatic translation"}); err != nil {
			t.Fatal(err)
		}
	}
	before = model.calls
	err = runPrefillAndApply(ctx, service, automatic[0])
	model.beforeGenerate, model.beforeReturn = nil, nil
	if err != nil || model.calls != before+1 {
		t.Fatal("automatic translation was not one page-level model batch", model.calls, before, err)
	}
	if err = pool.QueryRow(ctx, `SELECT content FROM translations WHERE source_id=$1 AND target_id=$2`, automaticFirst, targetID).Scan(&translation); err != nil || translation != "model text" {
		t.Fatal("automatic translation did not fill its eligible original", translation, err)
	}
	if err = pool.QueryRow(ctx, `SELECT content FROM translations WHERE source_id=$1 AND target_id=$2`, automaticSecond, targetID).Scan(&translation); err != nil || translation != "manual during automatic translation" {
		t.Fatal("automatic translation replaced the late manual draft", translation, err)
	}
	var blankTranslations int
	if err = pool.QueryRow(ctx, `SELECT count(*) FROM translations WHERE source_id=$1 AND target_id=$2`, automaticBlank, targetID).Scan(&blankTranslations); err != nil || blankTranslations != 0 {
		t.Fatal("blank original received an automatic translation", blankTranslations, err)
	}
	if err = pool.QueryRow(ctx, `SELECT content FROM sources WHERE id=$1`, automaticBlank).Scan(&original); err != nil || original != " \t " {
		t.Fatal("automatic translation rewrote the blank original", original, err)
	}
	task, err = repo.Task(ctx, automatic[0])
	if err != nil || task.FilledCount != 1 || task.SkippedCount != 1 || task.Status != "succeeded" {
		t.Fatal("automatic translation did not report one fill and one protected draft", task, err)
	}
	// Archival blocks fresh admission and already admitted work before inference. If it occurs
	// during inference, the paid answer is retained without changing the archived document.
	archivePage, archiveSource := makePage("archived-during-prefill.txt", 37)
	archiveIDs, err := service.Start(ctx, admission, projectID, "admitted-before-archive", automation.StartInput{TargetID: targetID, ScopeFileID: &archivePage})
	if err != nil || len(archiveIDs) != 1 {
		t.Fatal(archiveIDs, err)
	}
	exec(`UPDATE projects SET status='archived' WHERE id=$1`, projectID)
	if _, err = service.Start(ctx, admission, projectID, "refused-after-archive", automation.StartInput{TargetID: targetID, ScopeFileID: &archivePage}); err == nil {
		t.Fatal("archived project admitted automatic translation")
	}
	before = model.calls
	if err = runPrefillAndApply(ctx, service, archiveIDs[0]); err == nil || model.calls != before {
		t.Fatal("archived prefill made a new paid call", err, model.calls, before)
	}
	exec(`UPDATE projects SET status='active' WHERE id=$1`, projectID)
	if _, err = service.Retry(ctx, admission.Actor, archiveIDs[0]); err != nil {
		t.Fatal(err)
	}
	model.beforeReturn = func() { exec(`UPDATE projects SET status='archived' WHERE id=$1`, projectID) }
	err = runPrefillAndApply(ctx, service, archiveIDs[0])
	model.beforeReturn = nil
	if err == nil || model.calls != before+1 {
		t.Fatal("prefill wrote a project archived during inference", err)
	}
	task, err = repo.Task(ctx, archiveIDs[0])
	if err != nil || task.Status != "failed" || task.Result == nil {
		t.Fatal("archive lost the complete paid prefill response", task, err)
	}
	if _, err = service.Retry(ctx, admission.Actor, archiveIDs[0]); err == nil {
		t.Fatal("archived project admitted a new translation retry")
	}
	var archiveTranslations int
	if err = pool.QueryRow(ctx, `SELECT count(*) FROM translations WHERE source_id=$1`, archiveSource).Scan(&archiveTranslations); err != nil || archiveTranslations != 0 {
		t.Fatal("archived project received a late model translation", archiveTranslations, err)
	}
	exec(`UPDATE projects SET status='active' WHERE id=$1`, projectID)
	if _, err = service.Retry(ctx, admission.Actor, archiveIDs[0]); err != nil {
		t.Fatal(err)
	}
	if err = runPrefillAndApply(ctx, offline, archiveIDs[0]); err != nil || model.calls != before+1 {
		t.Fatal("restored project did not reuse its paid prefill response", err)
	}
	// An already admitted task stays usable after its initiator is disabled; new entry auth is separate.
	fourthPage, _ := makePage("admitted.txt", 40)
	fourth, err := service.Start(ctx, admission, projectID, "admitted", automation.StartInput{TargetID: targetID, ScopeFileID: &fourthPage})
	if err != nil || len(fourth) != 1 {
		t.Fatal(fourth, err)
	}
	exec(`UPDATE users SET disabled=true WHERE id=$1`, actorID)
	defer exec(`UPDATE users SET disabled=false WHERE id=$1`, actorID)
	if err = runPrefillAndApply(ctx, service, fourth[0]); err != nil {
		t.Fatal("admitted worker repeated account authorization", err)
	}
}

func verifyAutomationRepository(t *testing.T, ctx context.Context, pool *pgxpool.Pool, actorID int64, workID int64) {
	t.Helper()
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, query, args...); err != nil {
			t.Fatal(err)
		}
	}
	projectID, fileID, versionID, sourceID := fixtureID(), fixtureID(), fixtureID(), fixtureID()
	exec(`INSERT INTO projects(id,project_set_id,name,description) VALUES($1,$2,'automation chapter','文脈')`, projectID, workID)
	var targetID int64
	if err := pool.QueryRow(ctx, `SELECT id FROM targets WHERE project_id=$1`, projectID).Scan(&targetID); err != nil {
		t.Fatal(err)
	}
	exec(`INSERT INTO files(id,project_id,name,display_name,kind,order_key) VALUES($1,$2,'page.jpg','page','image',10)`, fileID, projectID)
	exec(`INSERT INTO file_versions(id,file_id,project_id,version_no) VALUES($1,$2,$3,1)`, versionID, fileID, projectID)
	exec(`UPDATE files SET active_version_id=$1 WHERE id=$2`, versionID, fileID)
	exec(`INSERT INTO sources(id,project_id,file_version_id,content) VALUES($1,$2,$3,'東京')`, sourceID, projectID, versionID)
	exec(`INSERT INTO translations(id,source_id,target_id,project_id,contributor_id,content,source_text_version,selected,selector_id,selected_at) VALUES($5,$1,$2,$3,$4,'东京',1,true,$4,now())`, sourceID, targetID, projectID, actorID, fixtureID())
	workers := river.NewWorkers()
	river.AddWorker(workers, &PrefillWorker{})
	river.AddWorker(workers, &AnalysisWorker{})
	river.AddWorker(workers, &AnalysisBatchWorker{})
	river.AddWorker(workers, &PrefillBatchWorker{})
	queue, err := river.NewClient(riverpgxv5.New(pool), &river.Config{Schema: "app", Workers: workers})
	if err != nil {
		t.Fatal(err)
	}
	repository, err := NewAutomationRepository(pool, queue)
	if err != nil {
		t.Fatal(err)
	}
	var taskID, analysisID int64
	err = repository.Within(ctx, actorID, func(w automation.Writer) error {
		pages, err := w.Pages(ctx, projectID, &fileID)
		if err != nil {
			return err
		}
		if len(pages) != 1 || pages[0].ID != fileID {
			t.Fatal("page scope does not contain its own active image")
		}
		lines, err := w.LiveSources(ctx, versionID)
		if err != nil {
			return err
		}
		if len(lines) != 1 || lines[0].ID != sourceID {
			t.Fatal("source capture lost current original")
		}
		captured, terms, err := w.CaptureContext(ctx, projectID, targetID, fileID)
		if err != nil {
			return err
		}
		if captured.Project.Name != "automation chapter" || captured.Project.Description != "文脈" || captured.CurrentPage.FileVersionID != versionID || len(captured.CurrentPage.Sources) != 1 || captured.CurrentPage.Sources[0].Translation != "东京" {
			t.Fatal("captured context lost chapter, page or shared translation")
		}
		task, err := w.CreateTask(ctx, projectID, targetID, actorID, "isolated-request-key", automation.Input{
			FileID: fileID, FileVersionID: versionID, SourceSetVersion: 1, SourceLanguage: "ja", TargetLanguage: "zh-CN",
			Sources: []automation.SourceInput{{Source: lines[0]}}, Terms: terms, Context: &captured})
		if err != nil {
			return err
		}
		taskID = task.ID
		if err := w.EnqueueTask(ctx, taskID); err != nil {
			return err
		}
		analysis, err := w.CreateAnalysis(ctx, projectID, fileID, actorID, automation.AnalyzeArguments{FileVersionID: versionID, SourceSetVersion: 1, Mode: "text"}, automation.AnalysisSnapshot{SourceLanguage: "ja", Sources: lines}, 0)
		if err != nil {
			return err
		}
		analysisID = analysis.ID
		return w.EnqueueAnalysis(ctx, analysisID)
	})
	if err != nil {
		t.Fatal("real automation transaction failed", err)
	}
	err = repository.WithinExtraction(ctx, actorID, func(w automation.ExtractionWriter) error {
		input, err := w.TermInput(ctx, projectID, targetID, true)
		if err != nil {
			return err
		}
		if len(input.Pairs) != 1 || input.Pairs[0].Target != "东京" || input.Existing.BaseID == 0 {
			t.Fatal("extraction lost selected pair or work bank")
		}
		state, err := w.ExtractionState(ctx, projectID, targetID)
		if err != nil {
			return err
		}
		if state.Base.ID != input.Existing.BaseID || state.Running {
			t.Fatal("extraction state is not tied to the owning work")
		}
		if _, err := w.ClaimExtraction(ctx, projectID); err != nil {
			return err
		}
		state, err = w.ExtractionState(ctx, projectID, targetID)
		if err != nil {
			return err
		}
		if !state.Running || state.Token == nil {
			t.Fatal("database-clock claim is not live")
		}
		return nil
	})
	if err != nil {
		t.Fatal("real extraction transaction failed", err)
	}
	task, err := repository.Task(ctx, taskID)
	if err != nil || task.Input.FileVersionID != versionID || task.Input.Sources[0].Source.ID != sourceID || task.Status != "queued" {
		t.Fatal("durable prefill task lost captured input", err)
	}
	analysis, err := repository.Analysis(ctx, analysisID)
	if err != nil || analysis.Snapshot.Sources[0].ID != sourceID || analysis.Arguments.Mode != "text" || analysis.Status != "queued" {
		t.Fatal("durable analysis lost input", err)
	}
	var jobs int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM river_job WHERE ((args->>'task_id')::bigint=$1 AND max_attempts=1) OR ((args->>'task_id')::bigint=$2 AND max_attempts=1)`, taskID, analysisID).Scan(&jobs); err != nil || jobs != 2 {
		t.Fatal("task and paid analysis queue policy diverged", err)
	}
	// A response which arrives after a user cancellation may be retained as a paid receipt,
	// but neither that write nor interrupted-worker cleanup may resurrect the task.
	service, err := automation.NewService(repository, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = service.Cancel(ctx, biz.Actor{ID: actorID}, taskID); err != nil {
		t.Fatal(err)
	}
	if _, err = service.ChangeAnalysis(ctx, biz.Actor{ID: actorID}, analysisID, false); err != nil {
		t.Fatal(err)
	}
	result := automation.ModelResult{Items: []automation.Item{{ItemKey: "paid", SourceID: &sourceID, Translation: "already arrived"}}}
	metadata := automation.ModelMetadata{Model: "synthetic paid receipt"}
	if _, err = repository.SaveTaskResponse(ctx, taskID, result, metadata); err != nil {
		t.Fatal(err)
	}
	if _, err = repository.SaveAnalysisResponse(ctx, analysisID, result, metadata); err != nil {
		t.Fatal(err)
	}
	if err = repository.FailTask(ctx, taskID, "commit_failed"); err != nil {
		t.Fatal(err)
	}
	if err = repository.FailAnalysis(ctx, analysisID, "commit_failed"); err != nil {
		t.Fatal(err)
	}
	task, err = repository.Task(ctx, taskID)
	if err != nil || task.Status != "cancelled" || task.Result == nil || task.Error != nil {
		t.Fatal("late paid prefill receipt overwrote cancellation", task, err)
	}
	analysis, err = repository.Analysis(ctx, analysisID)
	if err != nil || analysis.Status != "cancelled" || analysis.Result == nil || analysis.Error != nil {
		t.Fatal("late paid analysis receipt overwrote cancellation", analysis, err)
	}
	if err = runPrefillAndApply(ctx, service, taskID); err != nil {
		t.Fatal("cancelled prefill reran", err)
	}
	if err = runAnalysisAndApply(ctx, service, analysisID); err != nil {
		t.Fatal("cancelled analysis reran", err)
	}
}
