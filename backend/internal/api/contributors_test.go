package api

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"poncis/backend/internal/biz/iam"
)

type contributorEntryReader struct {
	managementEntryReader
	projectID int64
	reads     int
	rows      []iam.Contributor
}

func (r *contributorEntryReader) Contributors(_ context.Context, projectID int64) ([]iam.Contributor, error) {
	r.projectID, r.reads = projectID, r.reads+1
	return r.rows, nil
}

type contributorEntryAccess struct {
	allowedProject int64
	reads          int
	active         bool
}

func (r *contributorEntryAccess) Resolve(_ context.Context, resource iam.Resource) (iam.Scope, error) {
	return iam.Scope{Kind: "project", ID: resource.ID}, nil
}

func (r *contributorEntryAccess) Grants(_ context.Context, _ int64, scope iam.Scope) (iam.GrantSnapshot, error) {
	r.reads++
	grant := iam.Grant{Exists: true, Active: r.active && scope.ID == r.allowedProject, Permissions: []string{iam.ReadProject}}
	return iam.GrantSnapshot{Direct: grant, Team: grant}, nil
}

func TestContributorsHTTPUsesProjectReadAndPublicLedgerShape(t *testing.T) {
	gin.SetMode(gin.ReleaseMode)
	const projectID int64 = 1<<54 + 10
	const userID int64 = 1<<54 + 11
	scope := iam.Scope{Kind: "project", ID: projectID}
	stamp := time.Date(2026, 10, 11, 3, 4, 5, 0, time.UTC)
	repo := &contributorEntryReader{rows: []iam.Contributor{
		{UserID: userID, Name: "former editor", Email: "former@example.invalid", Disabled: true, IsPlaceholder: true, LastEditedAt: stamp, RoleName: "翻译",
			Membership: &iam.Membership{ID: userID + 1, UserID: userID, RoleID: userID + 2, Scope: scope, Active: false, Version: 3}},
		{UserID: userID + 3, Name: "team editor", LastEditedAt: stamp, RoleName: "校对", TeamActive: true},
	}}
	service, err := iam.NewManagementService(repo)
	if err != nil {
		t.Fatal(err)
	}
	grants := &contributorEntryAccess{allowedProject: projectID, active: true}
	access, err := iam.NewAccessService(grants)
	if err != nil {
		t.Fatal(err)
	}
	a := &API{Dependencies: Dependencies{Management: service, Access: access}}
	router := gin.New()
	group := router.Group("/api", func(c *gin.Context) { c.Set("actor", iam.Account{ID: userID}); c.Next() }, a.authorize())
	a.registerManagementReads(group)
	request := func(id int64) *httptest.ResponseRecorder {
		t.Helper()
		out := httptest.NewRecorder()
		router.ServeHTTP(out, httptest.NewRequest("GET", "/api/projects/"+strconv.FormatInt(id, 10)+"/contributors", nil))
		return out
	}
	out := request(projectID)
	var rows []map[string]any
	if out.Code != 200 || json.Unmarshal(out.Body.Bytes(), &rows) != nil || len(rows) != 2 || repo.projectID != projectID || repo.reads != 1 || grants.reads != 1 {
		t.Fatal("contributor entry did not authorize one exact project once", out.Code, out.Body.String())
	}
	if len(rows[0]) != 9 || rows[0]["user_id"] != strconv.FormatInt(userID, 10) || rows[0]["email"] != "former@example.invalid" || rows[0]["disabled"] != true || rows[0]["is_placeholder"] != true || rows[0]["last_edited_at"] != stamp.Format(time.RFC3339) {
		t.Fatal("public contributor account fields changed", rows[0])
	}
	member, ok := rows[0]["membership"].(map[string]any)
	if !ok || len(member) != 7 || member["project_id"] != strconv.FormatInt(projectID, 10) || member["team_id"] != nil || member["active"] != false {
		t.Fatal("inactive project override was omitted or mutated", rows[0])
	}
	if rows[1]["membership"] != nil || rows[1]["team_active"] != true || rows[1]["email"] != "" {
		t.Fatal("team contributor received an invented project membership", rows[1])
	}
	for _, row := range rows {
		for _, private := range []string{"password_hash", "password_scheme", "admin", "needs_reset"} {
			if _, exists := row[private]; exists {
				t.Fatal("contributor exposed private account field", private)
			}
		}
	}
	if out := request(projectID + 1); out.Code != 403 || repo.reads != 1 {
		t.Fatal("foreign project reached contributor reader", out.Code, out.Body.String())
	}
	grants.active = false
	if out := request(projectID); out.Code != 403 || repo.reads != 1 {
		t.Fatal("revoked request reached contributor reader", out.Code, out.Body.String())
	}
	grants.active = true
	repo.rows = nil
	if out := request(projectID); out.Code != 200 || out.Body.String() != "[]" {
		t.Fatal("empty ledger response must be an array", out.Code, out.Body.String())
	}
}
