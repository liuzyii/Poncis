package data

import (
	"context"
	"reflect"
	"strconv"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"poncis/backend/internal/biz"
	"poncis/backend/internal/biz/automation"
	"poncis/backend/internal/biz/delivery"
	"poncis/backend/internal/biz/editing"
	"poncis/backend/internal/biz/terminology"
)

// Full stored rows expose accidental identity, history or proofreading changes during a page command.
type pageRecordSnapshot struct{ Sources, History, Related string }

func capturePageRecords(t *testing.T, ctx context.Context, pool *pgxpool.Pool, pages ...int64) pageRecordSnapshot {
	t.Helper()
	var value pageRecordSnapshot
	err := pool.QueryRow(ctx, `WITH originals AS (SELECT * FROM sources WHERE file_version_id=ANY($1::bigint[])),
		texts AS (SELECT * FROM translations WHERE source_id IN(SELECT id FROM originals))
		SELECT COALESCE((SELECT jsonb_agg(to_jsonb(s) ORDER BY id) FROM originals s),'[]')::text,
		COALESCE((SELECT jsonb_agg(to_jsonb(h) ORDER BY id) FROM source_history h WHERE source_id IN(SELECT id FROM originals)),'[]')::text,
		jsonb_build_object('translations',COALESCE((SELECT jsonb_agg(to_jsonb(t) ORDER BY id) FROM texts t),'[]'),
		'translation_history',COALESCE((SELECT jsonb_agg(to_jsonb(h) ORDER BY id) FROM translation_history h WHERE translation_id IN(SELECT id FROM texts)),'[]'),
		'comments',COALESCE((SELECT jsonb_agg(to_jsonb(c) ORDER BY id) FROM comments c WHERE source_id IN(SELECT id FROM originals)),'[]'))::text`, pages).
		Scan(&value.Sources, &value.History, &value.Related)
	if err != nil {
		t.Fatal(err)
	}
	return value
}

func insertReplacementAsset(f *automationFixture) int64 {
	f.t.Helper()
	id := fixtureID()
	f.exec(`INSERT INTO assets(id,project_id,purpose,name,display_name,oss_region,oss_bucket,oss_key,content_type,status)
		VALUES($1,$2,'source_image','replacement.webp','replacement','local','local',$3,'image/webp','ready')`, id, f.project, "synthetic/replacement/"+strconv.FormatInt(id, 10))
	return id
}

func capturedClear(t *testing.T, f *automationFixture, pageID int64) editing.ClearSourcesCommand {
	t.Helper()
	details, err := f.documents.VersionDetails(f.ctx, pageID)
	if err != nil {
		t.Fatal(err)
	}
	in := editing.ClearSourcesCommand{VersionID: pageID, ExpectedVersion: details.Version.SourceSetVersion}
	for _, source := range details.Sources {
		if !source.Archived {
			in.Sources = append(in.Sources, editing.SourceExpectation{ID: source.ID, ExpectedVersion: source.Version})
		}
	}
	return in
}

