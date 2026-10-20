package bootstrap

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"poncis/backend/internal/biz"
	"poncis/backend/internal/biz/iam"
	"poncis/backend/internal/conf"
	"poncis/backend/internal/data/postgres"
	"poncis/backend/internal/data/redisstore"
	"poncis/backend/internal/data/storage"
)

// This exercises the assembled HTTP service and real database constraints. No worker,
// model, mail service or external object store runs, and the database is disposable.
func TestNewAccountWithoutTeamPostgresHTTP(t *testing.T) {
	dsn := os.Getenv("PONCIS_NO_TEAM_TEST_DSN")
	if dsn == "" {
		t.Skip("requires a disposable PONCIS_NO_TEAM_TEST_DSN")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	config, err := pgxpool.ParseConfig(dsn)
	if err != nil || config.ConnConfig.Database != "poncis_no_team_test" {
		t.Fatal("requires the explicitly named disposable database")
	}
	config.ConnConfig.RuntimeParams["search_path"] = "app,public"
	config.MaxConns = 2
	pool, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	var tables int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM pg_tables WHERE schemaname='app'`).Scan(&tables); err != nil || tables != 0 {
		t.Fatal("requires an empty disposable app schema", err)
	}
	if _, err := pool.Exec(ctx, `CREATE SCHEMA IF NOT EXISTS app`); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cleanup, stop := context.WithTimeout(context.Background(), 5*time.Second)
		defer stop()
		if _, err := pool.Exec(cleanup, `DROP SCHEMA app CASCADE`); err != nil {
			t.Error("clean disposable schema", err)
		}
	})
	if err := postgres.Initialize(ctx, pool, postgres.Options{Schema: "app"}); err != nil {
		t.Fatal(err)
	}
	cfg := conf.Config{TaskResultTTL: 600 * time.Second, LLMConnectTimeout: 5 * time.Second, StorageConnectTimeout: 5 * time.Second, DBSchema: "app", PublicURL: "http://no-team.test", SessionSecret: strings.Repeat("n", 32), StorageProvider: "local", LocalStorageDir: t.TempDir(), URLTTL: 60, UploadLimit: 1024, WorkerConcurrency: 1}
	store, err := storage.NewStorage(StorageOptions(cfg), false)
	if err != nil {
		t.Fatal(err)
	}
	memory := redisstore.New("127.0.0.1:1", "")
	defer memory.Close()
	runtime, err := New(pool, cfg, store, nil, false, memory)
	if err != nil {
		t.Fatal(err)
	}
	service, err := runtime.API()
	if err != nil {
		t.Fatal(err)
	}
	const password = "short6"
	_, err = service.Identity.CreateAccount(ctx, biz.Actor{Admin: true}, iam.CreateAccountCommand{Name: "Site administrator", Email: "administrator@example.invalid", Password: password, Admin: true})
	if err != nil {
		t.Fatal(err)
	}
	request := func(t *testing.T, method, path, token string, body any, status int) *httptest.ResponseRecorder {
		t.Helper()
		var encoded []byte
		if body != nil {
			encoded, err = json.Marshal(body)
			if err != nil {
				t.Fatal(err)
			}
		}
		target := path
		if !strings.HasPrefix(target, "/api/") && !strings.HasPrefix(target, "http") {
			target = "/api" + target
		}
		req := httptest.NewRequest(method, target, bytes.NewReader(encoded)).WithContext(ctx)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Origin", cfg.PublicURL)
		if method == "POST" && strings.HasSuffix(path, "/exports") {
			req.Header.Set("Idempotency-Key", "no-team-fixture-export")
		}
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		response := httptest.NewRecorder()
		service.Handler().ServeHTTP(response, req)
		if response.Code != status {
			t.Fatalf("%s %s status=%d, want %d: %s", method, path, response.Code, status, response.Body.String())
		}
		return response
	}
	object := func(t *testing.T, response *httptest.ResponseRecorder) map[string]any {
		t.Helper()
		var value map[string]any
		if err := json.Unmarshal(response.Body.Bytes(), &value); err != nil {
			t.Fatal(err)
		}
		return value
	}
	login := func(t *testing.T, email, secret string) string {
		t.Helper()
		value := object(t, request(t, "POST", "/auth/login", "", map[string]any{"email": email, "password": secret}, 200))
		token, ok := value["token"].(string)
		if !ok || len(token) != 43 {
			t.Fatal("login did not issue a session")
		}
		return token
	}
	admin := login(t, "administrator@example.invalid", password)
	newUser := func(t *testing.T, name string) (string, string) {
		t.Helper()
		email := name + "@example.invalid"
		value := object(t, request(t, "POST", "/users", admin, map[string]any{"name": name, "email": email, "password": password}, 201))
		if value["admin"] != false {
			t.Fatal("new ordinary account gained site authority")
		}
		return value["id"].(string), login(t, email, password)
	}
	empty := func(t *testing.T, token string) {
		t.Helper()
		for _, path := range []string{"/teams", "/projects", "/project-sets"} {
			response := request(t, "GET", path, token, nil, 200)
			if strings.TrimSpace(response.Body.String()) != "[]" {
				t.Fatalf("no-team %s did not return an empty array: %s", path, response.Body.String())
			}
		}
		if response := request(t, "GET", "/me/team", token, nil, 200); strings.TrimSpace(response.Body.String()) != "null" {
			t.Fatal("no-team current team is not null", response.Body.String())
		}
	}
	_, owner := newUser(t, "owner")
	team := object(t, request(t, "POST", "/teams", owner, map[string]any{"name": "Private team"}, 201))["id"].(string)
	teamPath := "/teams/" + team
	work := object(t, request(t, "POST", "/project-sets", owner, map[string]any{"team_id": team, "name": "Private work", "source_language": "ja", "target_language": "zh-CN"}, 201))["id"].(string)
	project := object(t, request(t, "POST", "/projects", owner, map[string]any{"team_id": team, "project_set_id": work, "name": "Private chapter", "source_language": "ja"}, 201))["id"].(string)
	projectPath := "/projects/" + project
	export := object(t, request(t, "POST", projectPath+"/exports", owner, map[string]any{"format": "zip", "mode": "draft"}, 202))["task_id"].(string)
	exportID, err := strconv.ParseInt(export, 10, 64)
	if err != nil {
		t.Fatal(err)
	}
	if err := runtime.exports.Run(ctx, exportID); err != nil {
		t.Fatal("build the fixture in temporary local storage", err)
	}
	var asset int64
	if err := pool.QueryRow(ctx, `SELECT artifact_asset_id FROM export_tasks WHERE id=$1 AND status='succeeded'`, exportID).Scan(&asset); err != nil {
		t.Fatal("successful local export has no artifact", err)
	}
	var translator string
	if err := pool.QueryRow(ctx, `SELECT id::text FROM roles WHERE team_id=$1 AND template_code='translator'`, team).Scan(&translator); err != nil {
		t.Fatal(err)
	}
	request(t, "PUT", teamPath+"/join-settings", owner, map[string]any{"policy": "approval", "expected_version": 0}, 200)

	t.Run("personal-account-and-permission-boundaries", func(t *testing.T) {
		id, token := newUser(t, "newcomer")
		empty(t, token)
		if value := object(t, request(t, "GET", "/me", token, nil, 200)); value["id"] != id {
			t.Fatal("current account is not the new account")
		}
		request(t, "GET", "/me/membership-requests", token, nil, 200)
		request(t, "PATCH", "/me", token, map[string]any{"name": "Renamed newcomer"}, 200)
		if value := object(t, request(t, "GET", "/me", token, nil, 200)); value["name"] != "Renamed newcomer" {
			t.Fatal("profile change did not persist")
		}
		request(t, "PATCH", "/me", token, map[string]any{"email": "newcomer-renamed@example.invalid", "current_password": "incorrect"}, 400)
		request(t, "PATCH", "/me", token, map[string]any{"email": "newcomer-renamed@example.invalid", "current_password": password}, 200)
		if value := object(t, request(t, "GET", "/me", token, nil, 200)); value["email"] != "newcomer-renamed@example.invalid" {
			t.Fatal("email change did not persist")
		}
		for _, path := range []string{
			"/users", teamPath, teamPath + "/roles", teamPath + "/members", teamPath + "/access", teamPath + "/membership-requests", teamPath + "/join-settings",
			"/projects?team_id=" + team, "/project-sets?team_id=" + team, "/me/recent-projects?team_id=" + team,
			"/project-sets/" + work, "/project-sets/" + work + "/term-base", projectPath, projectPath + "/files", projectPath + "/statistics", projectPath + "/targets", projectPath + "/exports",
			"/exports/" + export, "/exports/" + export + "/snapshot", fmt.Sprintf("/assets/%d", asset), fmt.Sprintf("/assets/%d/access", asset),
		} {
			request(t, "GET", path, token, nil, 403)
		}
		for _, action := range []struct {
			method, path string
			body         any
		}{
			{"POST", "/users", map[string]any{"name": "forbidden", "email": "forbidden@example.invalid", "password": password}},
			{"PATCH", teamPath, map[string]any{"name": "stolen", "expected_version": 1}},
			{"POST", "/project-sets", map[string]any{"team_id": team, "name": "stolen"}},
			{"POST", "/projects", map[string]any{"team_id": team, "project_set_id": work, "name": "stolen"}},
			{"POST", projectPath + "/exports", map[string]any{"format": "zip", "mode": "draft"}},
			{"POST", projectPath + "/analysis", map[string]any{}},
			{"POST", teamPath + "/invitations", map[string]any{"account": id, "role_id": translator}},
		} {
			request(t, action.method, action.path, token, action.body, 403)
		}
		replacement := "Safe&pass1234567"
		for _, rejected := range []string{"abc12🙂", "密码abc12", "abc 123"} {
			response := request(t, "POST", "/me/password", token, map[string]any{"current_password": password, "password": rejected}, 400)
			if !strings.Contains(response.Body.String(), "密码只允许英文字母、数字和常见半角符号，不含空格。") {
				t.Fatal("unsupported password character was not explained", response.Body.String())
			}
		}
		request(t, "GET", "/me", token, nil, 200)
		request(t, "POST", "/me/password", token, map[string]any{"current_password": "incorrect", "password": replacement}, 400)
		request(t, "POST", "/me/password", token, map[string]any{"current_password": password, "password": replacement}, 204)
		request(t, "GET", "/me", token, nil, 401)
		empty(t, login(t, "newcomer-renamed@example.invalid", replacement))
	})

	t.Run("explicit-project-role-cannot-replace-team-membership", func(t *testing.T) {
		id, token := newUser(t, "orphan-project-member")
		result, err := pool.Exec(ctx, `INSERT INTO memberships(user_id,project_id,role_id) SELECT $1,$2,id FROM roles WHERE project_id=$2 AND template_code='creator'`, id, project)
		if err != nil || result.RowsAffected() != 1 {
			t.Fatal("create the orphan project-role fixture", err)
		}
		empty(t, token)
		request(t, "GET", projectPath, token, nil, 403)
		request(t, "GET", projectPath+"/files", token, nil, 403)
		request(t, "GET", projectPath+"/exports", token, nil, 403)
		request(t, "GET", fmt.Sprintf("/assets/%d/access", asset), token, nil, 403)
	})

	t.Run("application-withdrawal-approval-and-last-team-leave", func(t *testing.T) {
		id, token := newUser(t, "applicant")
		info := object(t, request(t, "GET", teamPath+"/join-info", token, nil, 200))
		if info["name"] != "Private team" || info["policy"] != "approval" {
			t.Fatal("join preview is unavailable to a nonmember")
		}
		application := object(t, request(t, "POST", teamPath+"/applications", token, map[string]any{}, 201))
		empty(t, token)
		decisionPath := "/membership-requests/" + application["id"].(string) + "/decision"
		request(t, "POST", decisionPath, token, map[string]any{"decision": "accept", "expected_version": 1}, 409)
		request(t, "POST", decisionPath, token, map[string]any{"decision": "reject", "expected_version": 1}, 409)
		request(t, "POST", decisionPath, token, map[string]any{"decision": "withdraw", "expected_version": 1}, 200)
		empty(t, token)
		application = object(t, request(t, "POST", teamPath+"/applications", token, map[string]any{}, 201))
		request(t, "POST", "/membership-requests/"+application["id"].(string)+"/decision", owner, map[string]any{"decision": "accept", "expected_version": 1}, 200)
		var role string
		var version int64
		if err := pool.QueryRow(ctx, `SELECT r.template_code,m.version FROM memberships m JOIN roles r ON r.id=m.role_id WHERE m.team_id=$1 AND m.user_id=$2 AND m.active`, team, id).Scan(&role, &version); err != nil || role != "reader" {
			t.Fatal("approved applicant did not receive the default reader role", role, err)
		}
		request(t, "GET", projectPath, token, nil, 200)
		request(t, "GET", projectPath+"/exports", token, nil, 200)
		signed := object(t, request(t, "GET", fmt.Sprintf("/assets/%d/access", asset), token, nil, 200))["url"].(string)
		if response := request(t, "GET", signed, "", nil, 200); !bytes.HasPrefix(response.Body.Bytes(), []byte("PK")) {
			t.Fatal("reader did not download the completed ZIP")
		}
		request(t, "POST", projectPath+"/exports", token, map[string]any{"format": "zip", "mode": "draft"}, 403)
		request(t, "POST", teamPath+"/leave", token, map[string]any{"expected_version": version}, 204)
		empty(t, token)
		request(t, "GET", projectPath, token, nil, 403)
		request(t, "GET", fmt.Sprintf("/assets/%d/access", asset), token, nil, 403)
	})

	t.Run("received-invitation-and-own-team-creation", func(t *testing.T) {
		id, token := newUser(t, "invitee")
		invitation := object(t, request(t, "POST", teamPath+"/invitations", owner, map[string]any{"account": id, "role_id": translator}, 201))
		decisionPath := "/membership-requests/" + invitation["id"].(string) + "/decision"
		var inbox []map[string]any
		if err := json.Unmarshal(request(t, "GET", "/me/membership-requests", token, nil, 200).Body.Bytes(), &inbox); err != nil || len(inbox) != 1 || inbox[0]["id"] != invitation["id"] || inbox[0]["user_id"] != id {
			t.Fatal("received invitation missing from the recipient's own inbox", inbox, err)
		}
		if response := request(t, "GET", "/me/membership-requests", owner, nil, 200); strings.TrimSpace(response.Body.String()) != "[]" {
			t.Fatal("sender's personal inbox included its outgoing invitation", response.Body.String())
		}
		empty(t, token)
		request(t, "POST", decisionPath, token, map[string]any{"decision": "withdraw", "expected_version": 1}, 403)
		request(t, "POST", decisionPath, token, map[string]any{"decision": "reject", "expected_version": 1}, 200)
		empty(t, token)
		invitation = object(t, request(t, "POST", teamPath+"/invitations", owner, map[string]any{"account": id, "role_id": translator}, 201))
		request(t, "POST", "/membership-requests/"+invitation["id"].(string)+"/decision", token, map[string]any{"decision": "accept", "expected_version": 1}, 200)
		var role string
		if err := pool.QueryRow(ctx, `SELECT r.template_code FROM memberships m JOIN roles r ON r.id=m.role_id WHERE m.team_id=$1 AND m.user_id=$2 AND m.active`, team, id).Scan(&role); err != nil || role != "translator" {
			t.Fatal("invitation did not use its assigned role", role, err)
		}
		creatorID, creatorToken := newUser(t, "independent")
		empty(t, creatorToken)
		created := object(t, request(t, "POST", "/teams", creatorToken, map[string]any{"name": "Independent team"}, 201))["id"].(string)
		var count int
		if err := pool.QueryRow(ctx, `SELECT r.template_code,(SELECT count(*) FROM roles WHERE team_id=$1) FROM memberships m JOIN roles r ON r.id=m.role_id WHERE m.team_id=$1 AND m.user_id=$2 AND m.active`, created, creatorID).Scan(&role, &count); err != nil || role != "creator" || count != len(iam.RoleTemplates("team")) {
			t.Fatal("own team creation did not atomically initialize creator and roles", role, count, err)
		}
		current := object(t, request(t, "GET", "/me/team", creatorToken, nil, 200))
		if current["id"] != created {
			t.Fatal("new team did not become the current team")
		}
		request(t, "GET", teamPath, creatorToken, nil, 403)
		request(t, "POST", "/project-sets", creatorToken, map[string]any{"team_id": created, "name": "Own work", "source_language": "ja", "target_language": "zh-CN"}, 201)
		if _, err := strconv.ParseInt(created, 10, 64); err != nil {
			t.Fatal("created team ID is not a decimal string")
		}
	})
	request(t, http.MethodPost, "/auth/logout", owner, nil, 204)
	request(t, http.MethodGet, "/me", owner, nil, 401)
}
