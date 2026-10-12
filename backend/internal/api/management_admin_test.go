package api

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"poncis/backend/internal/biz/iam"
)

type administratorTeamRepository struct {
	managementCommandRepository
	currentRole, targetRole iam.Role
	stores                  int
}

func (r *administratorTeamRepository) WithinScope(ctx context.Context, scope iam.Scope, run func(iam.ManagementWriter) error) error {
	r.scope = scope
	r.calls++
	return run(&administratorTeamWriter{repo: r})
}

type administratorTeamWriter struct {
	iam.ManagementWriter
	repo *administratorTeamRepository
}

func (w *administratorTeamWriter) Role(_ context.Context, id int64) (iam.Role, error) {
	if id == w.repo.currentRole.ID {
		return w.repo.currentRole, nil
	}
	return w.repo.targetRole, nil
}

func (w *administratorTeamWriter) Member(_ context.Context, userID int64) (*iam.Membership, error) {
	return &iam.Membership{ID: 30, Scope: w.repo.scope, UserID: userID, RoleID: w.repo.currentRole.ID, Active: true, Version: 4}, nil
}

func (w *administratorTeamWriter) User(_ context.Context, id int64) (iam.MembershipSubject, error) {
	return iam.MembershipSubject{ID: id}, nil
}

func (w *administratorTeamWriter) StoreMember(_ context.Context, userID, roleID int64, active bool, previous *iam.Membership) (iam.Membership, error) {
	w.repo.stores++
	next := *previous
	next.UserID, next.RoleID, next.Active, next.Version = userID, roleID, active, previous.Version+1
	return next, nil
}

func TestSiteAdministratorCanAdjustTeamAdministratorButNotCreator(t *testing.T) {
	gin.SetMode(gin.ReleaseMode)
	creator := "creator"
	for _, test := range []struct {
		name                          string
		active                        bool
		currentCreator, targetCreator bool
		code                          int
	}{
		{"adjust team administrator role", true, false, false, 200},
		{"remove team administrator", false, false, false, 200},
		{"creator cannot be assigned", true, false, true, 409},
		{"creator cannot be replaced", true, true, false, 409},
	} {
		t.Run(test.name, func(t *testing.T) {
			scope := iam.Scope{Kind: "team", ID: 10}
			repo := &administratorTeamRepository{
				currentRole: iam.Role{ID: 40, Scope: scope, ManagementLevel: 400, Permissions: iam.DefaultPermissions("team")},
				targetRole:  iam.Role{ID: 41, Scope: scope, ManagementLevel: 100, Permissions: []string{iam.ReadProject}},
			}
			if test.currentCreator {
				repo.currentRole.TemplateCode, repo.currentRole.ManagementLevel = &creator, 500
			}
			if test.targetCreator {
				repo.targetRole.TemplateCode, repo.targetRole.ManagementLevel = &creator, 500
			}
			commands, err := iam.NewCommandService(repo)
			if err != nil {
				t.Fatal(err)
			}
			// No membership grant is supplied. Site authority must publish level 1000 at the entry.
			grants := &managementWriteAccess{scope: scope}
			access, err := iam.NewAccessService(grants)
			if err != nil {
				t.Fatal(err)
			}
			a := &API{Dependencies: Dependencies{ManagementCommands: commands, Access: access}}
			router := gin.New()
			group := router.Group("/api", func(c *gin.Context) { c.Set("actor", iam.Account{ID: 1, Admin: true}); c.Next() }, a.authorize())
			a.registerManagementWrites(group)
			body, err := json.Marshal(map[string]any{"user_id": "2", "role_id": "41", "active": test.active, "expected_version": 4})
			if err != nil {
				t.Fatal(err)
			}
			req := httptest.NewRequest("PUT", "/api/teams/10/members", strings.NewReader(string(body)))
			req.Header.Set("Content-Type", "application/json")
			out := httptest.NewRecorder()
			router.ServeHTTP(out, req)
			if out.Code != test.code || grants.grants != 0 || repo.calls != 1 {
				t.Fatal("site authority lost its level or required a team grant", out.Code, out.Body.String(), grants.grants, repo.calls)
			}
			if test.code != 200 {
				if repo.stores != 0 {
					t.Fatal("creator protection wrote membership")
				}
				return
			}
			var member map[string]any
			if json.Unmarshal(out.Body.Bytes(), &member) != nil || member["role_id"] != "41" || member["active"] != test.active || member["version"] != float64(5) || repo.stores != 1 {
				t.Fatal("site administrator did not update the team member", out.Body.String(), repo.stores)
			}
		})
	}
}
