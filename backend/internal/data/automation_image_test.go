package data

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"

	"poncis/backend/internal/biz"
	"poncis/backend/internal/biz/automation"
	"poncis/backend/internal/biz/delivery"
	"poncis/backend/internal/biz/editing"
	"poncis/backend/internal/data/storage"
)

type pageAnalysisProbe struct {
	*inferenceProbe
	x float64
}

func (model *pageAnalysisProbe) AnalyzePage(ctx context.Context, input automation.PageAnalysisInput) (automation.ModelResult, automation.ModelMetadata, error) {
	model.t.Helper()
	if len(input.Image) == 0 || input.SourceLanguage != "ja" {
		model.t.Fatal("recognition lost original bytes or source language")
	}
	bounded, cancel := context.WithTimeout(ctx, 300*time.Millisecond)
	defer cancel()
	connection, err := model.pool.Acquire(bounded)
	if err != nil {
		model.t.Fatal("page inference holds the only DB connection", err)
	}
	connection.Release()
	model.calls++
	items := []automation.Item{}
	for _, source := range input.Sources {
		id, body, x, y, position := source.ID, "recognized text", model.x, 0.4, "inside"
		items = append(items, automation.Item{ItemKey: strconv.FormatInt(id, 10), SourceID: &id, Content: &body, X: &x, Y: &y, PositionType: &position})
	}
	if model.beforeReturn != nil {
		model.beforeReturn()
	}
	return automation.ModelResult{Items: items}, automation.ModelMetadata{Model: "synthetic"}, nil
}

