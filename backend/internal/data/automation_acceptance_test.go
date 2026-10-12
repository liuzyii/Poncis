package data

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"reflect"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"

	"poncis/backend/internal/biz"
	"poncis/backend/internal/biz/automation"
	"poncis/backend/internal/biz/delivery"
	"poncis/backend/internal/biz/editing"
	"poncis/backend/internal/biz/terminology"
	"poncis/backend/internal/data/postgres"
	"poncis/backend/internal/data/storage"
)

// These acceptance helpers model two separate user actions: compute a draft, then save it.
// Draft-only assertions below call Run and RunAnalysis directly.
func runPrefillAndApply(ctx context.Context, service *automation.Service, id int64) error {
	if err := service.Run(ctx, id); err != nil {
		return err
	}
	task, err := service.Get(ctx, id)
	if err != nil || task.Status != "awaiting_save" || task.Result == nil {
		return err
	}
	_, err = service.Apply(ctx, biz.Actor{ID: task.InitiatedBy}, id, *task.Result)
	return err
}

func runAnalysisAndApply(ctx context.Context, service *automation.Service, id int64) error {
	if err := service.RunAnalysis(ctx, id); err != nil {
		return err
	}
	task, err := service.GetAnalysis(ctx, id)
	if err != nil || task.Status != "awaiting_save" || task.Result == nil {
		return err
	}
	_, err = service.ApplyAnalysis(ctx, biz.Actor{ID: task.InitiatedBy}, id, *task.Result)
	return err
}

