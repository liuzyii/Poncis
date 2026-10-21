package data_test

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"poncis/backend/internal/biz"
	"poncis/backend/internal/biz/terminology"
	terminologydata "poncis/backend/internal/data/postgres/terminology"
)

func verifyTermHistory(t *testing.T, ctx context.Context, pool *pgxpool.Pool, repo *terminologydata.TermRepository, service *terminology.Service, baseID int64, actor biz.Actor) {
	t.Helper()
	current, err := service.Add(ctx, actor, terminology.AddCommand{BaseID: baseID, Draft: terminology.Draft{Source: "履歴", Target: "历史", Tip: "first", Type: 999}})
	if err != nil {
		t.Fatal(err)
	}
	first, err := service.History(ctx, current.ID)
	if err != nil || current.Type != terminology.TypeOther || len(first) != 1 || first[0].Type != current.Type || first[0].Source != current.Source || first[0].Target != current.Target || first[0].Tip != current.Tip || first[0].CreatorName != actor.Name || first[0].CreatedBy == nil || *first[0].CreatedBy != actor.ID || first[0].CreatedAt.IsZero() {
		t.Fatal("first history did not return the same current term record", err, first)
	}
	if _, err := pool.Exec(ctx, `UPDATE usr SET name='renamed account' WHERE id=$1`, actor.ID); err != nil {
		t.Fatal(err)
	}
	renamed, err := service.History(ctx, current.ID)
	if err != nil || !reflect.DeepEqual(first, renamed) {
		t.Fatal("account rename changed stored history attribution", err)
	}
	for edit := 1; edit <= 6; edit++ {
		current, err = service.Edit(ctx, biz.Actor{ID: actor.ID, Name: fmt.Sprintf("editor %d", edit)}, terminology.EditCommand{
			ID:    current.ID,
			Draft: terminology.Draft{Source: "履歴", Target: fmt.Sprintf("历史%d", edit), Tip: fmt.Sprintf("note %d", edit), Type: edit},
		})
		if err != nil || current.Type != edit {
			t.Fatal(err)
		}
	}
	var count int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM term WHERE term_base_id=$1 AND source='履歴'`, baseID).Scan(&count); err != nil || count != 5 {
		t.Fatal("database did not retain exactly five records of the natural group", count, err)
	}
	history, err := service.History(ctx, current.ID)
	if err != nil || len(history) != 5 {
		t.Fatal("history read", err, history)
	}
	for index, revision := range history {
		edit := index + 2
		if revision.TermBaseID != baseID || revision.Source != "履歴" || revision.Type != edit || revision.CreatorName != fmt.Sprintf("editor %d", edit) ||
			revision.CreatedBy == nil || *revision.CreatedBy != actor.ID || revision.Target != fmt.Sprintf("历史%d", edit) || revision.Tip != fmt.Sprintf("note %d", edit) ||
			revision.CreatedAt.IsZero() || (index > 0 && revision.ID <= history[index-1].ID) {
			t.Fatalf("retained records not oldest-first or lost attribution: %#v", history)
		}
	}
	latest := history[len(history)-1]
	if latest.ID != current.ID || latest.Type != current.Type || latest.Target != current.Target || latest.CreatorName != current.CreatorName {
		t.Fatal("retained history excludes the current record")
	}
	rejected := errors.New("reject enclosing term transaction")
	err = repo.Within(ctx, baseID, actor.ID, func(w terminology.Writer) error {
		term, err := w.Term(ctx, current.ID)
		if err != nil {
			return err
		}
		term.Target = "rolled back"
		term.Type = terminology.TypeOther
		if _, err = w.Store(ctx, term); err != nil {
			return err
		}
		return rejected
	})
	if !errors.Is(err, rejected) {
		t.Fatal("enclosing transaction did not fail", err)
	}
	after, err := service.History(ctx, current.ID)
	if err != nil || !reflect.DeepEqual(history, after) {
		t.Fatal("failed write committed history or retention pruning", err)
	}
	stored, err := repo.Term(ctx, current.ID)
	if err != nil || stored.ID != current.ID || stored.Target != current.Target || stored.CreatorName != current.CreatorName || !stored.CreatedAt.Equal(current.CreatedAt) {
		t.Fatal("failed write changed the current term", stored, err)
	}
	if _, err = service.Edit(ctx, actor, terminology.EditCommand{ID: current.ID, Remove: true}); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM term WHERE term_base_id=$1 AND source='履歴'`, baseID).Scan(&count); err != nil || count != 0 {
		t.Fatal("retained records survived deletion of the whole natural group", count, err)
	}
	if _, err = service.History(ctx, current.ID); err == nil {
		t.Fatal("deleted natural group still answered with history")
	}
}
