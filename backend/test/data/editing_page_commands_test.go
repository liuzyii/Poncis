package data_test

import (
	"context"
	"reflect"
	"strconv"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"poncis/backend/internal/biz"
	"poncis/backend/internal/biz/editing"
	editingdata "poncis/backend/internal/data/postgres/editing"
)

// pageRecordSnapshot exposes accidental identity, history or dependent changes during a page command.
type pageRecordSnapshot struct{ Sources, Related string }

func capturePageRecords(t *testing.T, ctx context.Context, pool *pgxpool.Pool, pages ...int64) pageRecordSnapshot {
	t.Helper()
	var value pageRecordSnapshot
	err := pool.QueryRow(ctx, `WITH originals AS (SELECT * FROM source WHERE page_id=ANY($1::bigint[])),
		texts AS (SELECT * FROM translation WHERE source_id IN(SELECT id FROM originals))
		SELECT COALESCE((SELECT jsonb_agg(to_jsonb(s) ORDER BY id) FROM originals s),'[]')::text,
		jsonb_build_object('translation',COALESCE((SELECT jsonb_agg(to_jsonb(t) ORDER BY id) FROM texts t),'[]'),
		'proof',COALESCE((SELECT jsonb_agg(to_jsonb(p) ORDER BY id) FROM proof p WHERE source_id IN(SELECT id FROM originals)),'[]'),
		'comment',COALESCE((SELECT jsonb_agg(to_jsonb(c) ORDER BY id) FROM comment c WHERE source_id IN(SELECT id FROM originals)),'[]'))::text`, pages).
		Scan(&value.Sources, &value.Related)
	if err != nil {
		t.Fatal(err)
	}
	return value
}

func insertReplacementAsset(t *testing.T, ctx context.Context, pool *pgxpool.Pool, projectID int64) int64 {
	t.Helper()
	id := fixtureID()
	if _, err := pool.Exec(ctx, `INSERT INTO asset(id,project_id,purpose,name,path,content_type,status)
		VALUES($1,$2,'source_image','replacement.webp',$3,'image/webp','ready')`, id, projectID, "synthetic/replacement/"+strconv.FormatInt(id, 10)); err != nil {
		t.Fatal(err)
	}
	return id
}

func capturedClear(t *testing.T, repo *editingdata.EditingRepository, ctx context.Context, pageID int64) editing.ClearSourcesCommand {
	t.Helper()
	sources, err := repo.PageSources(ctx, pageID)
	if err != nil {
		t.Fatal(err)
	}
	in := editing.ClearSourcesCommand{PageID: pageID}
	for _, source := range sources {
		in.Sources = append(in.Sources, editing.SourceExpectation{ID: source.ID})
	}
	return in
}