// This entry covers automation independently of the older all-domain acceptance test. Its
// database name and empty-schema guard prevent accidentally testing against development data.
func TestAutomationPostgresBoundaries(t *testing.T) {
	dsn := os.Getenv("PONCIS_AUTOMATION_TEST_DSN")
	if dsn == "" {
		t.Skip("requires a disposable PONCIS_AUTOMATION_TEST_DSN")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil || cfg.ConnConfig.Database != "poncis_ddd_automation_test" {
		t.Fatal("requires the explicit disposable poncis_ddd_automation_test database")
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
	pageDeleteExec(t, ctx, pool, `CREATE SCHEMA app`)
	if err := postgres.Initialize(ctx, pool, postgres.Options{Schema: "app"}); err != nil {
		t.Fatal(err)
	}
	actorID, teamID, workID := fixtureID(), fixtureID(), fixtureID()
	pageDeleteExec(t, ctx, pool, `INSERT INTO users(id,name,email,password_hash) VALUES($1,'automation editor','automation@example.invalid','synthetic')`, actorID)
	pageDeleteExec(t, ctx, pool, `INSERT INTO teams(id,name) VALUES($1,'automation team')`, teamID)
	pageDeleteExec(t, ctx, pool, `INSERT INTO project_sets(id,team_id,name,source_language,target_language) VALUES($1,$2,'automation work','ja','zh-CN')`, workID, teamID)
	t.Run("durable repository and queue policy", func(t *testing.T) { verifyAutomationRepository(t, ctx, pool, actorID, workID) })
	t.Run("prefill baseline and paid-response retry", func(t *testing.T) { verifyAutomationWorkflow(t, ctx, pool, actorID, workID) })
	t.Run("image baseline and admission replay", func(t *testing.T) { verifyAutomationImageWorkflow(t, ctx, pool, actorID, workID) })
	t.Run("human edits versus prefill", func(t *testing.T) { verifyPrefillInterleavings(t, ctx, pool, actorID, teamID) })
	t.Run("analysis fields and cancellation", func(t *testing.T) { verifyAnalysisInterleavings(t, ctx, pool, actorID, teamID) })
	t.Run("extraction claims cache and atomic merge", func(t *testing.T) { verifyExtractionInterleavings(t, ctx, pool, actorID, teamID) })
	t.Run("task replay and process recovery", func(t *testing.T) { verifyAutomationTaskLifecycle(t, ctx, pool, actorID, teamID) })
	t.Run("read-only text-check snapshots", func(t *testing.T) { verifyAutomationCheckSnapshot(t, ctx, pool, actorID, teamID) })
	t.Run("extraction submission and prefill admission share a lock order", func(t *testing.T) { verifyExtractionAdmissionLockOrder(t, ctx, cfg, actorID, teamID) })
	t.Run("saved original terminology scope", func(t *testing.T) { verifyExtractionSourceScope(t, ctx, pool, actorID, teamID) })
	t.Run("model drafts require an explicit save", func(t *testing.T) { verifyAutomationDraftSaving(t, ctx, pool, actorID, teamID) })
	t.Run("page image replacement and atomic clear", func(t *testing.T) { verifyPageCommands(t, ctx, pool, actorID, teamID) })
	t.Run("unusable answers and retained analysis retry", func(t *testing.T) { verifyAutomationResponseRetry(t, ctx, pool, actorID, teamID) })
	t.Run("concurrent request replay", func(t *testing.T) { verifyConcurrentAutomationAdmission(t, ctx, cfg, actorID, teamID) })
	t.Run("sequential project batches", func(t *testing.T) { verifySequentialProjectBatches(t, ctx, pool, actorID, teamID) })
	t.Run("retry admission and page deletion share a lock order", func(t *testing.T) { verifyRetryDeletionLockOrder(t, ctx, cfg, actorID, teamID) })
}

type deletionPauseRepository struct {
	*EditingRepository
	reached chan struct{}
	release chan struct{}
}

func (r *deletionPauseRepository) WithinDocument(ctx context.Context, actor int64, run func(editing.DocumentWriter) error) error {
	return r.EditingRepository.WithinDocument(ctx, actor, func(w editing.DocumentWriter) error {
		return run(&deletionPauseWriter{DocumentWriter: w, reached: r.reached, release: r.release})
	})
}

type deletionPauseWriter struct {
	editing.DocumentWriter
	reached chan struct{}
	release chan struct{}
}

func (w *deletionPauseWriter) LockChapter(ctx context.Context, id int64) (bool, error) {
	archived, err := w.DocumentWriter.LockChapter(ctx, id)
	if err != nil {
		return false, err
	}
	close(w.reached)
	select {
	case <-w.release:
		return archived, nil
	case <-ctx.Done():
		return false, ctx.Err()
	}
}

func verifyRetryDeletionLockOrder(t *testing.T, parent context.Context, cfg *pgxpool.Config, actor, team int64) {
	for _, kind := range []string{"prefill", "analysis"} {
		t.Run(kind, func(t *testing.T) {
			cfg := cfg.Copy()
			cfg.MaxConns = 3
			cfg.ConnConfig.RuntimeParams["application_name"] = "poncis-retry-delete-boundary"
			ctx, cancel := context.WithTimeout(parent, 5*time.Second)
			defer cancel()
			pool, err := pgxpool.NewWithConfig(ctx, cfg)
			if err != nil {
				t.Fatal(err)
			}
			defer pool.Close()
			f := newAutomationFixture(t, ctx, pool, actor, team)
			file, version, _ := f.page("image", "original text")
			model := &inferenceProbe{t: t, pool: pool}
			service := f.service(&pageAnalysisProbe{inferenceProbe: model, x: 0.3}, model)
			id := int64(0)
			table := "prefill_tasks"
			if kind == "prefill" {
				id = f.start(service, file.ID)
			} else {
				id = f.analyze(service, file, version, "markers", false)
				table = "analysis_tasks"
			}
			f.exec(`UPDATE `+table+` SET status='failed' WHERE id=$1`, id)
			reached, release := make(chan struct{}), make(chan struct{})
			defer func() {
				select {
				case <-release:
				default:
					close(release)
				}
			}()
			retrying, err := automation.NewService(f.repo, nil, nil, nil)
			if err != nil {
				t.Fatal(err)
			}
			edits, err := NewEditingRepository(pool)
			if err != nil {
				t.Fatal(err)
			}
			deleting, err := editing.NewDocumentService(&deletionPauseRepository{EditingRepository: edits, reached: reached, release: release})
			if err != nil {
				t.Fatal(err)
			}
			retryDone, deleteDone := make(chan error, 1), make(chan error, 1)
			// Deletion already owns the project. A task-first retry would then create a cycle:
			// retry waits for the project while deletion waits for the task it must remove.
			go func() {
				deleteDone <- deleting.DeleteFile(ctx, f.actor, editing.FileDelete{ID: file.ID, ExpectedVersion: file.Version})
			}()
			select {
			case <-reached:
			case err := <-deleteDone:
				t.Fatal("deletion could not reach its project lock", err)
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
			go func() {
				var err error
				if kind == "prefill" {
					_, err = retrying.Retry(ctx, f.actor, id)
				} else {
					_, err = retrying.ChangeAnalysis(ctx, f.actor, id, true)
				}
				retryDone <- err
			}()
			for {
				select {
				case err := <-retryDone:
					t.Fatal("retry bypassed the deletion's project lock", err)
				default:
				}
				var waiting bool
				if err := pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM pg_stat_activity WHERE application_name='poncis-retry-delete-boundary' AND wait_event_type='Lock')`).Scan(&waiting); err != nil {
					t.Fatal(err)
				}
				if waiting {
					break
				}
				time.Sleep(5 * time.Millisecond)
			}
			close(release)
			if err := <-deleteDone; err != nil {
				t.Fatal("retry and deletion deadlocked", err)
			}
			requireAutomationCode(t, <-retryDone, biz.CodeNotFound)
			var tasks, jobs int
			if err := pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM `+table+` WHERE id=$1),(SELECT count(*) FROM river_job WHERE (args->>'task_id')::bigint=$1)`, id).Scan(&tasks, &jobs); err != nil || tasks != 0 || jobs != 0 || model.calls != 0 {
				t.Fatal("deletion retained retry work or called the model", tasks, jobs, model.calls, err)
			}
		})
	}
}

// Both whole-chapter workflows freeze visible pages in the same order and persist one resumable job.
func verifySequentialProjectBatches(t *testing.T, ctx context.Context, pool *pgxpool.Pool, actor, team int64) {
	for _, kind := range []string{"analysis", "prefill"} {
		t.Run(kind, func(t *testing.T) {
			f := newAutomationFixture(t, ctx, pool, actor, team)
			files := []editing.File{}
			lines := []editing.Source{}
			for _, order := range []int64{30, 10, 10} {
				file, _, sources := f.page("image", "human original")
				f.exec(`UPDATE files SET order_key=$2 WHERE id=$1`, file.ID, order)
				files, lines = append(files, file), append(lines, sources[0])
			}
			complete, _, completeSources := f.page("image", "completed by hand")
			f.exec(`UPDATE files SET order_key=40 WHERE id=$1`, complete.ID)
			f.edit(completeSources[0], editing.SourcePatch{X: new(0.1), Y: new(0.2), PositionType: new("inside")})
			f.save(completeSources[0].ID, "manual translation")
			noText, noTextVersion, _ := f.page("image")
			f.exec(`UPDATE file_versions SET no_text=true WHERE id=$1`, noTextVersion.ID)
			_, noAssetVersion, _ := f.page("image")
			f.exec(`UPDATE file_versions SET asset_id=NULL WHERE id=$1`, noAssetVersion.ID)
			f.page("text")
			folder := fixtureID()
			f.exec(`INSERT INTO files(id,project_id,name,display_name,kind,archived) VALUES($1,$2,'hidden ancestor','hidden ancestor','folder',true)`, folder, f.project)
			hidden, _, _ := f.page("image", "hidden original")
			f.exec(`UPDATE files SET parent_id=$2 WHERE id=$1`, hidden.ID, folder)
			if err := f.repo.Within(ctx, actor, func(w automation.Writer) error {
				visible, err := w.Pages(ctx, f.project, &hidden.ID)
				if err != nil || len(visible) != 0 {
					t.Fatal("exact-page scope bypassed its archived ancestor", visible, err)
				}
				return err
			}); err != nil {
				t.Fatal(err)
			}
			calls := []int64{}
			respond := func(sources []automation.ProviderSource) (automation.ModelResult, automation.ModelMetadata, error) {
				if len(sources) != 1 {
					t.Fatal("wrong captured page", sources)
				}
				calls = append(calls, sources[0].ID)
				if len(calls) == 1 {
					return automation.ModelResult{}, automation.ModelMetadata{}, errors.New("synthetic model failure")
				}
				return boundaryResult(sources), automation.ModelMetadata{Model: "synthetic"}, nil
			}
			analyzer := analysisBoundaryFunc(func(_ context.Context, in automation.PageAnalysisInput) (automation.ModelResult, automation.ModelMetadata, error) {
				return respond(in.Sources)
			})
			generator := translationBoundaryFunc(func(_ context.Context, in automation.TranslationInput) (automation.ModelResult, automation.ModelMetadata, error) {
				return respond(in.Sources)
			})
			service := f.service(analyzer, generator)
			admission := automation.Admission{Actor: f.actor, CanEditSource: true, CanEditTranslation: true}
			admit := func() ([]int64, error) {
				if kind == "analysis" {
					return service.AnalyzeProject(ctx, admission, f.project, "chapter-batch", automation.AnalyzeProjectArguments{Mode: "both"})
				}
				return service.Start(ctx, admission, f.project, "chapter-batch", automation.StartInput{TargetID: f.target})
			}
			ids, err := admit()
			if err != nil {
				t.Fatal(err)
			}
			wantFiles := []int64{files[1].ID, files[2].ID, files[0].ID}
			if kind == "analysis" {
				wantFiles = append(wantFiles, complete.ID)
			}
			if len(ids) != len(wantFiles) {
				t.Fatal("ineligible page or missing page in captured batch", ids, wantFiles, noText.ID)
			}
			for i, id := range ids {
				if kind == "analysis" {
					call, err := f.repo.Analysis(ctx, id)
					if err != nil || call.FileID != wantFiles[i] || call.Arguments.Overwrite {
						t.Fatal("analysis order/human policy", call, err)
					}
				} else {
					call, err := f.repo.Task(ctx, id)
					if err != nil || call.Input.FileID != wantFiles[i] {
						t.Fatal("prefill order", call, err)
					}
				}
			}
			encoded, err := json.Marshal(ids)
			if err != nil {
				t.Fatal(err)
			}
			var jobs int
			if err := pool.QueryRow(ctx, `SELECT count(*) FROM river_job WHERE kind=$1 AND args->'task_ids'=$2::jsonb AND max_attempts=3`, kind+"_batch", string(encoded)).Scan(&jobs); err != nil || jobs != 1 {
				t.Fatal("batch job is not durable or has wrong recovery policy", jobs, err)
			}
			// Work normally receives River's 10min slice. Retain the suite cancellation without
			// exposing its shorter 90s harness deadline as the worker's page budget.
			batchCtx, cancelBatch := context.WithCancel(context.WithoutCancel(ctx))
			stopCancellation := context.AfterFunc(ctx, cancelBatch)
			defer cancelBatch()
			defer stopCancellation()
			run := func() error {
				if kind == "analysis" {
					return (&AnalysisBatchWorker{Service: service}).Work(batchCtx, &river.Job[AnalysisBatchArgs]{Args: AnalysisBatchArgs{TaskIDs: ids}})
				}
				return (&PrefillBatchWorker{Service: service}).Work(batchCtx, &river.Job[PrefillBatchArgs]{Args: PrefillBatchArgs{TaskIDs: ids}})
			}
			if err := run(); err != nil {
				t.Fatal("one model failure stopped later pages", err)
			}
			if !reflect.DeepEqual(calls, []int64{lines[1].ID, lines[2].ID, lines[0].ID}) {
				t.Fatal("model calls were not sequential or paid for terminal pages", calls)
			}
			for i, id := range ids {
				wantStatus := "awaiting_save"
				if i == 0 {
					wantStatus = "failed"
				} else if kind == "analysis" && i == len(ids)-1 {
					wantStatus = "succeeded" // This fully marked page needed no model or draft.
				}
				var status string
				if kind == "analysis" {
					call, err := f.repo.Analysis(ctx, id)
					if err != nil {
						t.Fatal(err)
					}
					status = call.Status
				} else {
					call, err := f.repo.Task(ctx, id)
					if err != nil {
						t.Fatal(err)
					}
					status = call.Status
				}
				if status != wantStatus {
					t.Fatal("page receipt did not reach its real terminal status", id, status, wantStatus)
				}
			}
			replayed, err := admit()
			if err != nil || !reflect.DeepEqual(replayed, ids) {
				t.Fatal("admission replay lost frozen batch", replayed, err)
			}
			if err := run(); err != nil || len(calls) != 3 {
				t.Fatal("batch restart paid for an already terminal page", calls, err)
			}
			if err := pool.QueryRow(ctx, `SELECT count(*) FROM river_job WHERE kind=$1 AND args->'task_ids'=$2::jsonb`, kind+"_batch", string(encoded)).Scan(&jobs); err != nil || jobs != 1 {
				t.Fatal("replay enqueued another batch", jobs, err)
			}
			live := f.source(completeSources[0].ID)
			if live.Content != "completed by hand" || live.X == nil || *live.X != 0.1 {
				t.Fatal("chapter automation overwrote human work", live)
			}
		})
	}
}

func verifyExtractionSourceScope(t *testing.T, ctx context.Context, pool *pgxpool.Pool, actor, team int64) {
	t.Run("display order across folders and ordered source evidence", func(t *testing.T) {
		f := newAutomationFixture(t, ctx, pool, actor, team)
		first, _, firstSources := f.page("text", "first created but last displayed")
		second, _, secondSources := f.page("text", "second line", "first line")
		third, _, thirdSources := f.page("text", "tie follows by ID")
		folder := fixtureID()
		f.exec(`INSERT INTO files(id,project_id,name,display_name,kind,order_key) VALUES($1,$2,'visible folder','visible folder','folder',100)`, folder, f.project)
		f.exec(`UPDATE files SET order_key=30 WHERE id=$1`, first.ID)
		f.exec(`UPDATE files SET order_key=10,parent_id=$2 WHERE id=$1`, second.ID, folder)
		f.exec(`UPDATE files SET order_key=10 WHERE id=$1`, third.ID)
		f.exec(`UPDATE sources SET order_key=20 WHERE id=$1`, secondSources[0].ID)
		f.exec(`UPDATE sources SET order_key=10 WHERE id=$1`, secondSources[1].ID)
		for _, source := range append(append(firstSources, secondSources...), thirdSources...) {
			current := f.save(source.ID, "selected evidence")
			if _, err := f.editor.Proofread(ctx, f.actor, editing.ProofreadCommand{ID: current.ID, ExpectedVersion: current.Version, Selected: true}); err != nil {
				t.Fatal(err)
			}
		}
		for _, lock := range []bool{false, true} {
			if err := f.repo.WithinExtraction(ctx, actor, func(w automation.ExtractionWriter) error {
				input, err := w.TermInput(ctx, f.project, f.target, lock)
				if err != nil {
					return err
				}
				ids := make([]int64, len(input.Pairs))
				for i, pair := range input.Pairs {
					ids[i] = pair.SourceID
				}
				want := []int64{secondSources[1].ID, secondSources[0].ID, thirdSources[0].ID, firstSources[0].ID}
				if !reflect.DeepEqual(ids, want) {
					t.Fatalf("term evidence order with lock=%v: got %v, want %v", lock, ids, want)
				}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			if err := f.repo.Within(ctx, actor, func(w automation.Writer) error {
				captured, _, err := w.CaptureContext(ctx, f.project, f.target, second.ID)
				if err != nil {
					return err
				}
				if captured.CurrentPage.FileID != second.ID || len(captured.AdjacentPages) != 1 || captured.AdjacentPages[0].FileID != third.ID || captured.AdjacentPages[0].Relation != "next" {
					t.Fatalf("context did not follow displayed pages across folders: %#v", captured)
				}
				if len(captured.CurrentPage.Sources) != 2 || captured.CurrentPage.Sources[0].SourceID != secondSources[1].ID {
					t.Fatal("context source order differs from editor", captured.CurrentPage.Sources)
				}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
		}
	})
	for _, pair := range []struct{ name, source, target string }{
		{"selected translation with empty original", "", "existing translation"},
		{"selected translation with whitespace original", "\t\n　", "existing translation"},
	} {
		t.Run(pair.name+" does not claim or call a model", func(t *testing.T) {
			f := newAutomationFixture(t, ctx, pool, actor, team)
			_, _, sources := f.page("image", pair.source)
			current := f.save(sources[0].ID, pair.target)
			// Imported data may already contain a selected blank translation. Construct
			// that legacy state directly; the normal proofreading command rightly refuses it.
			f.exec(`UPDATE translations SET selected=true,selector_id=$2,selected_at=now() WHERE id=$1`, current.ID, actor)
			beforeSource := f.source(sources[0].ID)
			result, err := f.extractionService(nil).ExtractTerms(ctx, f.actor, f.project, automation.ExtractTermsArguments{TargetID: f.target})
			requireAutomationCode(t, err, biz.CodeInvalid)
			if result.Added.Count != 0 || result.Added.Terms == nil || result.Conflicts == nil {
				t.Fatal("rejected blank evidence returned terms", result)
			}
			var token *string
			var terms int
			if err := pool.QueryRow(ctx, `SELECT term_extract_token,(SELECT count(*) FROM terms WHERE term_base_id=$2) FROM projects WHERE id=$1`, f.project, f.base).Scan(&token, &terms); err != nil || token != nil || terms != 0 {
				t.Fatal("blank evidence claimed/wrote term work", token, terms, err)
			}
			live := f.source(sources[0].ID)
			if live.Content != beforeSource.Content || live.Version != beforeSource.Version {
				t.Fatal("no-op extraction changed the original", live)
			}
		})
	}
	for _, excluded := range []string{"separator", "ignored", "archived source", "historical version", "archived file"} {
		t.Run(excluded, func(t *testing.T) {
			f := newAutomationFixture(t, ctx, pool, actor, team)
			_, _, valid := f.page("text", "東京から来た")
			current := f.save(valid[0].ID, "来自东京")
			if _, err := f.editor.Proofread(ctx, f.actor, editing.ProofreadCommand{ID: current.ID, ExpectedVersion: current.Version, Selected: true}); err != nil {
				t.Fatal(err)
			}
			file, _, unwanted := f.page("text", "excluded original")
			other := f.save(unwanted[0].ID, "excluded translation")
			if _, err := f.editor.Proofread(ctx, f.actor, editing.ProofreadCommand{ID: other.ID, ExpectedVersion: other.Version, Selected: true}); err != nil {
				t.Fatal(err)
			}
			switch excluded {
			case "separator", "ignored":
				f.edit(unwanted[0], editing.SourcePatch{Requirement: new(excluded)})
			case "archived source":
				f.edit(unwanted[0], editing.SourcePatch{Archived: new(true)})
			case "historical version":
				if _, err := f.documents.NewVersion(ctx, f.actor, editing.VersionDraft{FileID: file.ID, ExpectedVersion: file.Version}); err != nil {
					t.Fatal(err)
				}
			case "archived file":
				f.exec(`UPDATE files SET archived=true WHERE id=$1`, file.ID)
			}
			model := &extractionProbe{t: t, pool: pool, result: []automation.ProposedTerm{{Source: "東京", Target: "东京"}}}
			result, err := f.extractionService(model).ExtractTerms(ctx, f.actor, f.project, automation.ExtractTermsArguments{TargetID: f.target})
			if err != nil || result.Added.Count != 0 || len(result.Proposals) != 1 || model.calls != 1 {
				t.Fatal("ineligible source was mined", result, model.calls, err)
			}
		})
	}
	for _, scenario := range []string{"original without translation", "unproofread translation", "blank translation", "stale translation"} {
		t.Run(scenario+" with an empty term bank", func(t *testing.T) {
			f := newAutomationFixture(t, ctx, pool, actor, team)
			_, _, sources := f.page("text", "東京から来た")
			target := ""
			switch scenario {
			case "unproofread translation":
				f.save(sources[0].ID, "来自东京")
				target = "来自东京"
			case "blank translation":
				f.save(sources[0].ID, "\t\n　")
			case "stale translation":
				f.save(sources[0].ID, "来自东京")
				f.exec(`UPDATE sources SET text_version=text_version+1,version=version+1 WHERE id=$1`, sources[0].ID)
			}
			before := f.source(sources[0].ID)
			model := &extractionProbe{t: t, pool: pool, result: []automation.ProposedTerm{{Source: "東京"}}, checkInput: func(input automation.TermExtractionInput) {
				if len(input.Pairs) != 1 || input.Pairs[0].SourceID != before.ID || input.Pairs[0].Source != before.Content || input.Pairs[0].SourceTextVersion != before.TextVersion || input.Pairs[0].Target != target || input.Existing.BaseID != f.base || len(input.Existing.Terms) != 0 {
					t.Fatal("saved original or optional context missing", input)
				}
				if target == "" && input.Pairs[0].TranslationVersion != 0 {
					t.Fatal("unusable translation entered the extraction snapshot", input.Pairs)
				}
			}}
			service := f.extractionService(model)
			result, err := service.ExtractTerms(ctx, f.actor, f.project, automation.ExtractTermsArguments{TargetID: f.target})
			if err != nil || result.Added.Count != 0 || len(result.Proposals) != 1 || model.calls != 1 {
				t.Fatal("saved original failed its first extraction", result, err)
			}
			var formal int
			if err := pool.QueryRow(ctx, `SELECT count(*) FROM terms WHERE term_base_id=$1`, f.base).Scan(&formal); err != nil || formal != 0 {
				t.Fatal("model computation wrote formal terminology", formal, err)
			}
			saved, err := service.ApplyTerms(ctx, f.actor, f.project, result.BaseID, result.Proposals)
			if err != nil || saved.Added.Count != 1 {
				t.Fatal("reviewed terms failed explicit save", saved, err)
			}
			var storedTarget string
			if err := pool.QueryRow(ctx, `SELECT target FROM terms WHERE term_base_id=$1 AND source='東京'`, f.base).Scan(&storedTarget); err != nil || storedTarget != "" {
				t.Fatal("initial extraction could not retain an untranslated term", storedTarget, err)
			}
			if after := f.source(before.ID); after.Version != before.Version || after.Content != before.Content {
				t.Fatal("term extraction changed the saved original", after)
			}
		})
	}
}

func verifyAutomationResponseRetry(t *testing.T, ctx context.Context, pool *pgxpool.Pool, actor, team int64) {
	for _, kind := range []string{"prefill", "analysis"} {
		t.Run(kind+" invalid stored answer is cleared only by explicit retry", func(t *testing.T) {
			f := newAutomationFixture(t, ctx, pool, actor, team)
			file, version, _ := f.page("image", "original text")
			calls := 0
			respond := func(sources []automation.ProviderSource) (automation.ModelResult, automation.ModelMetadata, error) {
				calls++
				result := boundaryResult(sources)
				if calls == 1 {
					result.Items[0].SourceID = new(fixtureID())
				}
				return result, automation.ModelMetadata{Model: "synthetic", RequestID: "invalid-then-valid"}, nil
			}
			generator := translationBoundaryFunc(func(_ context.Context, in automation.TranslationInput) (automation.ModelResult, automation.ModelMetadata, error) {
				return respond(in.Sources)
			})
			analyzer := analysisBoundaryFunc(func(_ context.Context, in automation.PageAnalysisInput) (automation.ModelResult, automation.ModelMetadata, error) {
				return respond(in.Sources)
			})
			service := f.service(analyzer, generator)
			if kind == "prefill" {
				id := f.start(service, file.ID)
				requireAutomationCode(t, runPrefillAndApply(ctx, service, id), biz.CodeInvalid)
				failed, err := f.repo.Task(ctx, id)
				if err != nil || failed.Status != "failed" || failed.Result == nil || failed.Metadata == nil || failed.Error == nil || *failed.Error != "invalid_model_output" {
					t.Fatal("unusable prefill response classification", failed, err)
				}
				retry, err := service.Retry(ctx, f.actor, id)
				if err != nil || retry.Result != nil || retry.Metadata != nil || retry.Status != "queued" {
					t.Fatal("retry kept invalid prefill response", retry, err)
				}
				if err := runPrefillAndApply(ctx, service, id); err != nil || calls != 2 {
					t.Fatal("retry did not replace invalid answer", calls, err)
				}
				task, err := f.repo.Task(ctx, id)
				if err != nil || task.Status != "succeeded" || task.FilledCount != 1 || task.Attempt != 2 {
					t.Fatal("valid second answer not applied", task, err)
				}
			} else {
				id := f.analyze(service, file, version, "markers", false)
				requireAutomationCode(t, runAnalysisAndApply(ctx, service, id), biz.CodeInvalid)
				failed, err := f.repo.Analysis(ctx, id)
				if err != nil || failed.Status != "failed" || failed.Result == nil || failed.Metadata == nil || failed.Error == nil || *failed.Error != "invalid_model_output" {
					t.Fatal("unusable analysis response classification", failed, err)
				}
				retry, err := service.ChangeAnalysis(ctx, f.actor, id, true)
				if err != nil || retry.Result != nil || retry.Metadata != nil || retry.Status != "queued" {
					t.Fatal("retry kept invalid analysis response", retry, err)
				}
				if err := runAnalysisAndApply(ctx, service, id); err != nil || calls != 2 {
					t.Fatal("analysis retry did not replace invalid answer", calls, err)
				}
				task, err := f.repo.Analysis(ctx, id)
				if err != nil || task.Status != "succeeded" || task.FilledCount != 1 {
					t.Fatal("valid second analysis not applied", task, err)
				}
			}
		})
	}
	t.Run("analysis commit failure retains answer for offline retry", func(t *testing.T) {
		f := newAutomationFixture(t, ctx, pool, actor, team)
		file, version, sources := f.page("image", "original text")
		model := &pageAnalysisProbe{inferenceProbe: &inferenceProbe{t: t, pool: pool}, x: 0.7}
		service := f.service(model, nil)
		id := f.analyze(service, file, version, "markers", false)
		model.beforeReturn = func() {
			f.exec(`CREATE FUNCTION app.reject_analysis_notice() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'synthetic analysis rollback'; END $$; CREATE TRIGGER reject_analysis_notice BEFORE INSERT ON outbox FOR EACH ROW EXECUTE FUNCTION app.reject_analysis_notice()`)
		}
		err := runAnalysisAndApply(ctx, service, id)
		f.exec(`DROP TRIGGER reject_analysis_notice ON outbox; DROP FUNCTION app.reject_analysis_notice()`)
		var failure *pgconn.PgError
		if !errors.As(err, &failure) || failure.Code != "P0001" || failure.Message != "synthetic analysis rollback" {
			t.Fatal("final failure not propagated", err)
		}
		failed, err := f.repo.Analysis(ctx, id)
		if err != nil || failed.Status != "failed" || failed.Result == nil || model.calls != 1 || f.source(sources[0].ID).X != nil {
			t.Fatal("analysis rollback lost paid answer or wrote markers", failed, err)
		}
		if _, err := service.ChangeAnalysis(ctx, f.actor, id, true); err != nil {
			t.Fatal(err)
		}
		offline, err := automation.NewService(f.repo, nil, nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		if err := runAnalysisAndApply(ctx, offline, id); err != nil || model.calls != 1 {
			t.Fatal("analysis retry required a second paid call/image", model.calls, err)
		}
		live := f.source(sources[0].ID)
		if live.Content != "original text" || live.X == nil || *live.X != 0.7 {
			t.Fatal("retained analysis was not submitted", live)
		}
	})
}

func verifyConcurrentAutomationAdmission(t *testing.T, ctx context.Context, cfg *pgxpool.Config, actor, team int64) {
	cfg = cfg.Copy()
	cfg.MaxConns = 3
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	f := newAutomationFixture(t, ctx, pool, actor, team)
	file, _, _ := f.page("text", "original text")
	service := f.service(nil, &inferenceProbe{t: t, pool: pool})
	type result struct {
		ids []int64
		err error
	}
	results := make(chan result, 3)
	for range 3 {
		go func() {
			ids, err := service.Start(ctx, automation.Admission{Actor: f.actor, CanEditTranslation: true}, f.project, "concurrent-receipt", automation.StartInput{TargetID: f.target, ScopeFileID: &file.ID})
			results <- result{ids, err}
		}()
	}
	var taskID int64
	for range 3 {
		select {
		case result := <-results:
			if result.err != nil || len(result.ids) != 1 {
				t.Fatal("concurrent identical admission failed", result.ids, result.err)
			}
			if taskID == 0 {
				taskID = result.ids[0]
			} else if result.ids[0] != taskID {
				t.Fatal("identical concurrent requests created separate tasks", taskID, result.ids)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("identical admissions deadlocked")
		}
	}
	var receipts, tasks, jobs int
	if err := pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM operation_requests WHERE project_id=$1),(SELECT count(*) FROM prefill_tasks WHERE project_id=$1),(SELECT count(*) FROM river_job WHERE (args->>'task_id')::bigint=$2)`, f.project, taskID).Scan(&receipts, &tasks, &jobs); err != nil || receipts != 1 || tasks != 1 || jobs != 1 {
		t.Fatal("concurrent replay left duplicate queue work", receipts, tasks, jobs, err)
	}
}

type cachePauseRepository struct {
	*AutomationRepository
	reached chan struct{}
	release chan struct{}
}

func (r *cachePauseRepository) WithinExtraction(ctx context.Context, actor int64, fn func(automation.ExtractionWriter) error) error {
	return r.AutomationRepository.WithinExtraction(ctx, actor, func(w automation.ExtractionWriter) error {
		return fn(&cachePauseWriter{ExtractionWriter: w, reached: r.reached, release: r.release})
	})
}

type cachePauseWriter struct {
	automation.ExtractionWriter
	reached chan struct{}
	release chan struct{}
}

func (w *cachePauseWriter) CacheExtraction(ctx context.Context, project int64, token, hash string, result automation.TermExtractionResult) error {
	close(w.reached)
	select {
	case <-w.release:
	case <-ctx.Done():
		return ctx.Err()
	}
	return w.ExtractionWriter.CacheExtraction(ctx, project, token, hash, result)
}

func verifyExtractionAdmissionLockOrder(t *testing.T, parent context.Context, cfg *pgxpool.Config, actor, team int64) {
	cfg = cfg.Copy()
	cfg.MaxConns = 3
	cfg.ConnConfig.RuntimeParams["application_name"] = "poncis-extraction-boundary"
	pool, err := pgxpool.NewWithConfig(parent, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	ctx, cancel := context.WithTimeout(parent, 6*time.Second)
	defer cancel()
	f := newAutomationFixture(t, ctx, pool, actor, team)
	_, _, selected := f.page("text", "東京から来た")
	current := f.save(selected[0].ID, "来自东京")
	if _, err := f.editor.Proofread(ctx, f.actor, editing.ProofreadCommand{ID: current.ID, ExpectedVersion: current.Version, Selected: true}); err != nil {
		t.Fatal(err)
	}
	emptyFile, _, _ := f.page("text", "untranslated original")
	reached, release := make(chan struct{}), make(chan struct{})
	defer func() {
		select {
		case <-release:
		default:
			close(release)
		}
	}()
	repo := &cachePauseRepository{AutomationRepository: f.repo, reached: reached, release: release}
	model := &extractionProbe{t: t, pool: pool, expectedPairs: 2, result: []automation.ProposedTerm{{Source: "東京", Target: "东京"}}}
	extract, err := automation.NewTermExtractionService(repo, model)
	if err != nil {
		t.Fatal(err)
	}
	finished := make(chan error, 1)
	go func() {
		_, err := extract.ExtractTerms(ctx, f.actor, f.project, automation.ExtractTermsArguments{TargetID: f.target})
		finished <- err
	}()
	select {
	case <-reached:
	case <-ctx.Done():
		t.Fatal("term submission did not reach its cache write", ctx.Err())
	}
	prefill := f.service(nil, &inferenceProbe{t: t, pool: pool})
	admitted := make(chan error, 1)
	go func() {
		_, err := prefill.Start(ctx, automation.Admission{Actor: f.actor, CanEditTranslation: true}, f.project, "during-extraction", automation.StartInput{TargetID: f.target, ScopeFileID: &emptyFile.ID})
		admitted <- err
	}()
	// Observe a real blocked PostgreSQL statement before releasing the term write. The
	// admission must wait at the chapter, rather than lock that chapter and wait for its file.
	for {
		var blocked bool
		if err := pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM pg_stat_activity WHERE datname=current_database() AND application_name='poncis-extraction-boundary' AND wait_event_type='Lock')`).Scan(&blocked); err != nil {
			t.Fatal(err)
		}
		if blocked {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal("concurrent admission was not observed", ctx.Err())
		case <-time.After(10 * time.Millisecond):
		}
	}
	close(release)
	select {
	case err := <-finished:
		if err != nil {
			t.Fatal("term submission deadlocked with page admission", err)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	select {
	case err := <-admitted:
		if err != nil {
			var failure *pgconn.PgError
			if errors.As(err, &failure) {
				t.Fatalf("page admission failed during term submission: PostgreSQL %s", failure.Code)
			}
			t.Fatal("page admission failed during term submission", err)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	var terms, tasks int
	if err := pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM terms WHERE term_base_id=$1),(SELECT count(*) FROM prefill_tasks WHERE project_id=$2)`, f.base, f.project).Scan(&terms, &tasks); err != nil || terms != 0 || tasks != 1 {
		t.Fatal("concurrent operations lost their writes", terms, tasks, err)
	}
}

type translationBoundaryFunc func(context.Context, automation.TranslationInput) (automation.ModelResult, automation.ModelMetadata, error)

func (f translationBoundaryFunc) GenerateTranslations(ctx context.Context, in automation.TranslationInput) (automation.ModelResult, automation.ModelMetadata, error) {
	return f(ctx, in)
}

type analysisBoundaryFunc func(context.Context, automation.PageAnalysisInput) (automation.ModelResult, automation.ModelMetadata, error)

func (f analysisBoundaryFunc) AnalyzePage(ctx context.Context, in automation.PageAnalysisInput) (automation.ModelResult, automation.ModelMetadata, error) {
	return f(ctx, in)
}

func boundaryResult(sources []automation.ProviderSource) automation.ModelResult {
	items := make([]automation.Item, len(sources))
	for i, source := range sources {
		items[i] = automation.Item{ItemKey: strconv.FormatInt(source.ID, 10), SourceID: new(source.ID), Content: new("recognized text"), Translation: "model text", X: new(0.4), Y: new(0.5), PositionType: new("inside")}
	}
	return automation.ModelResult{Items: items}
}

func verifyAutomationTaskLifecycle(t *testing.T, ctx context.Context, pool *pgxpool.Pool, actor, team int64) {
	for _, kind := range []string{"prefill", "analysis"} {
		t.Run(kind+" explicit retry while old failure returns", func(t *testing.T) {
			f := newAutomationFixture(t, ctx, pool, actor, team)
			file, version, _ := f.page("image", "original text")
			failed, release := make(chan struct{}), make(chan struct{})
			defer func() {
				select {
				case <-release:
				default:
					close(release)
				}
			}()
			repo := &failureWindowRepository{AutomationRepository: f.repo, failed: failed, release: release}
			var calls atomic.Int32
			modelFailure := errors.New("synthetic first model failure")
			respond := func(sources []automation.ProviderSource) (automation.ModelResult, automation.ModelMetadata, error) {
				if calls.Add(1) == 1 {
					return automation.ModelResult{}, automation.ModelMetadata{}, modelFailure
				}
				return boundaryResult(sources), automation.ModelMetadata{Model: "synthetic"}, nil
			}
			generator := translationBoundaryFunc(func(_ context.Context, in automation.TranslationInput) (automation.ModelResult, automation.ModelMetadata, error) {
				return respond(in.Sources)
			})
			analyzer := analysisBoundaryFunc(func(_ context.Context, in automation.PageAnalysisInput) (automation.ModelResult, automation.ModelMetadata, error) {
				return respond(in.Sources)
			})
			service, err := automation.NewService(repo, f.store, analyzer, generator)
			if err != nil {
				t.Fatal(err)
			}
			var id int64
			var run func(context.Context, int64) error
			if kind == "prefill" {
				id, run = f.start(service, file.ID), func(ctx context.Context, id int64) error { return runPrefillAndApply(ctx, service, id) }
			} else {
				id, run = f.analyze(service, file, version, "markers", false), func(ctx context.Context, id int64) error { return runAnalysisAndApply(ctx, service, id) }
			}
			first := make(chan error, 1)
			go func() { first <- run(ctx, id) }()
			select {
			case <-failed:
			case <-time.After(3 * time.Second):
				t.Fatal("first failure was not persisted")
			}
			if kind == "prefill" {
				if _, err := service.Retry(ctx, f.actor, id); err != nil {
					t.Fatal(err)
				}
			} else {
				if _, err := service.ChangeAnalysis(ctx, f.actor, id, true); err != nil {
					t.Fatal(err)
				}
			}
			second := make(chan error, 1)
			go func() { second <- run(ctx, id) }()
			// The old call is deliberately held after its durable failure. A new retry is now
			// queued and already invoking Run, rather than a duplicate of its original attempt.
			select {
			case err := <-second:
				t.Fatal("retry unexpectedly returned before old attempt finished", err)
			case <-time.After(50 * time.Millisecond):
			}
			close(release)
			select {
			case err := <-first:
				if err != nil && !errors.Is(err, modelFailure) {
					t.Fatal("original attempt lost its error", err)
				}
			case <-time.After(3 * time.Second):
				t.Fatal("first attempt did not return")
			}
			select {
			case err := <-second:
				if err != nil {
					t.Fatal("new retry inherited old attempt's failure", err)
				}
			case <-time.After(3 * time.Second):
				t.Fatal("new retry did not finish")
			}
			if calls.Load() != 2 {
				t.Fatal("retry never made its own model call", calls.Load())
			}
			if kind == "prefill" {
				task, err := f.repo.Task(ctx, id)
				if err != nil || task.Status != "succeeded" || task.Attempt != 2 {
					t.Fatal("retry state inconsistent", task, err)
				}
			} else {
				task, err := f.repo.Analysis(ctx, id)
				if err != nil || task.Status != "succeeded" {
					t.Fatal("analysis retry remained queued", task, err)
				}
			}
		})
		t.Run(kind+" simultaneous run and cancelled follower", func(t *testing.T) {
			f := newAutomationFixture(t, ctx, pool, actor, team)
			file, version, _ := f.page("image", "original text")
			started, release := make(chan struct{}), make(chan struct{})
			defer func() {
				select {
				case <-release:
				default:
					close(release)
				}
			}()
			var calls atomic.Int32
			wait := func(ctx context.Context, sources []automation.ProviderSource) (automation.ModelResult, automation.ModelMetadata, error) {
				if calls.Add(1) == 1 {
					close(started)
				}
				select {
				case <-release:
				case <-ctx.Done():
					return automation.ModelResult{}, automation.ModelMetadata{}, ctx.Err()
				}
				return boundaryResult(sources), automation.ModelMetadata{Model: "synthetic"}, nil
			}
			generator := translationBoundaryFunc(func(ctx context.Context, in automation.TranslationInput) (automation.ModelResult, automation.ModelMetadata, error) {
				return wait(ctx, in.Sources)
			})
			analyzer := analysisBoundaryFunc(func(ctx context.Context, in automation.PageAnalysisInput) (automation.ModelResult, automation.ModelMetadata, error) {
				return wait(ctx, in.Sources)
			})
			service := f.service(analyzer, generator)
			var id int64
			var run func(context.Context, int64) error
			if kind == "prefill" {
				id, run = f.start(service, file.ID), func(ctx context.Context, id int64) error { return runPrefillAndApply(ctx, service, id) }
			} else {
				id, run = f.analyze(service, file, version, "markers", false), func(ctx context.Context, id int64) error { return runAnalysisAndApply(ctx, service, id) }
			}
			first := make(chan error, 1)
			go func() { first <- run(ctx, id) }()
			select {
			case <-started:
			case <-time.After(3 * time.Second):
				t.Fatal("model did not start")
			}
			followerCtx, cancel := context.WithTimeout(ctx, 80*time.Millisecond)
			err := run(followerCtx, id)
			cancel()
			if !errors.Is(err, context.DeadlineExceeded) || calls.Load() != 1 {
				t.Fatal("same-process task paid twice or follower cannot cancel", calls.Load(), err)
			}
			close(release)
			select {
			case err := <-first:
				if err != nil {
					t.Fatal(err)
				}
			case <-time.After(3 * time.Second):
				t.Fatal("original invocation did not finish")
			}
			if err := run(ctx, id); err != nil || calls.Load() != 1 {
				t.Fatal("terminal task reran the model", calls.Load(), err)
			}
			if kind == "prefill" {
				task, err := f.repo.Task(ctx, id)
				if err != nil || task.Status != "succeeded" || task.Attempt != 1 || task.FilledCount != 1 || task.SkippedCount != 0 || len(task.Applied) != 1 {
					t.Fatal("duplicate run changed completed receipt", task, err)
				}
			} else {
				task, err := f.repo.Analysis(ctx, id)
				if err != nil || task.Status != "succeeded" || task.FilledCount != 1 || task.SkippedCount != 0 {
					t.Fatal("duplicate analysis changed completed receipt", task, err)
				}
			}
		})
		t.Run(kind+" recovers running task after process loss", func(t *testing.T) {
			f := newAutomationFixture(t, ctx, pool, actor, team)
			file, version, _ := f.page("image", "original text")
			generator := &inferenceProbe{t: t, pool: pool}
			analyzer := &pageAnalysisProbe{inferenceProbe: &inferenceProbe{t: t, pool: pool}, x: 0.6}
			service := f.service(analyzer, generator)
			if kind == "prefill" {
				id := f.start(service, file.ID)
				if _, ok, err := f.repo.ClaimTask(ctx, id); err != nil || !ok {
					t.Fatal(ok, err)
				}
				if err := runPrefillAndApply(ctx, service, id); err != nil {
					t.Fatal("running prefill cannot recover", err)
				}
				task, err := f.repo.Task(ctx, id)
				if err != nil || task.Status != "succeeded" || task.Attempt != 2 || generator.calls != 1 {
					t.Fatal("recovery state inconsistent", task, generator.calls, err)
				}
			} else {
				id := f.analyze(service, file, version, "markers", false)
				if _, ok, err := f.repo.ClaimAnalysis(ctx, id); err != nil || !ok {
					t.Fatal(ok, err)
				}
				if err := runAnalysisAndApply(ctx, service, id); err != nil {
					t.Fatal("running analysis cannot recover", err)
				}
				task, err := f.repo.Analysis(ctx, id)
				if err != nil || task.Status != "succeeded" || analyzer.calls != 1 {
					t.Fatal("analysis recovery inconsistent", task, analyzer.calls, err)
				}
			}
		})
	}
	t.Run("request receipt rejects another input and isolates operation kinds", func(t *testing.T) {
		f := newAutomationFixture(t, ctx, pool, actor, team)
		file, version, _ := f.page("image", "original text")
		generator := &inferenceProbe{t: t, pool: pool}
		analyzer := &pageAnalysisProbe{inferenceProbe: &inferenceProbe{t: t, pool: pool}, x: 0.6}
		service := f.service(analyzer, generator)
		admission := automation.Admission{Actor: f.actor, CanEditSource: true, CanEditTranslation: true}
		input := automation.StartInput{TargetID: f.target, ScopeFileID: &file.ID}
		ids, err := service.Start(ctx, admission, f.project, "same-key", input)
		if err != nil || len(ids) != 1 {
			t.Fatal(ids, err)
		}
		input.ScopeFileID = nil
		_, err = service.Start(ctx, admission, f.project, "same-key", input)
		requireAutomationCode(t, err, biz.CodeConflict)
		analysis, err := service.Analyze(ctx, admission, file.ID, "same-key", automation.AnalyzeArguments{FileVersionID: version.ID, SourceSetVersion: version.SourceSetVersion, Mode: "markers"})
		if err != nil || analysis.ID == ids[0] {
			t.Fatal("operation kind collision", analysis, err)
		}
		var receipts, jobs int
		if err := pool.QueryRow(ctx, `SELECT count(*),(SELECT count(*) FROM river_job WHERE (args->>'task_id')::bigint=ANY($2::bigint[])) FROM operation_requests WHERE project_id=$1`, f.project, []int64{ids[0], analysis.ID}).Scan(&receipts, &jobs); err != nil || receipts != 2 || jobs != 2 {
			t.Fatal("idempotency conflict created partial work", receipts, jobs, err)
		}
	})
}

// The SQL write can finish before its caller is scheduled to return. This wrapper opens that
// real scheduling window without keeping a transaction/connection or modifying business rows.
type failureWindowRepository struct {
	*AutomationRepository
	failed    chan struct{}
	release   chan struct{}
	failCalls atomic.Int32
}

func (r *failureWindowRepository) wait(ctx context.Context, err error) error {
	if err != nil {
		return err
	}
	if r.failCalls.Add(1) == 1 {
		close(r.failed)
		select {
		case <-r.release:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return nil
}

func (r *failureWindowRepository) FailTask(ctx context.Context, id int64, code string) error {
	return r.wait(ctx, r.AutomationRepository.FailTask(ctx, id, code))
}

func (r *failureWindowRepository) FailAnalysis(ctx context.Context, id int64, code string) error {
	return r.wait(ctx, r.AutomationRepository.FailAnalysis(ctx, id, code))
}

type checkBoundaryFunc func(context.Context, automation.TextCheckInput) ([]automation.TextCheckFinding, automation.ModelMetadata, error)

func (f checkBoundaryFunc) CheckText(ctx context.Context, in automation.TextCheckInput) ([]automation.TextCheckFinding, automation.ModelMetadata, error) {
	return f(ctx, in)
}

func verifyAutomationCheckSnapshot(t *testing.T, ctx context.Context, pool *pgxpool.Pool, actor, team int64) {
	t.Run("saved required text and shared glossary form a read-only snapshot", func(t *testing.T) {
		f := newAutomationFixture(t, ctx, pool, actor, team)
		file, version, sources := f.page("text", "東京", "missing", "blank", "stale original", "ignored", "archived")
		f.save(sources[0].ID, "东京错字")
		f.save(sources[2].ID, "")
		f.save(sources[3].ID, "old translation")
		f.edit(sources[3], editing.SourcePatch{Content: new("new original")})
		f.save(sources[4].ID, "ignored translation")
		f.edit(sources[4], editing.SourcePatch{Requirement: new("ignored")})
		f.save(sources[5].ID, "archived translation")
		f.edit(sources[5], editing.SourcePatch{Archived: new(true)})
		if _, err := f.documents.AddSource(ctx, f.actor, editing.SourceDraft{VersionID: version.ID, Source: editing.Source{Content: ""}}); err != nil {
			t.Fatal(err)
		}
		for _, term := range []terminology.Draft{{Source: "東京", Target: "东京"}, {Source: "無関係", Target: "无关"}} {
			if _, err := f.terms.Add(ctx, f.actor, terminology.AddCommand{BaseID: f.base, Draft: term}); err != nil {
				t.Fatal(err)
			}
		}
		repo, err := NewCheckRepository(pool)
		if err != nil {
			t.Fatal(err)
		}
		input := automation.CheckRequest{FileID: file.ID, FileVersionID: version.ID, TargetID: f.target}
		snapshot, err := repo.CheckSnapshot(ctx, input)
		if err != nil || len(snapshot.Lines) != 4 || snapshot.TermBaseID != f.base || len(snapshot.Terms) != 2 || snapshot.LanguagePair.Source != "ja" || snapshot.LanguagePair.Target != "zh-CN" {
			t.Fatal("check captured other scope or filtered absence", snapshot, err)
		}
		var baseVersion int64
		if err := pool.QueryRow(ctx, `SELECT version FROM term_bases WHERE id=$1`, f.base).Scan(&baseVersion); err != nil || snapshot.TermBaseVersion != baseVersion {
			t.Fatal("bank version and terms disagree", baseVersion, err)
		}
		bodySnapshot := func() string {
			var value string
			if err := pool.QueryRow(ctx, `SELECT json_build_array((SELECT json_agg(s ORDER BY id) FROM sources s WHERE project_id=$1),(SELECT json_agg(t ORDER BY id) FROM translations t WHERE project_id=$1),(SELECT json_agg(o ORDER BY id) FROM outbox o WHERE project_id=$1),(SELECT json_agg(e ORDER BY user_id) FROM project_user_edits e WHERE project_id=$1))::text`, f.project).Scan(&value); err != nil {
				t.Fatal(err)
			}
			return value
		}
		before := bodySnapshot()
		calls := 0
		checker := checkBoundaryFunc(func(ctx context.Context, in automation.TextCheckInput) ([]automation.TextCheckFinding, automation.ModelMetadata, error) {
			calls++
			bounded, cancel := context.WithTimeout(ctx, 300*time.Millisecond)
			defer cancel()
			connection, err := pool.Acquire(bounded)
			if err != nil {
				return nil, automation.ModelMetadata{}, fmt.Errorf("text check retained database connection: %w", err)
			}
			connection.Release()
			if len(in.Lines) != 1 || in.Lines[0].SourceID != sources[0].ID || len(in.Terms) != 1 || in.Terms[0].Source != "東京" {
				return nil, automation.ModelMetadata{}, errors.New("check sent ignored, stale, blank, or unrelated reference")
			}
			return []automation.TextCheckFinding{{SourceID: sources[0].ID, Kind: "typo", Before: "错字", After: "译文", Reason: "synthetic suggestion"}}, automation.ModelMetadata{Model: "synthetic"}, nil
		})
		service, err := automation.NewCheckService(repo, checker)
		if err != nil {
			t.Fatal(err)
		}
		report, err := service.Check(ctx, input)
		if err != nil || calls != 1 || report.Skipped != (automation.CheckSkipped{Missing: 1, Blank: 1, Stale: 1}) || len(report.Findings) != 1 || report.Findings[0].Replacement != "东京译文" || len(report.Lines) != 1 || report.TermBaseVersion != baseVersion {
			t.Fatal("check did not report saved evidence and skipped states", report, calls, err)
		}
		if after := bodySnapshot(); after != before {
			t.Fatal("read-only check wrote business data or recent activity")
		}
		other := newAutomationFixture(t, ctx, pool, actor, team)
		_, err = repo.CheckSnapshot(ctx, automation.CheckRequest{FileID: file.ID, FileVersionID: version.ID, TargetID: other.target})
		requireAutomationCode(t, err, biz.CodeNotFound)
	})
	for _, state := range []string{"historical version", "archived file", "archived chapter", "no text"} {
		t.Run(state+" is rejected before check inference", func(t *testing.T) {
			f := newAutomationFixture(t, ctx, pool, actor, team)
			file, version, _ := f.page("image")
			switch state {
			case "historical version":
				if _, err := f.documents.NewVersion(ctx, f.actor, editing.VersionDraft{FileID: file.ID, AssetID: &f.asset, ExpectedVersion: file.Version}); err != nil {
					t.Fatal(err)
				}
			case "archived file":
				f.exec(`UPDATE files SET archived=true WHERE id=$1`, file.ID)
			case "archived chapter":
				f.exec(`UPDATE projects SET status='archived' WHERE id=$1`, f.project)
			case "no text":
				if _, err := f.documents.SetNoText(ctx, f.actor, editing.NoTextCommand{VersionID: version.ID, ExpectedVersion: version.SourceSetVersion, NoText: true}); err != nil {
					t.Fatal(err)
				}
			}
			repo, err := NewCheckRepository(pool)
			if err != nil {
				t.Fatal(err)
			}
			service, err := automation.NewCheckService(repo, nil)
			if err != nil {
				t.Fatal(err)
			}
			_, err = service.Check(ctx, automation.CheckRequest{FileID: file.ID, FileVersionID: version.ID, TargetID: f.target})
			requireAutomationCode(t, err, biz.CodeConflict)
		})
	}
}

type automationFixture struct {
	t               *testing.T
	ctx             context.Context
	pool            *pgxpool.Pool
	actor           biz.Actor
	project, target int64
	base, asset     int64
	repo            *AutomationRepository
	documents       *editing.DocumentService
	editor          *editing.Service
	terms           *terminology.Service
	store           delivery.ObjectStore
}

func newAutomationFixture(t *testing.T, ctx context.Context, pool *pgxpool.Pool, actorID, teamID int64) *automationFixture {
	t.Helper()
	f := &automationFixture{t: t, ctx: ctx, pool: pool, actor: biz.Actor{ID: actorID, Name: "automation editor"}, project: fixtureID()}
	work := fixtureID()
	f.exec(`INSERT INTO project_sets(id,team_id,name,source_language,target_language) VALUES($1,$2,'isolated automation work','ja','zh-CN')`, work, teamID)
	f.exec(`INSERT INTO projects(id,project_set_id,name) VALUES($1,$2,'isolated automation chapter')`, f.project, work)
	if err := pool.QueryRow(ctx, `SELECT id FROM targets WHERE project_id=$1`, f.project).Scan(&f.target); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `SELECT id FROM term_bases WHERE project_set_id=$1`, work).Scan(&f.base); err != nil {
		t.Fatal(err)
	}
	workers := river.NewWorkers()
	river.AddWorker(workers, &PrefillWorker{})
	river.AddWorker(workers, &AnalysisWorker{})
	river.AddWorker(workers, &AnalysisBatchWorker{})
	river.AddWorker(workers, &PrefillBatchWorker{})
	queue, err := river.NewClient(riverpgxv5.New(pool), &river.Config{Schema: "app", Workers: workers})
	if err != nil {
		t.Fatal(err)
	}
	f.repo, err = NewAutomationRepository(pool, queue)
	if err != nil {
		t.Fatal(err)
	}
	edits, err := NewEditingRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	f.documents, err = editing.NewDocumentService(edits)
	if err != nil {
		t.Fatal(err)
	}
	f.editor, err = editing.NewService(edits)
	if err != nil {
		t.Fatal(err)
	}
	termRepo, err := NewTermRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	f.terms, err = terminology.NewService(termRepo)
	if err != nil {
		t.Fatal(err)
	}
	f.store, err = storage.NewStorage(storage.Config{StorageProvider: "local", LocalStorageDir: t.TempDir(), PublicURL: "http://example.test", SessionSecret: strings.Repeat("s", 32)}, false)
	if err != nil {
		t.Fatal(err)
	}
	f.asset = fixtureID()
	ref := delivery.ObjectRef{Region: "local", Bucket: "local", Key: "files/" + strconv.FormatInt(f.asset, 10)}
	raw := []byte("synthetic page only; never sent to a real provider")
	if _, err := f.store.Put(ctx, ref, bytes.NewReader(raw), delivery.PutMetadata{Size: int64(len(raw)), Checksum: fmt.Sprintf("%x", sha256.Sum256(raw)), ContentType: "image/png"}); err != nil {
		t.Fatal(err)
	}
	f.exec(`INSERT INTO assets(id,project_id,purpose,name,display_name,oss_region,oss_bucket,oss_key,size_bytes,content_type,status) VALUES($1,$2,'source_image','synthetic.png','synthetic','local','local',$3,$4,'image/png','ready')`, f.asset, f.project, ref.Key, len(raw))
	return f
}

func (f *automationFixture) exec(query string, args ...any) {
	f.t.Helper()
	pageDeleteExec(f.t, f.ctx, f.pool, query, args...)
}

func (f *automationFixture) page(kind string, originals ...string) (editing.File, editing.FileVersion, []editing.Source) {
	f.t.Helper()
	file, err := f.documents.CreateFile(f.ctx, f.actor, editing.FileDraft{ProjectID: f.project, Name: fmt.Sprintf("page-%d.%s", fixtureID(), kind), Kind: kind})
	if err != nil {
		f.t.Fatal(err)
	}
	input := editing.VersionDraft{FileID: file.ID, ExpectedVersion: file.Version}
	if kind == "image" {
		input.AssetID = &f.asset
	}
	version, err := f.documents.NewVersion(f.ctx, f.actor, input)
	if err != nil {
		f.t.Fatal(err)
	}
	sources := []editing.Source{}
	for _, text := range originals {
		source, err := f.documents.AddSource(f.ctx, f.actor, editing.SourceDraft{VersionID: version.ID, Source: editing.Source{Content: text}})
		if err != nil {
			f.t.Fatal(err)
		}
		sources = append(sources, source)
	}
	details, err := f.documents.VersionDetails(f.ctx, version.ID)
	if err != nil {
		f.t.Fatal(err)
	}
	version = details.Version
	file, err = f.documents.File(f.ctx, file.ID)
	if err != nil {
		f.t.Fatal(err)
	}
	return file, version, sources
}

func (f *automationFixture) service(analyzer automation.PageAnalyzer, generator automation.TranslationGenerator) *automation.Service {
	f.t.Helper()
	service, err := automation.NewService(f.repo, f.store, analyzer, generator)
	if err != nil {
		f.t.Fatal(err)
	}
	return service
}

func (f *automationFixture) extractionService(extractor automation.TermExtractor) *automation.TermExtractionService {
	f.t.Helper()
	service, err := automation.NewTermExtractionService(f.repo, extractor)
	if err != nil {
		f.t.Fatal(err)
	}
	return service
}

func (f *automationFixture) start(service *automation.Service, file int64, replacements ...automation.Replacement) int64 {
	f.t.Helper()
	ids, err := service.Start(f.ctx, automation.Admission{Actor: f.actor, CanEditSource: true, CanEditTranslation: true}, f.project, "prefill-"+strconv.FormatInt(fixtureID(), 10), automation.StartInput{TargetID: f.target, ScopeFileID: &file, Replace: replacements})
	if err != nil || len(ids) != 1 {
		f.t.Fatal("prefill not admitted", ids, err)
	}
	return ids[0]
}

func (f *automationFixture) analyze(service *automation.Service, file editing.File, version editing.FileVersion, mode string, overwrite bool) int64 {
	f.t.Helper()
	task, err := service.Analyze(f.ctx, automation.Admission{Actor: f.actor, CanEditSource: true}, file.ID, "analysis-"+strconv.FormatInt(fixtureID(), 10), automation.AnalyzeArguments{FileVersionID: version.ID, SourceSetVersion: version.SourceSetVersion, Mode: mode, Overwrite: overwrite})
	if err != nil {
		f.t.Fatal(err)
	}
	return task.ID
}

func (f *automationFixture) save(source int64, content string) editing.Translation {
	f.t.Helper()
	value, err := f.editor.SaveTranslation(f.ctx, f.actor, editing.SaveTranslationCommand{SourceID: source, TargetID: f.target, Content: content})
	if err != nil {
		f.t.Fatal(err)
	}
	return value
}

func (f *automationFixture) source(id int64) editing.Source {
	f.t.Helper()
	value, err := f.editor.Source(f.ctx, id)
	if err != nil {
		f.t.Fatal(err)
	}
	return value
}

func (f *automationFixture) edit(source editing.Source, patch editing.SourcePatch) {
	f.t.Helper()
	patch.ExpectedVersion = source.Version
	if _, err := f.editor.EditSource(f.ctx, f.actor, editing.EditSourceCommand{ID: source.ID, Patch: patch}); err != nil {
		f.t.Fatal(err)
	}
}

func requireAutomationCode(t *testing.T, err error, code biz.Code) {
	t.Helper()
	var failure *biz.Error
	if !errors.As(err, &failure) || failure.Code != code {
		t.Fatalf("expected %s, got %v", code, err)
	}
}

func verifyAutomationDraftSaving(t *testing.T, ctx context.Context, pool *pgxpool.Pool, actor, team int64) {
	t.Run("initial image candidates remain drafts until reviewed save", func(t *testing.T) {
		f := newAutomationFixture(t, ctx, pool, actor, team)
		file, version, _ := f.page("image")
		original := "東京"
		model := &inferenceProbe{t: t, pool: pool, result: &automation.ModelResult{Items: []automation.Item{{ItemKey: "bubble", Content: &original, Translation: "东京", X: new(0.1), Y: new(0.2), PositionType: new("inside")}}}}
		service := f.service(nil, model)
		id := f.start(service, file.ID)
		if err := service.Run(ctx, id); err != nil {
			t.Fatal(err)
		}
		task, err := f.repo.Task(ctx, id)
		if err != nil || task.Status != "awaiting_save" || task.Result == nil || len(task.Applied) != 0 || task.FilledCount != 0 {
			t.Fatal("computation did not stage a reusable draft", task, err)
		}
		var formal int
		if err := pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM sources WHERE file_version_id=$1)+(SELECT count(*) FROM translations WHERE project_id=$2)`, version.ID, f.project).Scan(&formal); err != nil || formal != 0 {
			t.Fatal("model completion wrote formal page data", formal, err)
		}
		if _, claimed, err := f.repo.ClaimTask(ctx, id); err != nil || claimed {
			t.Fatal("an awaiting-save draft was claimed for another paid run", claimed, err)
		}
		if err := f.repo.FailTask(ctx, id, "late_worker_failure"); err != nil {
			t.Fatal(err)
		}
		if pending, err := f.repo.Task(ctx, id); err != nil || pending.Status != "awaiting_save" || pending.Error != nil {
			t.Fatal("late worker cleanup overwrote a ready draft", pending, err)
		}
		if err := service.Run(ctx, id); err != nil || model.calls != 1 {
			t.Fatal("draft replay made another model call", model.calls, err)
		}
		reviewed := *task.Result
		reviewed.Items = append([]automation.Item(nil), reviewed.Items...)
		reviewed.Items[0].Content = new("東京から来た")
		reviewed.Items[0].Translation = "用户确认的译文"
		saver := biz.Actor{ID: fixtureID()}
		f.exec(`INSERT INTO users(id,name,email,password_hash) VALUES($1,'draft reviewer',$2,'synthetic')`, saver.ID, "reviewer-"+strconv.FormatInt(saver.ID, 10)+"@example.invalid")
		saved, err := service.Apply(ctx, saver, id, reviewed)
		if err != nil || saved.Status != "succeeded" || saved.FilledCount != 1 || saved.Result.Items[0].Translation != reviewed.Items[0].Translation || saved.Applied["bubble"] == 0 {
			t.Fatal("reviewed result did not become the persisted receipt", saved, err)
		}
		var sourceText, translated string
		var contributor int64
		if err := pool.QueryRow(ctx, `SELECT s.content,t.content,t.contributor_id FROM sources s JOIN translations t ON t.source_id=s.id AND t.target_id=$2 WHERE s.id=$1`, saved.Applied["bubble"], f.target).Scan(&sourceText, &translated, &contributor); err != nil || sourceText != *reviewed.Items[0].Content || translated != reviewed.Items[0].Translation || contributor != saver.ID {
			t.Fatal("accepted edits or saving actor were lost", sourceText, translated, contributor, err)
		}
		replay, err := service.Apply(ctx, saver, id, reviewed)
		if err != nil || replay.Applied["bubble"] != saved.Applied["bubble"] {
			t.Fatal("save replay changed accepted identities", replay, err)
		}
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM sources WHERE file_version_id=$1`, version.ID).Scan(&formal); err != nil || formal != 1 {
			t.Fatal("save replay duplicated the discovered original", formal, err)
		}
	})
	t.Run("translation draft can be discarded without saving", func(t *testing.T) {
		f := newAutomationFixture(t, ctx, pool, actor, team)
		file, _, originals := f.page("text", "saved original")
		service := f.service(nil, &inferenceProbe{t: t, pool: pool})
		id := f.start(service, file.ID)
		if err := service.Run(ctx, id); err != nil {
			t.Fatal(err)
		}
		pending, err := f.repo.Task(ctx, id)
		if err != nil || pending.Status != "awaiting_save" {
			t.Fatal("translation draft was not ready", pending, err)
		}
		if _, err := service.Cancel(ctx, f.actor, id); err != nil {
			t.Fatal(err)
		}
		_, err = service.Apply(ctx, f.actor, id, *pending.Result)
		requireAutomationCode(t, err, biz.CodeConflict)
		var count int
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM translations WHERE source_id=$1`, originals[0].ID).Scan(&count); err != nil || count != 0 {
			t.Fatal("discarded draft wrote a translation", count, err)
		}
	})
	for _, cancelDraft := range []bool{false, true} {
		t.Run(fmt.Sprintf("analysis edited draft cancellation=%v", cancelDraft), func(t *testing.T) {
			f := newAutomationFixture(t, ctx, pool, actor, team)
			file, version, originals := f.page("image", "saved original")
			before := originals[0]
			model := &pageAnalysisProbe{inferenceProbe: &inferenceProbe{t: t, pool: pool}, x: 0.3}
			service := f.service(model, nil)
			id := f.analyze(service, file, version, "markers", false)
			if err := service.RunAnalysis(ctx, id); err != nil {
				t.Fatal(err)
			}
			task, err := f.repo.Analysis(ctx, id)
			if err != nil || task.Status != "awaiting_save" || task.Result == nil || len(task.Applied) != 0 || f.source(before.ID).Version != before.Version || f.source(before.ID).X != nil {
				t.Fatal("analysis completion changed the formal original", task, err)
			}
			if _, claimed, err := f.repo.ClaimAnalysis(ctx, id); err != nil || claimed {
				t.Fatal("analysis draft repeated computation", claimed, err)
			}
			if err := f.repo.FailAnalysis(ctx, id, "late_worker_failure"); err != nil {
				t.Fatal(err)
			}
			if pending, err := f.repo.Analysis(ctx, id); err != nil || pending.Status != "awaiting_save" || pending.Error != nil {
				t.Fatal("late analysis cleanup overwrote a ready draft", pending, err)
			}
			if cancelDraft {
				if _, err := service.ChangeAnalysis(ctx, f.actor, id, false); err != nil {
					t.Fatal(err)
				}
				_, err := service.ApplyAnalysis(ctx, f.actor, id, *task.Result)
				requireAutomationCode(t, err, biz.CodeConflict)
				if f.source(before.ID).X != nil {
					t.Fatal("cancelled draft changed its original")
				}
				return
			}
			reviewed := *task.Result
			reviewed.Items = append([]automation.Item(nil), reviewed.Items...)
			reviewed.Items[0].X = new(0.8)
			saved, err := service.ApplyAnalysis(ctx, f.actor, id, reviewed)
			if err != nil || saved.Status != "succeeded" || len(saved.Applied) != 1 || saved.Applied[reviewed.Items[0].ItemKey] != before.ID || saved.Result.Items[0].X == nil || *saved.Result.Items[0].X != 0.8 {
				t.Fatal("analysis receipt lost accepted edits or source identity", saved, err)
			}
			if live := f.source(before.ID); live.X == nil || *live.X != 0.8 || live.Content != before.Content {
				t.Fatal("explicit analysis save wrote a different result", live)
			}
		})
	}
}

func verifyPrefillInterleavings(t *testing.T, ctx context.Context, pool *pgxpool.Pool, actor, team int64) {
	for _, scenario := range []string{"original changed", "marker changed", "translation changed", "proofreading changed", "new page version", "source added", "cancel during inference"} {
		t.Run(scenario, func(t *testing.T) {
			f := newAutomationFixture(t, ctx, pool, actor, team)
			file, _, sources := f.page("text", "original text")
			source := sources[0]
			model := &inferenceProbe{t: t, pool: pool}
			service := f.service(nil, model)
			replacements := []automation.Replacement{}
			var current editing.Translation
			if scenario == "translation changed" || scenario == "proofreading changed" {
				current = f.save(source.ID, "captured manual")
				replacements = append(replacements, automation.Replacement{TranslationID: current.ID, ExpectedVersion: current.Version})
			}
			id := f.start(service, file.ID, replacements...)
			model.beforeReturn = func() {
				switch scenario {
				case "original changed":
					f.edit(source, editing.SourcePatch{Content: new("human original")})
				case "marker changed":
					f.edit(source, editing.SourcePatch{X: new(0.2), Y: new(0.3), PositionType: new("outside")})
				case "translation changed":
					f.save(source.ID, "new manual text")
				case "proofreading changed":
					if _, err := f.editor.Proofread(ctx, f.actor, editing.ProofreadCommand{ID: current.ID, ExpectedVersion: current.Version, Selected: true}); err != nil {
						t.Fatal(err)
					}
				case "new page version":
					if _, err := f.documents.NewVersion(ctx, f.actor, editing.VersionDraft{FileID: file.ID, ExpectedVersion: file.Version}); err != nil {
						t.Fatal(err)
					}
				case "source added":
					if _, err := f.documents.AddSource(ctx, f.actor, editing.SourceDraft{VersionID: source.FileVersionID, Source: editing.Source{Content: "human addition"}}); err != nil {
						t.Fatal(err)
					}
				case "cancel during inference":
					if _, err := service.Cancel(ctx, f.actor, id); err != nil {
						t.Fatal(err)
					}
				}
			}
			err := runPrefillAndApply(ctx, service, id)
			if scenario == "new page version" || scenario == "source added" {
				requireAutomationCode(t, err, biz.CodeConflict)
			} else if err != nil {
				t.Fatal(err)
			}
			task, err := f.repo.Task(ctx, id)
			if err != nil || model.calls != 1 || task.Result == nil {
				t.Fatal("paid answer not retained", task, model.calls, err)
			}
			var translations int
			if err := pool.QueryRow(ctx, `SELECT count(*) FROM translations WHERE source_id=$1`, source.ID).Scan(&translations); err != nil {
				t.Fatal(err)
			}
			switch scenario {
			case "marker changed":
				live := f.source(source.ID)
				if task.Status != "succeeded" || task.FilledCount != 1 || translations != 1 || live.X == nil || *live.X != 0.2 || live.Content != source.Content {
					t.Fatal("marker-only human edit blocked or was overwritten", task, live)
				}
			case "translation changed", "proofreading changed":
				var content string
				var selected bool
				if err := pool.QueryRow(ctx, `SELECT content,selected FROM translations WHERE id=$1`, current.ID).Scan(&content, &selected); err != nil {
					t.Fatal(err)
				}
				want := "new manual text"
				if scenario == "proofreading changed" {
					want = "captured manual"
				}
				if task.Status != "succeeded" || task.FilledCount != 0 || task.SkippedCount != 1 || content != want || selected != (scenario == "proofreading changed") {
					t.Fatal("human current or proofreading overwritten", task, content, selected)
				}
			case "new page version", "source added":
				if task.Status != "failed" || translations != 0 {
					t.Fatal("stale page accepted", task, translations)
				}
			case "cancel during inference":
				if task.Status != "cancelled" || translations != 0 {
					t.Fatal("cancelled task wrote text", task, translations)
				}
			case "original changed":
				if task.Status != "succeeded" || task.SkippedCount != 1 || translations != 0 || f.source(source.ID).Content != "human original" {
					t.Fatal("human source overwritten", task, translations)
				}
			}
		})
	}
}

func verifyAnalysisInterleavings(t *testing.T, ctx context.Context, pool *pgxpool.Pool, actor, team int64) {
	for _, scenario := range []string{"text preserves marker", "markers preserve text", "manual marker protects line", "overwrite text", "cancel during inference", "new page version"} {
		t.Run(scenario, func(t *testing.T) {
			f := newAutomationFixture(t, ctx, pool, actor, team)
			file, version, sources := f.page("image", "original text")
			source := sources[0]
			mode, overwrite := "markers", false
			if scenario == "text preserves marker" || scenario == "overwrite text" {
				mode, overwrite = "text", true
			}
			if scenario == "text preserves marker" {
				f.edit(source, editing.SourcePatch{X: new(0.2), Y: new(0.3), PositionType: new("outside")})
				source = f.source(source.ID)
			}
			model := &pageAnalysisProbe{inferenceProbe: &inferenceProbe{t: t, pool: pool}, x: 0.6}
			service := f.service(model, nil)
			id := f.analyze(service, file, version, mode, overwrite)
			model.beforeReturn = func() {
				switch scenario {
				case "manual marker protects line":
					f.edit(source, editing.SourcePatch{X: new(0.9), Y: new(0.8), PositionType: new("outside")})
				case "cancel during inference":
					if _, err := service.ChangeAnalysis(ctx, f.actor, id, false); err != nil {
						t.Fatal(err)
					}
				case "new page version":
					if _, err := f.documents.NewVersion(ctx, f.actor, editing.VersionDraft{FileID: file.ID, AssetID: &f.asset, ExpectedVersion: file.Version}); err != nil {
						t.Fatal(err)
					}
				}
			}
			err := runAnalysisAndApply(ctx, service, id)
			if scenario == "new page version" {
				requireAutomationCode(t, err, biz.CodeConflict)
			} else if err != nil {
				t.Fatal(err)
			}
			task, err := f.repo.Analysis(ctx, id)
			if err != nil || model.calls != 1 || task.Result == nil {
				t.Fatal("analysis answer lost", task, model.calls, err)
			}
			live := f.source(source.ID)
			switch scenario {
			case "text preserves marker":
				if task.FilledCount != 1 || live.Content != "recognized text" || live.X == nil || *live.X != 0.2 || *live.PositionType != "outside" {
					t.Fatal("text extraction changed marker", task, live)
				}
			case "markers preserve text":
				if task.FilledCount != 1 || live.Content != "original text" || live.X == nil || *live.X != 0.6 {
					t.Fatal("marker relocation changed text", task, live)
				}
			case "overwrite text":
				if task.FilledCount != 1 || live.Content != "recognized text" || live.X != nil {
					t.Fatal("overwrite text did not respect mode", task, live)
				}
			case "manual marker protects line":
				if task.FilledCount != 0 || task.SkippedCount != 1 || live.X == nil || *live.X != 0.9 {
					t.Fatal("manual marker overwritten", task, live)
				}
			case "cancel during inference":
				if task.Status != "cancelled" || live.Content != "original text" || live.X != nil {
					t.Fatal("cancelled analysis wrote originals", task, live)
				}
			case "new page version":
				if task.Status != "failed" || live.Content != "original text" || live.X != nil {
					t.Fatal("analysis wrote historical originals", task, live)
				}
			}
		})
	}
}

type extractionProbe struct {
	t             *testing.T
	pool          *pgxpool.Pool
	calls         int
	beforeReturn  func()
	result        []automation.ProposedTerm
	err           error
	expectedPairs int
	checkInput    func(automation.TermExtractionInput)
}

func (m *extractionProbe) ExtractTerms(ctx context.Context, in automation.TermExtractionInput) ([]automation.ProposedTerm, automation.ModelMetadata, error) {
	m.t.Helper()
	bounded, cancel := context.WithTimeout(ctx, 300*time.Millisecond)
	defer cancel()
	connection, err := m.pool.Acquire(bounded)
	if err != nil {
		m.t.Fatal("term inference holds the only DB connection", err)
	}
	connection.Release()
	m.calls++
	if m.checkInput != nil {
		m.checkInput(in)
	} else {
		expected := m.expectedPairs
		if expected == 0 {
			expected = 1
		}
		if len(in.Pairs) != expected || in.Pairs[0].Source != "東京から来た" || in.Pairs[0].Target != "来自东京" {
			m.t.Fatal("term input lost eligible saved originals", in.Pairs)
		}
	}
	if m.beforeReturn != nil {
		m.beforeReturn()
	}
	return m.result, automation.ModelMetadata{Model: "synthetic"}, m.err
}

func verifyExtractionInterleavings(t *testing.T, ctx context.Context, pool *pgxpool.Pool, actor, team int64) {
	for _, scenario := range []string{"cache and force", "manual original changed", "proofreading withdrawn", "manual term changed", "live claim", "superseded claim", "model failed", "invalid output", "merge rollback"} {
		t.Run(scenario, func(t *testing.T) {
			f := newAutomationFixture(t, ctx, pool, actor, team)
			_, _, sources := f.page("text", "東京から来た", "unchecked original")
			current := f.save(sources[0].ID, "来自东京")
			if _, err := f.editor.Proofread(ctx, f.actor, editing.ProofreadCommand{ID: current.ID, ExpectedVersion: current.Version, Selected: true}); err != nil {
				t.Fatal(err)
			}
			f.save(sources[1].ID, "unconfirmed translation")
			model := &extractionProbe{t: t, pool: pool, expectedPairs: 2, result: []automation.ProposedTerm{{Source: "東京", Target: "东京", Tip: "place"}, {Source: "unseen", Target: "不存在"}}}
			service := f.extractionService(model)
			args := automation.ExtractTermsArguments{TargetID: f.target}
			model.beforeReturn = func() {
				switch scenario {
				case "manual original changed":
					f.edit(sources[0], editing.SourcePatch{Content: new("human changed original")})
				case "proofreading withdrawn":
					var version int64
					if err := pool.QueryRow(ctx, `SELECT version FROM translations WHERE id=$1`, current.ID).Scan(&version); err != nil {
						t.Fatal(err)
					}
					if _, err := f.editor.Proofread(ctx, f.actor, editing.ProofreadCommand{ID: current.ID, ExpectedVersion: version, Selected: false}); err != nil {
						t.Fatal(err)
					}
				case "manual term changed":
					if _, err := f.terms.Add(ctx, f.actor, terminology.AddCommand{BaseID: f.base, Draft: terminology.Draft{Source: "人", Target: "人类"}}); err != nil {
						t.Fatal(err)
					}
				case "live claim":
					_, err := service.ExtractTerms(ctx, f.actor, f.project, args)
					requireAutomationCode(t, err, biz.CodeConflict)
				case "superseded claim":
					f.exec(`UPDATE projects SET term_extract_token='synthetic replacement',term_extract_started_at=now() WHERE id=$1`, f.project)
				case "merge rollback":
					f.exec(`CREATE FUNCTION app.reject_extraction_notice() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'synthetic merge rollback'; END $$; CREATE TRIGGER reject_extraction_notice BEFORE INSERT ON outbox FOR EACH ROW EXECUTE FUNCTION app.reject_extraction_notice()`)
				}
			}
			if scenario == "model failed" {
				model.err = errors.New("synthetic unavailable")
			}
			if scenario == "invalid output" {
				model.result = []automation.ProposedTerm{{Source: "", Target: "invalid"}}
			}
			result, err := service.ExtractTerms(ctx, f.actor, f.project, args)
			if scenario == "merge rollback" {
				if err != nil || len(result.Proposals) != 1 {
					t.Fatal("draft extraction depended on a formal write", result, err)
				}
				_, err = service.ApplyTerms(ctx, f.actor, f.project, result.BaseID, result.Proposals)
				f.exec(`DROP TRIGGER reject_extraction_notice ON outbox; DROP FUNCTION app.reject_extraction_notice()`)
			}
			switch scenario {
			case "manual original changed", "proofreading withdrawn", "manual term changed", "superseded claim":
				requireAutomationCode(t, err, biz.CodeConflict)
			case "model failed", "invalid output":
				requireAutomationCode(t, err, biz.CodeUnavailable)
			case "merge rollback":
				if err == nil {
					t.Fatal("merge failure swallowed")
				}
			default:
				if err != nil || result.Added.Count != 0 || len(result.Proposals) != 1 || result.Filtered != 1 || model.calls != 1 {
					t.Fatal("valid evidence draft failed", result, model.calls, err)
				}
			}
			var added, histories int
			var token *string
			if err := pool.QueryRow(ctx, `SELECT count(*),(SELECT count(*) FROM term_history h JOIN terms t ON t.id=h.term_id WHERE t.term_base_id=$1) FROM terms WHERE term_base_id=$1 AND source='東京'`, f.base).Scan(&added, &histories); err != nil {
				t.Fatal(err)
			}
			if err := pool.QueryRow(ctx, `SELECT term_extract_token FROM projects WHERE id=$1`, f.project).Scan(&token); err != nil {
				t.Fatal(err)
			}
			if added != 0 {
				t.Fatal("draft extraction wrote a formal term", added)
			}
			if scenario == "superseded claim" {
				if token == nil || *token != "synthetic replacement" {
					t.Fatal("cleanup released another caller's claim", token)
				}
			} else if token != nil {
				t.Fatal("failed extraction leaked claim", token)
			}
			if scenario == "cache and force" {
				model.beforeReturn = nil
				offline := f.extractionService(nil)
				cached, err := offline.ExtractTerms(ctx, f.actor, f.project, args)
				if err != nil || !cached.Cached || cached.Added.Count != 0 || len(cached.Proposals) != 1 || model.calls != 1 {
					t.Fatal("cache paid again or requires provider", cached, model.calls, err)
				}
				forced, err := service.ExtractTerms(ctx, f.actor, f.project, automation.ExtractTermsArguments{TargetID: f.target, Force: true})
				if err != nil || forced.Cached || forced.Added.Count != 0 || len(forced.Proposals) != 1 || forced.Existed != 0 || model.calls != 2 {
					t.Fatal("explicit force did not rerun safely", forced, model.calls, err)
				}
			}
			if scenario == "cache and force" || scenario == "live claim" {
				saved, err := service.ApplyTerms(ctx, f.actor, f.project, result.BaseID, result.Proposals)
				if err != nil || saved.Added.Count != 1 {
					t.Fatal("explicit term save failed", saved, err)
				}
			}
		})
	}
}
