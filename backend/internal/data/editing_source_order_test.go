package data

import (
	"context"
	"math"
	"reflect"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"poncis/backend/internal/biz"
	"poncis/backend/internal/biz/editing"
)

func verifySourceOrdering(t *testing.T, ctx context.Context, pool *pgxpool.Pool, edits *editing.Service, actorID, projectID, targetID int64) {
	t.Helper()
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, query, args...); err != nil {
			t.Fatal(err)
		}
	}
	pageID, versionID := fixtureID(), fixtureID()
	exec(`INSERT INTO files(id,project_id,name,display_name,kind) VALUES($1,$2,'ordered.jpg','ordered','image')`, pageID, projectID)
	exec(`INSERT INTO file_versions(id,file_id,project_id,version_no) VALUES($1,$2,$3,1)`, versionID, pageID, projectID)
	exec(`UPDATE files SET active_version_id=$1 WHERE id=$2`, versionID, pageID)
	ids := make([]int64, 6)
	for i, key := range []int64{0, 10, 10, 30, 70, math.MaxInt64} {
		ids[i] = fixtureID()
		exec(`INSERT INTO sources(id,file_version_id,project_id,content,order_key,x,y) VALUES($1,$2,$3,'original',$4,0.2,0.3)`, ids[i], versionID, projectID, key)
	}
	actor := biz.Actor{ID: actorID}
	translated, err := edits.SaveTranslation(ctx, actor, editing.SaveTranslationCommand{SourceID: ids[4], TargetID: targetID, Content: "translated"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = edits.Proofread(ctx, actor, editing.ProofreadCommand{ID: translated.ID, Selected: true, ExpectedVersion: translated.Version}); err != nil {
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
	checkOrder := func(expected []int64) []editing.Source {
		t.Helper()
		rows, err := repo.VersionSources(ctx, versionID, false)
		if err != nil {
			t.Fatal(err)
		}
		if len(rows) != len(expected) {
			t.Fatalf("source count = %d, want %d", len(rows), len(expected))
		}
		for i, row := range rows {
			if row.ID != expected[i] || row.OrderKey != int64(i+1) || row.TextVersion != 1 {
				t.Fatalf("position %d = %+v, want source %d with unchanged text version", i+1, row, expected[i])
			}
		}
		return rows
	}
	inserted, err := documents.AddSource(ctx, actor, editing.SourceDraft{VersionID: versionID, Source: editing.Source{Content: "inserted fifth", OrderKey: 5}})
	if err != nil || inserted.OrderKey != 5 || inserted.Version != 1 {
		t.Fatalf("insert did not return logical position 5: %+v, %v", inserted, err)
	}
	expected := []int64{ids[0], ids[1], ids[2], ids[3], inserted.ID, ids[4], ids[5]}
	rows := checkOrder(expected)
	for _, row := range rows {
		if row.ID != inserted.ID && (row.Content != "original" || row.X == nil || *row.X != 0.2 || row.Y == nil || *row.Y != 0.3 || row.Version != 2) {
			t.Fatalf("normalization changed source content/marker or missed revision: %+v", row)
		}
	}
	var sourceSet int64
	var history, notifications int
	if err := pool.QueryRow(ctx, `SELECT source_set_version,(SELECT count(*) FROM source_history h JOIN sources s ON h.source_id=s.id WHERE s.file_version_id=$1),(SELECT count(*) FROM outbox WHERE object_id=$2) FROM file_versions WHERE id=$1`, versionID, inserted.ID).Scan(&sourceSet, &history, &notifications); err != nil || sourceSet != 2 || history != 7 || notifications != 1 {
		t.Fatalf("insert structure/history/notification = %d/%d/%d: %v", sourceSet, history, notifications, err)
	}
	move := func(position int64, expectedVersion int64) editing.Source {
		t.Helper()
		value, err := edits.EditSource(ctx, actor, editing.EditSourceCommand{ID: inserted.ID, Patch: editing.SourcePatch{ExpectedVersion: expectedVersion, OrderKey: &position}})
		if err != nil {
			t.Fatal(err)
		}
		return value
	}
	moved := move(2, 1)
	if moved.OrderKey != 2 || moved.Version != 2 {
		t.Fatalf("move returned wrong order/version: %+v", moved)
	}
	checkOrder([]int64{ids[0], inserted.ID, ids[1], ids[2], ids[3], ids[4], ids[5]})
	moved = move(math.MaxInt64, 2)
	if moved.OrderKey != 7 || moved.Version != 3 {
		t.Fatalf("move to end was not clamped: %+v", moved)
	}
	expected = append(append([]int64{}, ids...), inserted.ID)
	before := checkOrder(expected)
	var translationText string
	var selected bool
	var translationVersion int64
	if err := pool.QueryRow(ctx, `SELECT content,selected,version FROM translations WHERE id=$1`, translated.ID).Scan(&translationText, &selected, &translationVersion); err != nil || translationText != "translated" || !selected || translationVersion != 2 {
		t.Fatalf("reordering changed translation/proofreading: %q/%t/%d, %v", translationText, selected, translationVersion, err)
	}
	if err := pool.QueryRow(ctx, `SELECT source_set_version,(SELECT count(*) FROM source_history h JOIN sources s ON h.source_id=s.id WHERE s.file_version_id=$1) FROM file_versions WHERE id=$1`, versionID).Scan(&sourceSet, &history); err != nil || sourceSet != 4 {
		t.Fatalf("moves did not each advance structure once: %d, %v", sourceSet, err)
	}
	// A failure after shifted rows and their history were written must roll back the whole insert.
	exec(`CREATE FUNCTION app.test_reject_order_history() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN IF NEW.content='__reject_order_history__' THEN RAISE EXCEPTION 'synthetic source history failure' USING ERRCODE='23514'; END IF; RETURN NEW; END $$`)
	exec(`CREATE TRIGGER test_reject_order_history BEFORE INSERT ON source_history FOR EACH ROW EXECUTE FUNCTION app.test_reject_order_history()`)
	_, err = documents.AddSource(ctx, actor, editing.SourceDraft{VersionID: versionID, Source: editing.Source{Content: "__reject_order_history__", OrderKey: 2}})
	if err == nil {
		t.Fatal("dependent history failure did not abort insertion")
	}
	after := checkOrder(expected)
	if !reflect.DeepEqual(before, after) {
		t.Fatal("failed insertion changed existing sources")
	}
	var retainedHistory int
	if err := pool.QueryRow(ctx, `SELECT source_set_version,(SELECT count(*) FROM source_history h JOIN sources s ON h.source_id=s.id WHERE s.file_version_id=$1) FROM file_versions WHERE id=$1`, versionID).Scan(&sourceSet, &retainedHistory); err != nil || sourceSet != 4 || retainedHistory != history {
		t.Fatalf("failed insertion leaked structure/history: %d/%d, %v", sourceSet, retainedHistory, err)
	}
	exec(`DROP TRIGGER test_reject_order_history ON source_history; DROP FUNCTION app.test_reject_order_history()`)
	appended, err := documents.AddSource(ctx, actor, editing.SourceDraft{VersionID: versionID, Source: editing.Source{Content: "append without explicit position"}})
	if err != nil || appended.OrderKey != 8 || appended.Version != 1 {
		t.Fatalf("unspecified position did not append: %+v, %v", appended, err)
	}
	checkOrder(append(expected, appended.ID))
	// Two insertions at the same position serialize through the page lock; neither can leave ties.
	parallelConfig := pool.Config().Copy()
	parallelConfig.MaxConns = 2
	parallelPool, err := pgxpool.NewWithConfig(ctx, parallelConfig)
	if err != nil {
		t.Fatal(err)
	}
	defer parallelPool.Close()
	parallelRepository, err := NewEditingRepository(parallelPool)
	if err != nil {
		t.Fatal(err)
	}
	parallelDocuments, err := editing.NewDocumentService(parallelRepository)
	if err != nil {
		t.Fatal(err)
	}
	type result struct {
		source editing.Source
		err    error
	}
	start := make(chan struct{})
	results := make(chan result, 2)
	for _, text := range []string{"concurrent first", "concurrent second"} {
		go func(content string) {
			<-start
			value, err := parallelDocuments.AddSource(ctx, actor, editing.SourceDraft{VersionID: versionID, Source: editing.Source{Content: content, OrderKey: 5}})
			results <- result{value, err}
		}(text)
	}
	close(start)
	insertedIDs := map[int64]bool{}
	for range 2 {
		result := <-results
		if result.err != nil || result.source.OrderKey != 5 {
			t.Fatalf("concurrent insertion failed: %+v, %v", result.source, result.err)
		}
		insertedIDs[result.source.ID] = true
	}
	rows, err = repo.VersionSources(ctx, versionID, false)
	if err != nil || len(rows) != 10 || len(insertedIDs) != 2 {
		t.Fatalf("concurrent insert count = %d/%d, %v", len(rows), len(insertedIDs), err)
	}
	retainedIDs := []int64{}
	for i, row := range rows {
		if row.OrderKey != int64(i+1) || (insertedIDs[row.ID] && i != 4 && i != 5) {
			t.Fatalf("concurrent insertion left a tie or wrong position: %+v", row)
		}
		if !insertedIDs[row.ID] {
			retainedIDs = append(retainedIDs, row.ID)
		}
	}
	if !reflect.DeepEqual(retainedIDs, append(expected, appended.ID)) {
		t.Fatal("concurrent insertion reordered existing originals")
	}
	if err := pool.QueryRow(ctx, `SELECT source_set_version FROM file_versions WHERE id=$1`, versionID).Scan(&sourceSet); err != nil || sourceSet != 7 {
		t.Fatalf("concurrent insertion structure version = %d, %v", sourceSet, err)
	}
}
