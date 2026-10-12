package api

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strconv"
	"testing"

	"github.com/gin-gonic/gin"

	"poncis/backend/internal/biz"
	"poncis/backend/internal/biz/iam"
)

type managementEntryReader struct {
	ownReads int
	noMember bool
}

func (r *managementEntryReader) Roles(_ context.Context, scope iam.Scope) ([]iam.Role, error) {
	return []iam.Role{{ID: 268382745, Scope: scope, Name: "reader", Permissions: []string{iam.ReadProject}, Version: 1}}, nil
}
func (r *managementEntryReader) Members(_ context.Context, scope iam.Scope, _ biz.Page) ([]iam.Membership, error) {
	return []iam.Membership{{ID: 719708611, Scope: scope, UserID: 410349263, RoleID: 268382745, Active: true, Version: 1}}, nil
}
func (r *managementEntryReader) OwnMembership(_ context.Context, scope iam.Scope, _ int64) (*iam.Membership, error) {
	r.ownReads++
	if r.noMember {
		return nil, nil
	}
	return &iam.Membership{ID: 719708611, Scope: scope, UserID: 410349263, RoleID: 268382745, Active: true, Version: 1}, nil
}
func (r *managementEntryReader) Profiles(context.Context, iam.Scope) ([]iam.MemberProfile, error) {
	return []iam.MemberProfile{{ID: 410349263, Name: "member name", Email: "member@example.invalid"}, {ID: 410349264, Name: "placeholder", IsPlaceholder: true}}, nil
}
func (r *managementEntryReader) Contributors(context.Context, int64) ([]iam.Contributor, error) {
	return nil, nil
}

func TestManagementHTTPPublishesCapabilitiesWithoutSecondAuthorization(t *testing.T) {
	gin.SetMode(gin.ReleaseMode)
	const scopeID int64 = 2440836320
	reader := &managementEntryReader{}
	service, err := iam.NewManagementService(reader)
	if err != nil {
		t.Fatal(err)
	}
	grants := &termEntryAccess{active: true, readProject: true}
	access, err := iam.NewAccessService(grants)
	if err != nil {
		t.Fatal(err)
	}
	a := &API{Dependencies: Dependencies{Management: service, Access: access}}
	router := gin.New()
	group := router.Group("/api", func(c *gin.Context) { c.Set("actor", iam.Account{ID: scopeID}); c.Next() }, a.authorize())
	a.registerManagementReads(group)
	request := func(path string) *httptest.ResponseRecorder {
		t.Helper()
		out := httptest.NewRecorder()
		router.ServeHTTP(out, httptest.NewRequest("GET", path, nil))
		return out
	}
	view := request("/api/teams/" + strconv.FormatInt(scopeID, 10) + "/access")
	var payload map[string]json.RawMessage
	if view.Code != 200 || grants.grants != 1 || reader.ownReads != 1 || json.Unmarshal(view.Body.Bytes(), &payload) != nil || len(payload) != 3 {
		t.Fatalf("scope access reread authority or changed shape: %d %s", view.Code, view.Body.String())
	}
	var member map[string]any
	if json.Unmarshal(payload["membership"], &member) != nil || member["team_id"] == nil || member["project_id"] != nil || len(member) != 7 {
		t.Fatal("domain scope did not map to one public parent")
	}
	reader.noMember = true
	view = request("/api/projects/" + strconv.FormatInt(scopeID, 10) + "/access")
	if view.Code != 200 || json.Unmarshal(view.Body.Bytes(), &payload) != nil || string(payload["membership"]) != "null" {
		t.Fatal("implicit access acquired invented own membership")
	}
	profiles := request("/api/teams/" + strconv.FormatInt(scopeID, 10) + "/member-profiles")
	var rows []map[string]any
	if profiles.Code != 200 || json.Unmarshal(profiles.Body.Bytes(), &rows) != nil || len(rows) != 2 || len(rows[0]) != 5 || rows[0]["email"] != "member@example.invalid" || rows[1]["email"] != "" {
		t.Fatal("scoped member email was omitted or invented")
	}
	for _, row := range rows {
		for _, private := range []string{"password_hash", "password_scheme", "admin", "needs_reset"} {
			if _, exists := row[private]; exists {
				t.Fatal("member profile exposed credentials or platform account state", private)
			}
		}
	}
	roleRows := request("/api/teams/" + strconv.FormatInt(scopeID, 10) + "/roles")
	var roles []map[string]any
	if roleRows.Code != 200 || json.Unmarshal(roleRows.Body.Bytes(), &roles) != nil || len(roles) != 1 || len(roles[0]) != 9 || roles[0]["project_id"] != nil {
		t.Fatal("public role projection changed")
	}
	before := reader.ownReads
	grants.active = false
	if out := request("/api/teams/" + strconv.FormatInt(scopeID, 10) + "/access"); out.Code != 403 || reader.ownReads != before {
		t.Fatal("revoked request reached access reader")
	}
}
