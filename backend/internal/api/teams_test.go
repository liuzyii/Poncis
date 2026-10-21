package api

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"poncis/backend/internal/biz"
	"poncis/backend/internal/biz/iam"
)

type teamEntryRepository struct {
	value   iam.Team
	creator int64
}

func (r *teamEntryRepository) Teams(context.Context, iam.TeamQuery) ([]iam.Team, error) {
	return []iam.Team{r.value}, nil
}
func (r *teamEntryRepository) CurrentTeam(_ context.Context, _ int64, selected int64, _ bool) (iam.Team, error) {
	if selected == r.value.ID {
		return r.value, nil
	}
	return iam.Team{}, &biz.Error{Code: biz.CodeNotFound, Message: "not found"}
}
func (r *teamEntryRepository) Team(context.Context, int64) (iam.Team, error) { return r.value, nil }
func (r *teamEntryRepository) CreateTeam(_ context.Context, creator int64, draft iam.TeamDraft, _ []iam.RoleTemplate) (iam.Team, error) {
	r.creator = creator
	r.value.Name = draft.Name
	r.value.Description = draft.Description
	return r.value, nil
}
func (r *teamEntryRepository) WithinTeam(ctx context.Context, _ int64, command func(iam.TeamWriter) error) error {
	return command(&teamEntryWriter{repo: r})
}

type teamEntryWriter struct{ repo *teamEntryRepository }

func (w *teamEntryWriter) Team() iam.Team { return w.repo.value }
func (w *teamEntryWriter) Store(_ context.Context, value iam.Team) (iam.Team, error) {
	value.Version++
	w.repo.value = value
	return value, nil
}

func TestTeamHTTPUsesTrustedCreatorAndKeepsEmptyCurrentTeam(t *testing.T) {
	gin.SetMode(gin.ReleaseMode)
	const own int64 = 2440836320
	const actorID int64 = 2491169177
	repo := &teamEntryRepository{value: iam.Team{ID: own, Name: "old", JoinPolicy: "closed", Version: 1}}
	service, err := iam.NewTeamService(repo)
	if err != nil {
		t.Fatal(err)
	}
	grants := &termEntryAccess{active: true, readProject: true}
	access, err := iam.NewAccessService(grants)
	if err != nil {
		t.Fatal(err)
	}
	a := &API{Dependencies: Dependencies{Teams: service, Access: access}}
	actor := iam.Account{ID: actorID}
	router := gin.New()
	router.Use(a.security())
	group := router.Group("/api", func(c *gin.Context) { c.Set("actor", actor); c.Next() })
	a.registerTeams(group)
	request := func(method string, path string, body string) *httptest.ResponseRecorder {
		t.Helper()
		out := httptest.NewRecorder()
		in := httptest.NewRequest(method, path, strings.NewReader(body))
		in.Header.Set("Content-Type", "application/json")
		router.ServeHTTP(out, in)
		return out
	}
	if out := request("GET", "/api/me/team", ""); out.Code != 200 || strings.TrimSpace(out.Body.String()) != "null" {
		t.Fatal("no working team became an error")
	}
	if out := request("GET", "/api/me/team?team_id=bad", ""); out.Code != 400 {
		t.Fatal("invalid selected team ID accepted")
	}
	created := request("POST", "/api/teams", `{"name":"new","description":"desc"}`)
	var payload map[string]any
	if created.Code != 201 || json.Unmarshal(created.Body.Bytes(), &payload) != nil || len(payload) != 5 || payload["join_policy"] != "closed" || repo.creator != actorID || grants.grants != 0 {
		t.Fatal("create used client actor or changed public shape")
	}
	if out := request("POST", "/api/teams", `{"name":"injected","user_id":"foreign"}`); out.Code != 400 {
		t.Fatal("create accepted client owner")
	}
	if out := request("GET", "/api/teams/"+strconv.FormatInt(own, 10), ""); out.Code != 200 || grants.grants != 1 {
		t.Fatal("single team read did not authorize once")
	}
	if out := request("PATCH", "/api/teams/"+strconv.FormatInt(own, 10), `{"name":"forbidden","expected_version":1}`); out.Code != 403 || repo.value.Name != "new" {
		t.Fatal("read capability granted management")
	}
	actor.Admin = true
	if out := request("PATCH", "/api/teams/"+strconv.FormatInt(own, 10), `{"name":"renamed","join_policy":"open","expected_version":1}`); out.Code != 200 || repo.value.Name != "renamed" || repo.value.JoinPolicy != "open" || repo.value.Version != 2 {
		t.Fatal("team metadata and joining policy did not share one save", out.Code, out.Body.String(), repo.value)
	}
	if out := request("PATCH", "/api/teams/"+strconv.FormatInt(own, 10), `{"join_policy":"invalid","expected_version":2}`); out.Code != 400 || repo.value.Version != 2 {
		t.Fatal("invalid joining policy changed the team", out.Code, repo.value)
	}
}