func verifyPageCommands(t *testing.T, ctx context.Context, pool *pgxpool.Pool, actor, team int64) {
	t.Run("replacement preserves identities history and selected translations", func(t *testing.T) {
		f := newAutomationFixture(t, ctx, pool, actor, team)
		file, historical, oldSources := f.page("image", "historical original")
		f.save(oldSources[0].ID, "historical translation")
		page, err := f.documents.NewVersion(ctx, f.actor, editing.VersionDraft{FileID: file.ID, AssetID: &f.asset, ExpectedVersion: file.Version})
		if err != nil {
			t.Fatal(err)
		}
		source, err := f.documents.AddSource(ctx, f.actor, editing.SourceDraft{VersionID: page.ID, Source: editing.Source{Content: "current original", X: new(0.2), Y: new(0.3), PositionType: new("inside")}})
		if err != nil {
			t.Fatal(err)
		}
		translation := f.save(source.ID, "selected translation")
		if _, err := f.editor.Proofread(ctx, f.actor, editing.ProofreadCommand{ID: translation.ID, Selected: true, ExpectedVersion: translation.Version}); err != nil {
			t.Fatal(err)
		}
		if _, err := f.documents.AddComment(ctx, f.actor, editing.CommentDraft{SourceID: source.ID, Content: "preserved note", TargetID: &f.target}); err != nil {
			t.Fatal(err)
		}
		if _, err := f.documents.AddSource(ctx, f.actor, editing.SourceDraft{VersionID: page.ID, Source: editing.Source{Content: "ignored prefix", Requirement: "ignored", OrderKey: 1}}); err != nil {
			t.Fatal(err)
		}
		_, other, otherSources := f.page("image", "another page")
		f.save(otherSources[0].ID, "another translation")
		file, err = f.documents.File(ctx, file.ID)
		if err != nil {
			t.Fatal(err)
		}
		title := "用户标题"
		file, err = f.documents.EditFile(ctx, f.actor, editing.FileEdit{ID: file.ID, DisplayName: &title, ExpectedVersion: file.Version})
		if err != nil {
			t.Fatal(err)
		}
		details, err := f.documents.VersionDetails(ctx, page.ID)
		if err != nil {
			t.Fatal(err)
		}
		page = details.Version
		replacement := insertReplacementAsset(f)
		before := capturePageRecords(t, ctx, pool, historical.ID, page.ID, other.ID)
		exports, err := NewDeliveryRepository(pool, f.repo.queue)
		if err != nil {
			t.Fatal(err)
		}
		frozen := delivery.Snapshot{}
		var exportID int64
		if err := exports.WithinExport(ctx, actor, func(w delivery.ExportWriter) error {
			var err error
			in := delivery.ExportInput{Format: "zip", Mode: "draft", ScopeFileID: &file.ID}
			frozen, err = w.Freeze(ctx, f.project, in)
			if err != nil {
				return err
			}
			task, err := w.CreateExport(ctx, f.project, actor, "before-image-replace", in, frozen)
			exportID = task.ID
			return err
		}); err != nil || len(frozen.Files) != 1 || frozen.Files[0].Path != file.Name || frozen.Files[0].DisplayName != title || frozen.Files[0].AssetID == nil || *frozen.Files[0].AssetID != f.asset || len(frozen.Files[0].Sources) != 1 || frozen.Files[0].Sources[0].DisplayOrder != 2 {
			t.Fatal("export did not distinguish display name from real filename", frozen, err)
		}
		var assetsBefore, assetsAfter string
		assetRows := `SELECT jsonb_agg(to_jsonb(a) ORDER BY id)::text FROM assets a WHERE project_id=$1`
		if err := pool.QueryRow(ctx, assetRows, f.project).Scan(&assetsBefore); err != nil {
			t.Fatal(err)
		}
		stored, err := f.documents.ReplaceImage(ctx, f.actor, editing.ImageReplacement{FileID: file.ID, AssetID: replacement, ExpectedVersion: file.Version})
		if err != nil {
			t.Fatal(err)
		}
		expected := page
		expected.AssetID, expected.SourceSetVersion = &replacement, page.SourceSetVersion+1
		if !reflect.DeepEqual(stored, expected) {
			t.Fatal("replacement altered page identity or history", stored, expected)
		}
		current, err := f.documents.File(ctx, file.ID)
		if err != nil || current.Version != file.Version+1 || current.Name != "replacement.webp" || current.DisplayName != title || current.ActiveVersionID == nil || *current.ActiveVersionID != page.ID {
			t.Fatal("replacement did not preserve title and active page", current, err)
		}
		if after := capturePageRecords(t, ctx, pool, historical.ID, page.ID, other.ID); after != before {
			t.Fatal("replacement changed original text, translations, comments or histories")
		}
		versions, err := f.documents.FileDetails(ctx, file.ID)
		if err != nil || len(versions.Versions) != 2 || !reflect.DeepEqual(versions.Versions[1], historical) {
			t.Fatal("replacement appended a version or changed the historical page", versions, err)
		}
		if err := pool.QueryRow(ctx, assetRows, f.project).Scan(&assetsAfter); err != nil || assetsAfter != assetsBefore {
			t.Fatal("replacement rewrote old or replacement assets", err)
		}
		receipt, err := exports.Export(ctx, exportID)
		if err != nil || len(receipt.Snapshot.Files) != 1 || !reflect.DeepEqual(receipt.Snapshot.Files[0], frozen.Files[0]) || receipt.Snapshot.Files[0].ObjectRef == nil || receipt.Snapshot.Files[0].ObjectRef.Key != "files/"+strconv.FormatInt(f.asset, 10) {
			t.Fatal("replacement changed the stored export's original image", receipt, err)
		}
		_, err = f.documents.ReplaceImage(ctx, f.actor, editing.ImageReplacement{FileID: file.ID, AssetID: f.asset, ExpectedVersion: file.Version})
		requireAutomationCode(t, err, biz.CodeConflict)
	})

	t.Run("replacement of empty pages retains no-text state", func(t *testing.T) {
		f := newAutomationFixture(t, ctx, pool, actor, team)
		for _, noText := range []bool{false, true} {
			file, page, _ := f.page("image")
			if noText {
				var err error
				page, err = f.documents.SetNoText(ctx, f.actor, editing.NoTextCommand{VersionID: page.ID, ExpectedVersion: page.SourceSetVersion, NoText: true})
				if err != nil {
					t.Fatal(err)
				}
			}
			replacement := insertReplacementAsset(f)
			stored, err := f.documents.ReplaceImage(ctx, f.actor, editing.ImageReplacement{FileID: file.ID, AssetID: replacement, ExpectedVersion: file.Version})
			if err != nil || stored.NoText != noText || stored.ID != page.ID || stored.SourceSetVersion != page.SourceSetVersion+1 {
				t.Fatal("empty replacement changed the page flags or identity", stored, err)
			}
			details, err := f.documents.VersionDetails(ctx, page.ID)
			if err != nil || len(details.Sources) != 0 {
				t.Fatal("empty replacement created originals", details, err)
			}
		}
		file, err := f.documents.CreateFile(ctx, f.actor, editing.FileDraft{ProjectID: f.project, Name: "not-uploaded.png", Kind: "image"})
		if err != nil {
			t.Fatal(err)
		}
		_, err = f.documents.ReplaceImage(ctx, f.actor, editing.ImageReplacement{FileID: file.ID, AssetID: f.asset, ExpectedVersion: file.Version})
		requireAutomationCode(t, err, biz.CodeConflict)
	})

	t.Run("clear is atomic and preserves dependent records", func(t *testing.T) {
		f := newAutomationFixture(t, ctx, pool, actor, team)
		file, page, sources := f.page("image", "first original", "second original", "third original")
		f.edit(sources[1], editing.SourcePatch{Requirement: new("ignored")})
		translation := f.save(sources[0].ID, "selected translation")
		if _, err := f.editor.Proofread(ctx, f.actor, editing.ProofreadCommand{ID: translation.ID, Selected: true, ExpectedVersion: translation.Version}); err != nil {
			t.Fatal(err)
		}
		if _, err := f.documents.AddComment(ctx, f.actor, editing.CommentDraft{SourceID: sources[0].ID, Content: "retained note"}); err != nil {
			t.Fatal(err)
		}
		term, err := f.terms.Add(ctx, f.actor, terminology.AddCommand{BaseID: f.base, Draft: terminology.Draft{Source: "original", Target: "原文"}})
		if err != nil {
			t.Fatal(err)
		}
		_, other, _ := f.page("image", "untouched original")
		otherBefore := capturePageRecords(t, ctx, pool, other.ID)
		// Imported data may have sparse and duplicate order keys; clearing it must not self-conflict
		// when the existing archive command compacts the remaining rows in the same transaction.
		f.exec(`UPDATE sources SET order_key=CASE WHEN id=$1 THEN 10 ELSE 20 END WHERE file_version_id=$2`, sources[0].ID, page.ID)
		in := capturedClear(t, f, page.ID)
		before := capturePageRecords(t, ctx, pool, page.ID)
		conflicts := []editing.ClearSourcesCommand{in, in, in}
		conflicts[0].ExpectedVersion--
		conflicts[1].Sources = append([]editing.SourceExpectation(nil), in.Sources[:len(in.Sources)-1]...)
		conflicts[2].Sources = append([]editing.SourceExpectation(nil), in.Sources...)
		conflicts[2].Sources[2].ExpectedVersion++
		for _, stale := range conflicts {
			_, err := f.documents.ClearSources(ctx, f.actor, stale)
			requireAutomationCode(t, err, biz.CodeConflict)
			if after := capturePageRecords(t, ctx, pool, page.ID); after != before {
				t.Fatal("clear version conflict partially archived the page")
			}
		}
		// A late storage failure rolls back all earlier archives and revision/history writes.
		f.exec(`CREATE FUNCTION app.test_reject_clear_notify() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN IF NEW.object_id='` + strconv.FormatInt(sources[0].ID, 10) + `' THEN RAISE EXCEPTION 'synthetic clear failure' USING ERRCODE='23514'; END IF; RETURN NEW; END $$`)
		f.exec(`CREATE TRIGGER test_reject_clear_notify BEFORE INSERT ON outbox FOR EACH ROW EXECUTE FUNCTION app.test_reject_clear_notify()`)
		_, err = f.documents.ClearSources(ctx, f.actor, in)
		if err == nil {
			t.Fatal("late clear failure accepted")
		}
		if after := capturePageRecords(t, ctx, pool, page.ID); after != before {
			t.Fatal("late clear failure left archived rows or history")
		}
		f.exec(`DROP TRIGGER test_reject_clear_notify ON outbox`)
		f.exec(`DROP FUNCTION app.test_reject_clear_notify()`)
		cleared, err := f.documents.ClearSources(ctx, f.actor, in)
		if err != nil || len(cleared.RemovedIDs) != len(in.Sources) || cleared.SourceSetVersion <= in.ExpectedVersion {
			t.Fatal("clear did not advance the full page", cleared, err)
		}
		for _, source := range sources {
			stored := f.source(source.ID)
			if !stored.Archived || stored.Content != source.Content || stored.TextVersion != source.TextVersion {
				t.Fatal("clear lost original identity or text", stored)
			}
			history, err := f.editor.SourceHistory(ctx, source.ID)
			if err != nil || len(history) < 2 {
				t.Fatal("clear did not retain and append original history", history, err)
			}
		}
		if after := capturePageRecords(t, ctx, pool, page.ID); after.Related != before.Related {
			t.Fatal("clear changed translations, proofreading, comments or translation history")
		}
		if after := capturePageRecords(t, ctx, pool, other.ID); after != otherBefore {
			t.Fatal("clear changed another page")
		}
		terms, err := f.terms.Terms(ctx, f.base, terminology.Query{Limit: 100})
		if err != nil || len(terms) != 1 || !reflect.DeepEqual(terms[0], term) {
			t.Fatal("clear changed shared terminology", terms, err)
		}
		current, err := f.documents.File(ctx, file.ID)
		if err != nil || !reflect.DeepEqual(current, file) {
			t.Fatal("clear changed the original file", current, err)
		}
		empty := capturedClear(t, f, page.ID)
		recleared, err := f.documents.ClearSources(ctx, f.actor, empty)
		if err != nil || len(recleared.RemovedIDs) != 0 || recleared.SourceSetVersion != empty.ExpectedVersion+1 {
			t.Fatal("clearing an empty page did not advance its revision", recleared, err)
		}
	})

	verifyPageCommandDraftInvalidation(t, ctx, pool, actor, team)
}

