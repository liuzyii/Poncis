package iam

import (
	"context"
	"errors"
	"testing"
	"time"

	"poncis/backend/internal/biz"
)

type contributorReader struct {
	ManagementReader
	projectID int64
	reads     int
	rows      []Contributor
	err       error
}

func (r *contributorReader) Contributors(_ context.Context, projectID int64) ([]Contributor, error) {
	r.projectID, r.reads = projectID, r.reads+1
	return r.rows, r.err
}

func TestContributorsValidateProjectAndKeepHistoricalAccounts(t *testing.T) {
	ctx := context.Background()
	repo := &contributorReader{}
	service, err := NewManagementService(repo)
	if err != nil {
		t.Fatal(err)
	}
	for _, scope := range []Scope{{Kind: "project"}, {Kind: "team", ID: 10}, {Kind: "other", ID: 10}} {
		var failure *biz.Error
		if _, err := service.Contributors(ctx, scope); !errors.As(err, &failure) || failure.Code != biz.CodeInvalid || repo.reads != 0 {
			t.Fatal("non-project contributor query reached storage", scope, err)
		}
	}
	scope := Scope{Kind: "project", ID: 100}
	values, err := service.Contributors(ctx, scope)
	if err != nil || values == nil || len(values) != 0 || repo.projectID != scope.ID {
		t.Fatal("empty ledger or exact project changed", values, err)
	}
	stamp := time.Date(2026, 10, 11, 0, 0, 0, 0, time.UTC)
	repo.rows = []Contributor{{UserID: 200, Name: "historical editor", Disabled: true, IsPlaceholder: true,
		LastEditedAt: stamp, Membership: &Membership{ID: 300, UserID: 200, Scope: scope, Active: false, Version: 2}}}
	values, err = service.Contributors(ctx, scope)
	if err != nil || len(values) != 1 || !values[0].Disabled || !values[0].IsPlaceholder || values[0].Membership.Active || values[0].LastEditedAt != stamp {
		t.Fatal("historical contributor was filtered or acquired access", values, err)
	}
	repo.err = errors.New("storage unavailable")
	if _, err := service.Contributors(ctx, scope); !errors.Is(err, repo.err) {
		t.Fatal("storage error hidden", err)
	}
}
