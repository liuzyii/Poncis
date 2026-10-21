package bootstrap_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"poncis/backend/internal/biz"
	"poncis/backend/internal/biz/iam"
	"poncis/backend/internal/bootstrap"
	"poncis/backend/internal/conf"
	"poncis/backend/internal/data/postgres"
	redisdata "poncis/backend/internal/data/redis"
	"poncis/backend/internal/data/storage"
)

// A new account can work without a team, cannot see another team's work, and can
// create its first team through the assembled HTTP service. All storage is disposable.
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
	if _, err := pool.Exec(ctx, `CREATE SCHEMA app`); err != nil {
		t.Fatal(err)
	}
	if err := postgres.Initialize(ctx, pool, postgres.Options{Schema: "app"}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cleanup, stop := context.WithTimeout(context.Background(), 5*time.Second)
		defer stop()
		if _, err := pool.Exec(cleanup, `DROP SCHEMA app CASCADE`); err != nil {
			t.Error("clean disposable schema", err)
		}
	})
	address := os.Getenv("PONCIS_REDIS_TEST_ADDRESS")
	if address != "127.0.0.1:56380" {
		t.Fatal("requires isolated Redis at 127.0.0.1:56380")
	}
	memory := redisdata.New(address, "")
	defer memory.Close()
	cfg := conf.Config{TaskResultTTL: 600 * time.Second, LLMConnectTimeout: 5 * time.Second, StorageConnectTimeout: 5 * time.Second,
		DBSchema: "app", PublicURL: "http://no-team.test", SessionSecret: strings.Repeat("n", 32), StorageProvider: "local",
		LocalStorageDir: t.TempDir(), URLTTL: 60, UploadLimit: 1024, WorkerConcurrency: 1}
	store, err := storage.NewStorage(bootstrap.StorageOptions(cfg), false)
	if err != nil {
		t.Fatal(err)
	}
	runtime, err := bootstrap.New(pool, cfg, store, nil, false, memory)
	if err != nil {
		t.Fatal(err)
	}
	service, err := runtime.API()
	if err != nil {
		t.Fatal(err)
	}
	const password = "test-pass123"
	_, err = service.Identity.CreateAccount(ctx, biz.Actor{Admin: true}, iam.CreateAccountCommand{
		Name: "Site administrator", Email: "administrator@example.invalid", Password: password, Admin: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	handler := service.Handler()
	request := func(method, path, token string, body any, status int) *httptest.ResponseRecorder {
		t.Helper()
		var encoded []byte
		if body != nil {
			var err error
			encoded, err = json.Marshal(body)
			if err != nil {
				t.Fatal(err)
			}
		}
		req := httptest.NewRequest(method, "/api"+path, bytes.NewReader(encoded)).WithContext(ctx)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Origin", cfg.PublicURL)
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, req)
		if response.Code != status {
			t.Fatalf("%s %s status=%d, want %d: %s", method, path, response.Code, status, response.Body.String())
		}
		return response
	}
	object := func(response *httptest.ResponseRecorder) map[string]any {
		t.Helper()
		var value map[string]any
		if err := json.Unmarshal(response.Body.Bytes(), &value); err != nil {
			t.Fatal(err)
		}
		return value
	}
	login := func(email string) string {
		t.Helper()
		value := object(request("POST", "/auth/login", "", map[string]any{"email": email, "password": password}, 200))
		token, ok := value["token"].(string)
		if !ok || token == "" {
			t.Fatal("login did not issue a session")
		}
		return token
	}
	admin := login("administrator@example.invalid")
	newUser := func(name string) (string, string) {
		t.Helper()
		email := name + "@example.invalid"
		value := object(request("POST", "/users", admin, map[string]any{"name": name, "email": email, "password": password}, 201))
		if value["admin"] != false {
			t.Fatal("new ordinary account gained site authority")
		}
		return value["id"].(string), login(email)
	}
	_, owner := newUser("owner")
	team := object(request("POST", "/teams", owner, map[string]any{"name": "Private team"}, 201))["id"].(string)
	work := object(request("POST", "/project-sets", owner, map[string]any{
		"team_id": team, "name": "Private work", "source_language": "ja", "target_language": "zh-CN",
	}, 201))["id"].(string)
	project := object(request("POST", "/projects", owner, map[string]any{
		"team_id": team, "project_set_id": work, "name": "Private chapter", "source_language": "ja",
	}, 201))["id"].(string)
	id, newcomer := newUser("newcomer")
	if value := object(request("GET", "/me", newcomer, nil, 200)); value["id"] != id {
		t.Fatal("current account changed")
	}
	for _, path := range []string{"/teams", "/project-sets", "/projects", "/me/membership-requests"} {
		if response := request("GET", path, newcomer, nil, 200); strings.TrimSpace(response.Body.String()) != "[]" {
			t.Fatal("new account did not receive an empty list", path, response.Body.String())
		}
	}
	if response := request("GET", "/me/team", newcomer, nil, 200); strings.TrimSpace(response.Body.String()) != "null" {
		t.Fatal("new account already has a current team", response.Body.String())
	}
	for _, path := range []string{
		"/users", "/teams/" + team, "/teams/" + team + "/members", "/project-sets/" + work, "/projects/" + project,
		"/projects/" + project + "/pages", "/projects?team_id=" + team, "/me/recent-projects?team_id=" + team, "/tasks?team_id=" + team,
	} {
		request("GET", path, newcomer, nil, 403)
	}
	created := object(request("POST", "/teams", newcomer, map[string]any{"name": "Own team"}, 201))
	if created["join_policy"] != "approval" {
		t.Fatal("new team has an unexpected join policy", created)
	}
	if current := object(request("GET", "/me/team", newcomer, nil, 200)); current["id"] != created["id"] {
		t.Fatal("first team did not become the current team", current)
	}
	request("POST", "/project-sets", newcomer, map[string]any{
		"team_id": created["id"], "name": "Own work", "source_language": "ja", "target_language": "zh-CN",
	}, 201)
	request("GET", "/teams/"+team, newcomer, nil, 403)
}