func verifyPageCommandDraftInvalidation(t *testing.T, ctx context.Context, pool *pgxpool.Pool, actor, team int64) {
	for _, mutation := range []string{"replace image", "clear originals", "clear empty page"} {
		for _, kind := range []string{"prefill", "analysis"} {
			t.Run(mutation+" invalidates "+kind+" draft", func(t *testing.T) {
				f := newAutomationFixture(t, ctx, pool, actor, team)
				originals := []string{"original text"}
				if mutation == "clear empty page" {
					originals = nil
				}
				file, page, _ := f.page("image", originals...)
				model := &inferenceProbe{t: t, pool: pool}
				discovered := automation.ModelResult{Items: []automation.Item{{ItemKey: "discovered", Content: new("discovered text"), Translation: "discovered translation", X: new(0.3), Y: new(0.4), PositionType: new("inside")}}}
				analyzer := analysisBoundaryFunc(func(context.Context, automation.PageAnalysisInput) (automation.ModelResult, automation.ModelMetadata, error) {
					model.calls++
					return discovered, automation.ModelMetadata{Model: "synthetic"}, nil
				})
				var pageAnalyzer automation.PageAnalyzer = &pageAnalysisProbe{inferenceProbe: model, x: 0.3}
				if len(originals) == 0 {
					pageAnalyzer = analyzer
					model.result = &discovered
				}
				service := f.service(pageAnalyzer, model)
				var result automation.ModelResult
				var id int64
				if kind == "prefill" {
					id = f.start(service, file.ID)
					if err := service.Run(ctx, id); err != nil {
						t.Fatal(err)
					}
					task, err := service.Get(ctx, id)
					if err != nil || task.Status != "awaiting_save" || task.Result == nil {
						t.Fatal("expected prefill draft", task, err)
					}
					result = *task.Result
				} else {
					mode := "markers"
					if len(originals) == 0 {
						mode = "both"
					}
					id = f.analyze(service, file, page, mode, false)
					if err := service.RunAnalysis(ctx, id); err != nil {
						t.Fatal(err)
					}
					task, err := service.GetAnalysis(ctx, id)
					if err != nil || task.Status != "awaiting_save" || task.Result == nil {
						t.Fatal("expected analysis draft", task, err)
					}
					result = *task.Result
				}
				if mutation == "replace image" {
					replacement := insertReplacementAsset(f)
					if _, err := f.documents.ReplaceImage(ctx, f.actor, editing.ImageReplacement{FileID: file.ID, AssetID: replacement, ExpectedVersion: file.Version}); err != nil {
						t.Fatal(err)
					}
				} else if _, err := f.documents.ClearSources(ctx, f.actor, capturedClear(t, f, page.ID)); err != nil {
					t.Fatal(err)
				}
				before := capturePageRecords(t, ctx, pool, page.ID)
				var err error
				if kind == "prefill" {
					_, err = service.Apply(ctx, f.actor, id, result)
				} else {
					_, err = service.ApplyAnalysis(ctx, f.actor, id, result)
				}
				requireAutomationCode(t, err, biz.CodeConflict)
				if after := capturePageRecords(t, ctx, pool, page.ID); after != before || model.calls != 1 {
					t.Fatal("stale draft changed formal data or repeated inference", model.calls)
				}
			})
		}
	}
}
