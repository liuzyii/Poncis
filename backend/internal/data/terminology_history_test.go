package data

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"poncis/backend/internal/biz"
	"poncis/backend/internal/biz/terminology"
)

func verifyTermHistory(t *testing.T, ctx context.Context, pool *pgxpool.Pool, repo *TermRepository, service *terminology.Service, baseID int64, actor biz.Actor) {
	t.Helper()
	current, err := service.Add(ctx, actor, terminology.AddCommand{BaseID: baseID, Draft: terminology.Draft{Source: "履歴", Target: "历史", Tip: "first"}})
	if err != nil {
		t.Fatal(err)
	}
	first, err := service.History(ctx, current.ID)
	if err != nil || len(first) != 1 || first[0].Source != current.Source || first[0].Target != current.Target || first[0].Tip != current.Tip || first[0].EditorName != actor.Name || first[0].Version != current.Version || first[0].RecordedAt.IsZero() {
		t.Fatal("first history did not snapshot the current term", err)
	}
	if _, err := pool.Exec(ctx, `UPDATE users SET name='renamed account' WHERE id=$1`, actor.ID); err != nil {
		t.Fatal(err)
	}
	renamed, err := service.History(ctx, current.ID)
	if err != nil || !slices.Equal(first, renamed) {
		t.Fatal("account rename changed stored history byline", err)
	}
	for edit := 1; edit <= 6; edit++ {
		current, err = service.Edit(ctx, biz.Actor{ID: actor.ID, Name: fmt.Sprintf("editor %d", edit)}, terminology.EditCommand{
			ID: current.ID, ExpectedVersion: current.Version,
			Draft: terminology.Draft{Source: "履歴", Target: fmt.Sprintf("历史%d", edit), Tip: fmt.Sprintf("note %d", edit)},
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	var count int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM term_history WHERE term_id=$1`, current.ID).Scan(&count); err != nil || count != 5 {
		t.Fatal("database did not retain exactly five current snapshots", count, err)
	}
	history, err := service.History(ctx, current.ID)
	if err != nil || len(history) != 5 {
		t.Fatal("history read", err)
	}
	for index, revision := range history {
		edit := index + 2
		if revision.TermID != current.ID || revision.Version != int64(edit+1) || revision.EditorName != fmt.Sprintf("editor %d", edit) || revision.Source != "履歴" || revision.Target != fmt.Sprintf("历史%d", edit) || revision.Tip != fmt.Sprintf("note %d", edit) || revision.RecordedAt.IsZero() || (index > 0 && revision.ID <= history[index-1].ID) {
			t.Fatalf("retained snapshots not oldest-first: %#v", history)
		}
	}
	latest := history[len(history)-1]
	if latest.Version != current.Version || latest.Target != current.Target || latest.EditorName != current.LastEditorName {
		t.Fatal("retained history excludes the current revision")
	}
	rejected := errors.New("reject enclosing term transaction")
	err = repo.Within(ctx, baseID, func(w terminology.Writer) error {
		term, err := w.Term(ctx, current.ID)
		if err != nil {
			return err
		}
		term.Target = "rolled back"
		if _, err = w.Store(ctx, term); err != nil {
			return err
		}
		return rejected
	})
	if !errors.Is(err, rejected) {
		t.Fatal("enclosing transaction did not fail", err)
	}
	after, err := service.History(ctx, current.ID)
	if err != nil || !slices.Equal(history, after) {
		t.Fatal("failed write committed history or retention pruning", err)
	}
	stored, err := repo.Term(ctx, current.ID)
	if err != nil || stored != current {
		t.Fatal("failed write changed current term", err)
	}
	if _, err = service.Edit(ctx, actor, terminology.EditCommand{ID: current.ID, ExpectedVersion: current.Version, Remove: true}); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM term_history WHERE term_id=$1`, current.ID).Scan(&count); err != nil || count != 0 {
		t.Fatal("five retained snapshots survived term deletion", err)
	}
}
