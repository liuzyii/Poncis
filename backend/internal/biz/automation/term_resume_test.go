package automation

import (
	"context"
	"errors"
	"testing"
	"time"

	"poncis/backend/internal/biz"
	"poncis/backend/internal/biz/tasks"
)

func TestTermGroupProcessesAfterSkippedFirstChapter(t *testing.T) {
	f, service := newTermTasksFixture(t)
	f.input[6] = TermExtractionInput{ProjectID: 6}
	groupID, err := service.Start(context.Background(), biz.Actor{ID: 9}, 8,
		[]TermTaskProject{{ID: 6, SkipEmpty: true}, {ID: 2, SkipEmpty: true}})
	if err != nil {
		t.Fatal(err)
	}
	if err := service.Run(context.Background(), groupID); err != nil {
		t.Fatal(err)
	}
	if len(f.paid) != 1 || f.paid[0].ProjectID != 2 || f.children[0].Status != tasks.StatusSucceeded || f.children[1].Status != tasks.StatusSucceeded {
		t.Fatal("skipped first chapter stranded remaining work", f.children, f.paid)
	}
}

func TestTermGroupResumesYieldWithSuccessfulFirstChapter(t *testing.T) {
	f, service := newTermTasksFixture(t)
	groupID, err := service.Start(context.Background(), biz.Actor{ID: 9}, 8,
		[]TermTaskProject{{ID: 2}, {ID: 6}})
	if err != nil {
		t.Fatal(err)
	}
	firstResult := &TermExtractionResult{Proposals: []ProposedTerm{{Source: "Tokyo", Target: "东京", Type: 2}}}
	f.children[0].Status, f.children[0].Result = tasks.StatusSucceeded, firstResult
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := service.Run(ctx, groupID); !errors.Is(err, ErrTermTaskYield) || len(f.paid) != 0 {
		t.Fatal("slice did not yield before another paid call", err, f.paid)
	}
	if err := service.Run(context.Background(), groupID); err != nil {
		t.Fatal(err)
	}
	if len(f.paid) != 1 || f.paid[0].ProjectID != 6 || f.children[0].Result != firstResult ||
		len(f.paid[0].ContextTerms) != 1 || f.paid[0].ContextTerms[0].Source != "Tokyo" || f.children[1].Status != tasks.StatusSucceeded {
		t.Fatal("resuming repeated completed work or lost context", f.children, f.paid)
	}
}