func verifyAutomationImageWorkflow(t *testing.T, ctx context.Context, pool *pgxpool.Pool, actorID int64, workID int64) {
	t.Helper()
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, query, args...); err != nil {
			t.Fatal(err)
		}
	}
	projectID := fixtureID()
	exec(`INSERT INTO projects(id,project_set_id,name) VALUES($1,$2,'image automation')`, projectID, workID)
	var targetID int64
	if err := pool.QueryRow(ctx, `SELECT id FROM targets WHERE project_id=$1`, projectID).Scan(&targetID); err != nil {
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
	repo, err := NewAutomationRepository(pool, queue)
	if err != nil {
		t.Fatal(err)
	}
	store, err := storage.NewStorage(storage.Config{StorageProvider: "local", LocalStorageDir: t.TempDir(), PublicURL: "http://example.test", SessionSecret: strings.Repeat("s", 32)}, false)
	if err != nil {
		t.Fatal(err)
	}
	imageAsset := fixtureID()
	imageRef := delivery.ObjectRef{Region: "local", Bucket: "local", Key: "files/" + strconv.FormatInt(imageAsset, 10)}
	imageBytes := []byte("synthetic image bytes")
	checksum := fmt.Sprintf("%x", sha256.Sum256(imageBytes))
	if _, err = store.Put(ctx, imageRef, bytes.NewReader(imageBytes), delivery.PutMetadata{Size: int64(len(imageBytes)), Checksum: checksum, ContentType: "image/png"}); err != nil {
		t.Fatal(err)
	}
	exec(`INSERT INTO assets(id,project_id,purpose,name,display_name,oss_region,oss_bucket,oss_key,size_bytes,content_type,status) VALUES($1,$2,'source_image','page.png','page','local','local',$3,$4,'image/png','ready')`, imageAsset, projectID, imageRef.Key, len(imageBytes))
	editingRepo, err := NewEditingRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	documents, err := editing.NewDocumentService(editingRepo)
	if err != nil {
		t.Fatal(err)
	}
	editor, err := editing.NewService(editingRepo)
	if err != nil {
		t.Fatal(err)
	}
	actor := biz.Actor{ID: actorID}
	makePage := func(name string) (editing.File, editing.FileVersion) {
		t.Helper()
		file, err := documents.CreateFile(ctx, actor, editing.FileDraft{ProjectID: projectID, Name: name, Kind: "image"})
		if err != nil {
			t.Fatal(err)
		}
		version, err := documents.NewVersion(ctx, actor, editing.VersionDraft{FileID: file.ID, AssetID: &imageAsset, ExpectedVersion: file.Version})
		if err != nil {
			t.Fatal(err)
		}
		return file, version
	}
	blank, blankVersion := makePage("blank.png")
	content, x, y, position := "東京", 0.3, 0.4, "inside"
	generator := &inferenceProbe{t: t, pool: pool, result: &automation.ModelResult{Items: []automation.Item{{ItemKey: "discovered", Content: &content, Translation: "东京", X: &x, Y: &y, PositionType: &position}}}}
	analyzer := &pageAnalysisProbe{inferenceProbe: &inferenceProbe{t: t, pool: pool}, x: 0.3}
	service, err := automation.NewService(repo, store, analyzer, generator)
	if err != nil {
		t.Fatal(err)
	}
	full := automation.Admission{Actor: actor, CanEditSource: true, CanEditTranslation: true}
	ids, err := service.Start(ctx, full, projectID, "initial-image", automation.StartInput{TargetID: targetID, ScopeFileID: &blank.ID})
	if err != nil || len(ids) != 1 {
		t.Fatal("blank image not admitted", ids, err)
	}
	if err = runPrefillAndApply(ctx, service, ids[0]); err != nil {
		t.Fatal("initial-page discovery failed", err)
	}
	var originals, current int
	if err = pool.QueryRow(ctx, `SELECT count(*),(SELECT count(*) FROM translations WHERE project_id=$2) FROM sources WHERE file_version_id=$1 AND content='東京'`, blankVersion.ID, projectID).Scan(&originals, &current); err != nil || originals != 1 || current != 1 || generator.calls != 1 {
		t.Fatal("initial image silently skipped or duplicated", originals, current, generator.calls, err)
	}
	noWork, err := service.Start(ctx, full, projectID, "already-filled", automation.StartInput{TargetID: targetID, ScopeFileID: &blank.ID})
	if err != nil || len(noWork) != 0 {
		t.Fatal("filled image mistaken for an empty original", noWork, err)
	}
	file, version := makePage("marked.png")
	first, err := documents.AddSource(ctx, actor, editing.SourceDraft{VersionID: version.ID, Source: editing.Source{Content: "first original"}})
	if err != nil {
		t.Fatal(err)
	}
	second, err := documents.AddSource(ctx, actor, editing.SourceDraft{VersionID: version.ID, Source: editing.Source{Content: "second original"}})
	if err != nil {
		t.Fatal(err)
	}
	var sourceSet int64
	if err = pool.QueryRow(ctx, `SELECT source_set_version FROM file_versions WHERE id=$1`, version.ID).Scan(&sourceSet); err != nil {
		t.Fatal(err)
	}
	input := automation.AnalyzeArguments{FileVersionID: version.ID, SourceSetVersion: sourceSet, Mode: "both"}
	sourceOnly := automation.Admission{Actor: actor, CanEditSource: true}
	call, err := service.Analyze(ctx, sourceOnly, file.ID, "image-analysis", input)
	if err != nil {
		t.Fatal("source-only analysis or single-connection admission failed", err)
	}
	analyzer.beforeReturn = func() {
		body := "manual original"
		if _, err := editor.EditSource(ctx, actor, editing.EditSourceCommand{ID: first.ID, Patch: editing.SourcePatch{ExpectedVersion: first.Version, Content: &body}}); err != nil {
			t.Fatal(err)
		}
	}
	if err = runAnalysisAndApply(ctx, service, call.ID); err != nil {
		t.Fatal(err)
	}
	analyzer.beforeReturn = nil
	stored, err := repo.Analysis(ctx, call.ID)
	if err != nil || stored.FilledCount != 1 || stored.SkippedCount != 1 {
		t.Fatal("manual original prevented unrelated marker work", stored, err)
	}
	liveFirst, err := editor.Source(ctx, first.ID)
	if err != nil || liveFirst.Content != "manual original" || liveFirst.X != nil {
		t.Fatal("manual original overwritten", liveFirst, err)
	}
	liveSecond, err := editor.Source(ctx, second.ID)
	if err != nil || liveSecond.Content != "second original" || liveSecond.X == nil || *liveSecond.X != 0.3 {
		t.Fatal("both did not fill marker while preserving original", liveSecond, err)
	}
	replay, err := service.Analyze(ctx, sourceOnly, file.ID, "image-analysis", input)
	if err != nil || replay.ID != call.ID {
		t.Fatal("analysis receipt changed after original edit", replay, err)
	}
	input.Mode = "markers"
	analyzer.x = 0.7
	moved, err := service.Analyze(ctx, sourceOnly, file.ID, "move-markers", input)
	if err != nil {
		t.Fatal(err)
	}
	if err = runAnalysisAndApply(ctx, service, moved.ID); err != nil {
		t.Fatal(err)
	}
	liveSecond, err = editor.Source(ctx, second.ID)
	if err != nil || liveSecond.X == nil || *liveSecond.X != 0.7 {
		t.Fatal("relocation refused an existing marker", liveSecond, err)
	}
	empty, emptyVersion := makePage("empty.png")
	noOp, err := service.Analyze(ctx, sourceOnly, empty.ID, "empty-markers", automation.AnalyzeArguments{FileVersionID: emptyVersion.ID, SourceSetVersion: emptyVersion.SourceSetVersion, Mode: "markers"})
	if err != nil || noOp.Status != "succeeded" {
		t.Fatal("empty marker analysis was queued", noOp, err)
	}
	var jobs int
	if err = pool.QueryRow(ctx, `SELECT count(*) FROM river_job WHERE (args->>'task_id')::bigint=$1`, noOp.ID).Scan(&jobs); err != nil || jobs != 0 {
		t.Fatal("empty marker analysis scheduled paid work", jobs, err)
	}
	// Cancellation and page edits stop paid work; receipts survive a later structure revision.
	cancelled, _ := makePage("cancelled.png")
	cancelIDs, err := service.Start(ctx, full, projectID, "cancel-before-model", automation.StartInput{TargetID: targetID, ScopeFileID: &cancelled.ID})
	if err != nil || len(cancelIDs) != 1 {
		t.Fatal(cancelIDs, err)
	}
	if _, err = service.Cancel(ctx, actor, cancelIDs[0]); err != nil {
		t.Fatal(err)
	}
	paid := generator.calls
	if err = runPrefillAndApply(ctx, service, cancelIDs[0]); err != nil || generator.calls != paid {
		t.Fatal("cancelled prefill made a paid call", err)
	}
	noTextFile, noTextVersion := makePage("no-text.png")
	noTextIDs, err := service.Start(ctx, full, projectID, "no-text-before-model", automation.StartInput{TargetID: targetID, ScopeFileID: &noTextFile.ID})
	if err != nil || len(noTextIDs) != 1 {
		t.Fatal(noTextIDs, err)
	}
	if _, err = documents.SetNoText(ctx, actor, editing.NoTextCommand{VersionID: noTextVersion.ID, ExpectedVersion: noTextVersion.SourceSetVersion, NoText: true}); err != nil {
		t.Fatal(err)
	}
	if err = runPrefillAndApply(ctx, service, noTextIDs[0]); err == nil || generator.calls != paid {
		t.Fatal("no-text page was inferred", generator.calls, paid, err)
	}
	structureFile, structureVersion := makePage("structure.png")
	structureArgs := automation.AnalyzeArguments{FileVersionID: structureVersion.ID, SourceSetVersion: structureVersion.SourceSetVersion, Mode: "both"}
	structureCall, err := service.Analyze(ctx, sourceOnly, structureFile.ID, "receipt-before-change", structureArgs)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = documents.AddSource(ctx, actor, editing.SourceDraft{VersionID: structureVersion.ID, Source: editing.Source{Content: "manual addition"}}); err != nil {
		t.Fatal(err)
	}
	readBack, err := service.Analyze(ctx, sourceOnly, structureFile.ID, "receipt-before-change", structureArgs)
	if err != nil || readBack.ID != structureCall.ID {
		t.Fatal("receipt replay rejected later structure edit", readBack, err)
	}
	paid = analyzer.calls
	if err = runAnalysisAndApply(ctx, service, structureCall.ID); err == nil || analyzer.calls != paid {
		t.Fatal("changed structure was inferred", analyzer.calls, paid, err)
	}
	archivedFile, archivedVersion := makePage("archived-during-analysis.png")
	archivedSource, err := documents.AddSource(ctx, actor, editing.SourceDraft{VersionID: archivedVersion.ID, Source: editing.Source{Content: "preserved original"}})
	if err != nil {
		t.Fatal(err)
	}
	args := automation.AnalyzeArguments{FileVersionID: archivedVersion.ID, SourceSetVersion: archivedVersion.SourceSetVersion + 1, Mode: "both"}
	archivedCall, err := service.Analyze(ctx, sourceOnly, archivedFile.ID, "admitted-before-archive", args)
	if err != nil {
		t.Fatal(err)
	}
	exec(`UPDATE projects SET status='archived' WHERE id=$1`, projectID)
	if _, err = service.Analyze(ctx, sourceOnly, archivedFile.ID, "refused-after-archive", args); err == nil {
		t.Fatal("archived project admitted image analysis")
	}
	paid = analyzer.calls
	if err = runAnalysisAndApply(ctx, service, archivedCall.ID); err == nil || analyzer.calls != paid {
		t.Fatal("archived analysis made a new paid call", err, analyzer.calls, paid)
	}
	exec(`UPDATE projects SET status='active' WHERE id=$1`, projectID)
	if _, err = service.ChangeAnalysis(ctx, actor, archivedCall.ID, true); err != nil {
		t.Fatal(err)
	}
	analyzer.beforeReturn = func() { exec(`UPDATE projects SET status='archived' WHERE id=$1`, projectID) }
	err = runAnalysisAndApply(ctx, service, archivedCall.ID)
	analyzer.beforeReturn = nil
	if err == nil || analyzer.calls != paid+1 {
		t.Fatal("analysis wrote a project archived during inference", err)
	}
	stored, err = repo.Analysis(ctx, archivedCall.ID)
	if err != nil || stored.Status != "failed" || stored.Result == nil {
		t.Fatal("archive lost the complete paid analysis response", stored, err)
	}
	if _, err = service.ChangeAnalysis(ctx, actor, archivedCall.ID, true); err == nil {
		t.Fatal("archived project admitted a new analysis retry")
	}
	live, err := editor.Source(ctx, archivedSource.ID)
	if err != nil || live.Content != archivedSource.Content || live.X != nil || live.Version != archivedSource.Version {
		t.Fatal("archived original received a late recognition result", live, err)
	}
	exec(`UPDATE projects SET status='active' WHERE id=$1`, projectID)
	if _, err = service.ChangeAnalysis(ctx, actor, archivedCall.ID, true); err != nil {
		t.Fatal(err)
	}
	offline, err := automation.NewService(repo, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err = runAnalysisAndApply(ctx, offline, archivedCall.ID); err != nil || analyzer.calls != paid+1 {
		t.Fatal("restored project did not reuse its paid analysis response", err)
	}
}
