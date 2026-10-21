package data_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"poncis/backend/internal/biz"
	"poncis/backend/internal/biz/editing"
	editingdata "poncis/backend/internal/data/postgres/editing"
)

// One integration contract covers entry, page and project scopes: the same command's frozen
// pages, saved records and notifications commit once, and a failed page rolls the whole click back.
func verifyAtomicSavedPages(t *testing.T, ctx context.Context, pool *pgxpool.Pool, actorID, setID int64) {
	t.Helper()
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, query, args...); err != nil {
			t.Fatal(err)
		}
	}
	project := fixtureID()
	exec(`INSERT INTO app.project(id,project_set_id,name) VALUES($1,$2,'atomic save')`, project, setID)
	pageIDs, sourceIDs := []int64{fixtureID(), fixtureID()}, []int64{fixtureID(), fixtureID()}
	for i := range pageIDs {
		exec(`INSERT INTO app.page(id,project_id,name,display_name,kind) VALUES($1,$2,$3,$3,'image')`, pageIDs[i], project, "atomic-"+string(rune('a'+i)))
		exec(`INSERT INTO app.source(id,page_id,"order",raw) VALUES($1,$2,1,'before')`, sourceIDs[i], pageIDs[i])
	}
	repo, _ := editingdata.NewEditingRepository(pool)
	service, _ := editing.NewService(repo)
	command := editing.SaveCommand{ProjectID: project, Pages: []editing.PageEdits{
		{PageID: pageIDs[0], Entries: []editing.EntryEdits{{SourceID: sourceIDs[0], Source: &editing.SourcePatch{Raw: new("after")}, Translation: &editing.TranslationEdit{Content: "translation"}}, {ClientKey: "new-entry", Source: &editing.SourcePatch{Raw: new("new original"), X: new(0.2), Y: new(0.3)}}}},
		{PageID: pageIDs[1], Entries: []editing.EntryEdits{{SourceID: sourceIDs[1], Translation: &editing.TranslationEdit{Content: strings.Repeat("字", 1001)}}}},
	}}
	digest := func() string {
		t.Helper()
		var value string
		if err := pool.QueryRow(ctx, `SELECT md5(jsonb_build_array(
 (SELECT jsonb_agg(s ORDER BY s.id) FROM app.source s JOIN app.page p ON p.id=s.page_id WHERE p.project_id=$1),
 (SELECT jsonb_agg(t ORDER BY t.id) FROM app.translation t JOIN app.source s ON s.id=t.source_id JOIN app.page p ON p.id=s.page_id WHERE p.project_id=$1),
 (SELECT jsonb_agg(t ORDER BY t.id) FROM app.proof t JOIN app.source s ON s.id=t.source_id JOIN app.page p ON p.id=s.page_id WHERE p.project_id=$1))::text)`, project).Scan(&value); err != nil {
			t.Fatal(err)
		}
		return value
	}
	before := digest()
	if _, err := service.Save(ctx, biz.Actor{ID: actorID}, command); err == nil {
		t.Fatal("late translation validation should fail")
	}
	if digest() != before {
		t.Fatal("failed save left partial originals, saved texts or notifications")
	}
	command.Pages[1].Entries[0].Translation.Content = "second page"
	command.Pages[0].Entries[1].Proof = &editing.ProofEdit{Content: strings.Repeat("校", editing.MaxBodyCharacters+1)}
	_, err := service.Save(ctx, biz.Actor{ID: actorID}, command)
	var invalidProof *biz.Error
	if !errors.As(err, &invalidProof) || invalidProof.Code != biz.CodeInvalid || digest() != before {
		t.Fatal("oversized new-entry proofreading left a partial save", err)
	}
	command.Pages[0].Entries[1].Proof.Content = strings.Repeat("𠮷", editing.MaxBodyCharacters)
	stored, err := service.Save(ctx, biz.Actor{ID: actorID}, command)
	if err != nil || len(stored.Pages) != 2 || stored.Pages[0].SourceIDs["new-entry"] == 0 {
		t.Fatal("atomic save", stored, err)
	}
	if len(stored.Pages[0].Sources) != 2 || stored.Pages[0].Sources[0].Raw != "after" || len(stored.Pages[0].Translations) != 1 {
		t.Fatal("incomplete receipt", stored)
	}
	if len(stored.Pages[0].Proofs) != 1 || stored.Pages[0].Proofs[0].SourceID != stored.Pages[0].SourceIDs["new-entry"] || stored.Pages[0].Proofs[0].Content != command.Pages[0].Entries[1].Proof.Content {
		t.Fatal("new-entry proofreading was not independent or counted Unicode bytes", stored)
	}
	current, translation := stored.Pages[0].Sources[0], stored.Pages[0].Translations[0]
	noop := editing.SaveCommand{ProjectID: project, Pages: []editing.PageEdits{{
		PageID: pageIDs[0],
		Entries: []editing.EntryEdits{{SourceID: current.ID,
			Source:      &editing.SourcePatch{Raw: new(current.Raw), Order: new(current.Order)},
			Translation: &editing.TranslationEdit{Content: translation.Content}}},
	}}}
	unchanged, err := service.Save(ctx, biz.Actor{ID: actorID}, noop)
	if err != nil || unchanged.Pages[0].Sources[0].ID != current.ID || unchanged.Pages[0].Translations[0].ID != translation.ID {
		t.Fatal("unchanged properties rewrote identity", unchanged, err)
	}
	// Archiving blocks every new save instead of replaying an old body.
	exec(`UPDATE app.project SET status='archived' WHERE id=$1`, project)
	before = digest()
	_, err = service.Save(ctx, biz.Actor{ID: actorID}, noop)
	var conflict *biz.Error
	if !errors.As(err, &conflict) || conflict.Code != biz.CodeConflict || digest() != before {
		t.Fatal("archived project accepted a write", err)
	}
	exec(`UPDATE app.project SET status='active' WHERE id=$1`, project)

	foreignProject, foreignPage := fixtureID(), fixtureID()
	exec(`INSERT INTO app.project(id,project_set_id,name) VALUES($1,$2,'foreign save scope')`, foreignProject, setID)
	exec(`INSERT INTO app.page(id,project_id,name,display_name,kind) VALUES($1,$2,'foreign','foreign','image')`, foreignPage, foreignProject)
	control, err := pgx.ConnectConfig(ctx, pool.Config().ConnConfig.Copy())
	if err != nil {
		t.Fatal(err)
	}
	defer control.Close(context.Background())
	locked, err := control.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer locked.Rollback(context.Background())
	if _, err = locked.Exec(ctx, `SELECT id FROM app.project WHERE id=$1 FOR UPDATE`, foreignProject); err != nil {
		t.Fatal(err)
	}
	bounded, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	_, err = service.Save(bounded, biz.Actor{ID: actorID}, editing.SaveCommand{ProjectID: project, Pages: []editing.PageEdits{{PageID: foreignPage, Entries: []editing.EntryEdits{{ClientKey: "foreign-new", Source: &editing.SourcePatch{Raw: new("foreign")}}}}}})
	var invalid *biz.Error
	if !errors.As(err, &invalid) || invalid.Code != biz.CodeInvalid {
		t.Fatal("foreign page acquired its project's locked rows", err)
	}
}