func verifyPageCommands(t *testing.T, ctx context.Context, pool *pgxpool.Pool, actorID, teamID int64) {
	t.Helper()
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, query, args...); err != nil {
			t.Fatal(err)
		}
	}
	projectID, setID, pageID, assetID := fixtureID(), fixtureID(), fixtureID(), fixtureID()
	seedWork(t, ctx, pool, setID, teamID, "page commands work", "ja", "zh-CN")
	exec(`INSERT INTO project(id,project_set_id,name) VALUES($1,$2,'page commands')`, projectID, setID)
	exec(`INSERT INTO asset(id,project_id,purpose,name,path,status) VALUES($1,$2,'source_image','original.png','synthetic/original.png','ready')`, assetID, projectID)
	exec(`INSERT INTO page(id,project_id,name,display_name,kind,asset_id) VALUES($1,$2,'original.png','page','image',$3)`, pageID, projectID, assetID)
	repo, err := editingdata.NewEditingRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	documents, err := editing.NewDocumentService(repo)
	if err != nil {
		t.Fatal(err)
	}
	editor, err := editing.NewService(repo)
	if err != nil {
		t.Fatal(err)
	}
	actor := biz.Actor{ID: actorID}
	sources := []editing.Source{}
	for _, line := range []string{"first", "second", "third"} {
		value, err := documents.AddSource(ctx, actor, editing.SourceDraft{PageID: pageID, Source: editing.Source{Raw: line, X: new(0.2), Y: new(0.3), PositionType: new("inside")}})
		if err != nil {
			t.Fatal(err)
		}
		sources = append(sources, value)
	}
	if _, err := saveTestTranslation(t, ctx, editor, actor, projectID, pageID, sources[0].ID, "translated"); err != nil {
		t.Fatal(err)
	}
	if _, err := saveTestProof(t, ctx, editor, actor, projectID, pageID, sources[0].ID, "proofed"); err != nil {
		t.Fatal(err)
	}
	if _, err := documents.AddComment(ctx, actor, editing.CommentDraft{SourceID: sources[0].ID, Content: "retained note"}); err != nil {
		t.Fatal(err)
	}
	before := capturePageRecords(t, ctx, pool, pageID)
	title := "用户标题"
	page, err := documents.EditFile(ctx, actor, editing.PageEdit{ID: pageID, DisplayName: &title})
	if err != nil || page.DisplayName != title || page.Name != "original.png" {
		t.Fatal("title edit changed the real filename", page, err)
	}
	// Clear validates the captured page and rolls back everything on a late attribution failure.
	in := capturedClear(t, repo, ctx, pageID)
	exec(`CREATE FUNCTION app.test_reject_clear_edit() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN IF NEW.project_id='` + strconv.FormatInt(projectID, 10) + `' THEN RAISE EXCEPTION 'synthetic clear failure' USING ERRCODE='23514'; END IF; RETURN NEW; END $$`)
	exec(`CREATE TRIGGER test_reject_clear_edit BEFORE INSERT OR UPDATE ON project_user_edit FOR EACH ROW EXECUTE FUNCTION app.test_reject_clear_edit()`)
	_, err = documents.ClearSources(ctx, actor, in)
	if err == nil {
		t.Fatal("late clear failure accepted")
	}
	if after := capturePageRecords(t, ctx, pool, pageID); !reflect.DeepEqual(after, before) {
		t.Fatal("late clear failure left archived rows or saved records")
	}
	exec(`DROP TRIGGER test_reject_clear_edit ON project_user_edit`)
	exec(`DROP FUNCTION app.test_reject_clear_edit()`)
	stale := in
	stale.Sources = append([]editing.SourceExpectation(nil), in.Sources...)
	stale.Sources[0].ID = fixtureID()
	if _, err = documents.ClearSources(ctx, actor, stale); err == nil {
		t.Fatal("unknown source accepted by clear")
	}
	cleared, err := documents.ClearSources(ctx, actor, in)
	if err != nil || len(cleared.RemovedIDs) != len(in.Sources) {
		t.Fatal("clear did not archive the complete page", cleared, err)
	}
	for _, source := range sources {
		if _, err := repo.Source(ctx, source.ID); err == nil {
			t.Fatal("clear kept a deleted source", source.ID)
		}
	}
	var related int
	if err = pool.QueryRow(ctx, `SELECT
		(SELECT count(*) FROM translation WHERE source_id IN (SELECT id FROM source WHERE page_id=$1)) +
		(SELECT count(*) FROM proof WHERE source_id IN (SELECT id FROM source WHERE page_id=$1)) +
		(SELECT count(*) FROM comment WHERE source_id IN (SELECT id FROM source WHERE page_id=$1))`, pageID).Scan(&related); err != nil || related != 0 {
		t.Fatalf("clear left related records after hard deletion: %d %v", related, err)
	}
	empty := capturedClear(t, repo, ctx, pageID)
	if _, err := documents.ClearSources(ctx, actor, empty); err != nil {
		t.Fatal("clearing an empty page was refused", err)
	}
}
