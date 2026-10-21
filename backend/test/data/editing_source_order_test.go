package data_test

import (
	"context"
	"math"
	"reflect"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"poncis/backend/internal/biz"
	"poncis/backend/internal/biz/editing"
	editingdata "poncis/backend/internal/data/postgres/editing"
)

// verifySourceOrdering keeps the final-layout ordering, range rejection and concurrent-insertion coverage on
// the flat page model: order is compacted per page, and a concurrent insert cannot leave ties.
func verifySourceOrdering(t *testing.T, ctx context.Context, pool *pgxpool.Pool, edits *editing.Service, actorID, projectID, _ int64) {
	t.Helper()
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, query, args...); err != nil {
			t.Fatal(err)
		}
	}
	pageID := fixtureID()
	exec(`INSERT INTO page(id,project_id,name,display_name,kind) VALUES($1,$2,'ordered.jpg','ordered','image')`, pageID, projectID)
	ids := make([]int64, 6)
	for i, key := range []int64{1, 2, 3, 4, 5, 6} {
		ids[i] = fixtureID()
		exec(`INSERT INTO source(id,page_id,raw,"order",x,y) VALUES($1,$2,'original',$3,0.2,0.3)`, ids[i], pageID, key)
	}
	repo, err := editingdata.NewEditingRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	documents, err := editing.NewDocumentService(repo)
	if err != nil {
		t.Fatal(err)
	}
	actor := biz.Actor{ID: actorID}
	checkOrder := func(expected []int64) []editing.Source {
		t.Helper()
		rows, err := repo.PageSources(ctx, pageID)
		if err != nil {
			t.Fatal(err)
		}
		if len(rows) != len(expected) {
			t.Fatalf("source count = %d, want %d", len(rows), len(expected))
		}
		for i, row := range rows {
			if row.ID != expected[i] || row.Order != int64(i+1) {
				t.Fatalf("position %d = %+v, want source %d", i+1, row, expected[i])
			}
		}
		return rows
	}
	inserted, err := documents.AddSource(ctx, actor, editing.SourceDraft{PageID: pageID, Source: editing.Source{Raw: "inserted fifth", Order: 5}})
	if err != nil || inserted.Order != 5 {
		t.Fatalf("insert did not return logical position 5: %+v, %v", inserted, err)
	}
	expected := []int64{ids[0], ids[1], ids[2], ids[3], inserted.ID, ids[4], ids[5]}
	rows := checkOrder(expected)
	for _, row := range rows {
		if row.ID != inserted.ID && (row.Raw != "original" || row.X == nil || *row.X != 0.2 || row.Y == nil || *row.Y != 0.3) {
			t.Fatalf("normalization changed source content or marker: %+v", row)
		}
	}
	position := int64(2)
	movedRow, err := saveTestSource(t, ctx, edits, actor, projectID, pageID, inserted.ID, editing.SourcePatch{Order: &position})
	if err != nil || movedRow.Order != 2 {
		t.Fatalf("move returned wrong order: %+v, %v", movedRow, err)
	}
	checkOrder([]int64{ids[0], inserted.ID, ids[1], ids[2], ids[3], ids[4], ids[5]})
	last := int64(math.MaxInt64)
	if _, err = saveTestSource(t, ctx, edits, actor, projectID, pageID, inserted.ID, editing.SourcePatch{Order: &last}); err == nil {
		t.Fatal("out-of-range order was silently clamped")
	}
	checkOrder([]int64{ids[0], inserted.ID, ids[1], ids[2], ids[3], ids[4], ids[5]})
	last = 7
	movedRow, err = saveTestSource(t, ctx, edits, actor, projectID, pageID, inserted.ID, editing.SourcePatch{Order: &last})
	if err != nil || movedRow.Order != 7 {
		t.Fatalf("explicit last position failed: %+v %v", movedRow, err)
	}
	expected = append(append([]int64{}, ids...), inserted.ID)
	checkOrder(expected)
	appended, err := documents.AddSource(ctx, actor, editing.SourceDraft{PageID: pageID, Source: editing.Source{Raw: "append without explicit position"}})
	if err != nil || appended.Order != 8 {
		t.Fatalf("unspecified position did not append: %+v, %v", appended, err)
	}
	checkOrder(append(expected, appended.ID))
	// A page save settles all explicit positions against one final layout, independent of the
	// request array; a duplicate position after a new row is inserted rolls back the whole click.
	bulkPage := fixtureID()
	exec(`INSERT INTO page(id,project_id,name,display_name,kind) VALUES($1,$2,'bulk-order.jpg','bulk order','image')`, bulkPage, projectID)
	bulkIDs := []int64{fixtureID(), fixtureID(), fixtureID()}
	for i, id := range bulkIDs {
		exec(`INSERT INTO source(id,page_id,"order",raw) VALUES($1,$2,$3,$4)`, id, bulkPage, i+1, string(rune('A'+i)))
	}
	bulk, err := edits.Save(ctx, actor, editing.SaveCommand{ProjectID: projectID, Pages: []editing.PageEdits{{PageID: bulkPage, Entries: []editing.EntryEdits{
		{SourceID: bulkIDs[0], Source: &editing.SourcePatch{Order: new(int64(3)), Raw: new("A edited")}},
		{ClientKey: "inserted", Source: &editing.SourcePatch{Order: new(int64(2)), Raw: new("new")}},
		{SourceID: bulkIDs[2], Source: &editing.SourcePatch{Order: new(int64(1))}},
	}}}})
	if err != nil {
		t.Fatal("simultaneous page layout", err)
	}
	insertedID := bulk.Pages[0].SourceIDs["inserted"]
	wantBulk := []int64{bulkIDs[2], insertedID, bulkIDs[0], bulkIDs[1]}
	checkBulk := func() []editing.Source {
		t.Helper()
		rows, err := repo.PageSources(ctx, bulkPage)
		if err != nil || len(rows) != len(wantBulk) {
			t.Fatal("bulk layout", rows, err)
		}
		for i, row := range rows {
			if row.ID != wantBulk[i] || row.Order != int64(i+1) {
				t.Fatal("bulk layout misordered", rows)
			}
		}
		return rows
	}
	before := checkBulk()
	for _, target := range []int64{1, 6} {
		_, err = edits.Save(ctx, actor, editing.SaveCommand{ProjectID: projectID, Pages: []editing.PageEdits{{PageID: bulkPage, Entries: []editing.EntryEdits{
			{ClientKey: "rejected", Source: &editing.SourcePatch{Order: new(target), Raw: new("must rollback")}},
			{SourceID: bulkIDs[0], Source: &editing.SourcePatch{Order: new(int64(1)), Raw: new("must rollback too")}},
		}}}})
		if err == nil || !reflect.DeepEqual(checkBulk(), before) {
			t.Fatal("invalid source positions left partial changes", err)
		}
	}
	if err = documents.DeleteSource(ctx, actor, insertedID); err != nil {
		t.Fatal("delete inserted original", err)
	}
	wantBulk = []int64{bulkIDs[2], bulkIDs[0], bulkIDs[1]}
	checkBulk()
	// Two insertions at the same position serialize through the page lock; neither can leave ties.
	parallelConfig := pool.Config().Copy()
	parallelConfig.MaxConns = 2
	parallelPool, err := pgxpool.NewWithConfig(ctx, parallelConfig)
	if err != nil {
		t.Fatal(err)
	}
	defer parallelPool.Close()
	parallelRepository, err := editingdata.NewEditingRepository(parallelPool)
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
			value, err := parallelDocuments.AddSource(ctx, actor, editing.SourceDraft{PageID: pageID, Source: editing.Source{Raw: content, Order: 5}})
			results <- result{value, err}
		}(text)
	}
	close(start)
	insertedIDs := map[int64]bool{}
	for range 2 {
		result := <-results
		if result.err != nil || result.source.Order != 5 {
			t.Fatalf("concurrent insertion failed: %+v, %v", result.source, result.err)
		}
		insertedIDs[result.source.ID] = true
	}
	rows, err = repo.PageSources(ctx, pageID)
	if err != nil || len(rows) != 10 || len(insertedIDs) != 2 {
		t.Fatalf("concurrent insert count = %d/%d, %v", len(rows), len(insertedIDs), err)
	}
	retainedIDs := []int64{}
	for i, row := range rows {
		if row.Order != int64(i+1) || (insertedIDs[row.ID] && i != 4 && i != 5) {
			t.Fatalf("concurrent insertion left a tie or wrong position: %+v", row)
		}
		if !insertedIDs[row.ID] {
			retainedIDs = append(retainedIDs, row.ID)
		}
	}
	if !reflect.DeepEqual(retainedIDs, append(expected, appended.ID)) {
		t.Fatal("concurrent insertion reordered existing originals")
	}
}
