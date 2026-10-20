package bootstrap

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/redis/go-redis/v9"
	"poncis/backend/internal/api"
	"poncis/backend/internal/biz"
	"poncis/backend/internal/biz/automation"
	"poncis/backend/internal/biz/delivery"
	"poncis/backend/internal/biz/iam"
	"poncis/backend/internal/biz/tasks"
	"poncis/backend/internal/conf"
	"poncis/backend/internal/data"
	"poncis/backend/internal/data/llm"
	"poncis/backend/internal/data/postgres"
	"poncis/backend/internal/data/redisstore"
	"poncis/backend/internal/data/storage"
)

// The observer only synchronizes subscription readiness. Delivery and result reads
// still use the HTTP runtime's real bounded in-memory transport.
type observedPrefillSource struct {
	api.PrefillResultSource
	ready chan int64
}

func (s *observedPrefillSource) Subscribe(projectID, actorID int64) (<-chan automation.PrefillTask, func()) {
	ch, stop := s.PrefillResultSource.Subscribe(projectID, actorID)
	s.ready <- actorID
	return ch, stop
}

// This is an assembled HTTP/River/WebSocket acceptance check, with only the paid
// model replaced by a local protocol server. It never opens development storage.
func TestPrefillHTTPQueueAndPrivateTransientDeliveryPostgres(t *testing.T) {
	dsn := os.Getenv("PONCIS_PREFILL_TRANSPORT_TEST_DSN")
	if dsn == "" {
		t.Skip("requires a disposable PONCIS_PREFILL_TRANSPORT_TEST_DSN")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()
	poolConfig, err := pgxpool.ParseConfig(dsn)
	if err != nil || poolConfig.ConnConfig.Database != "poncis_prefill_transport_test" {
		t.Fatal("requires the explicitly named disposable prefill transport database")
	}
	poolConfig.ConnConfig.RuntimeParams["search_path"] = "app,public"
	poolConfig.MaxConns = 8
	pool, err := pgxpool.NewWithConfig(ctx, poolConfig)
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

	var modelCalls atomic.Int32
	var failDelivery atomic.Bool
	var failOutput func()
	modelServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		modelCalls.Add(1)
		var request struct {
			Input []struct {
				Content []transportModelContent `json:"content"`
			} `json:"input"`
		}
		if r.URL.Path != "/responses" || json.NewDecoder(r.Body).Decode(&request) != nil || len(request.Input) != 1 ||
			len(request.Input[0].Content) == 0 || len(request.Input[0].Content) > 2 {
			t.Error("unexpected local model protocol")
			http.Error(w, "invalid synthetic request", http.StatusBadRequest)
			return
		}
		answer, err := transportModelAnswer(request.Input[0].Content)
		if err != nil {
			t.Error("local model protocol", err)
			http.Error(w, "invalid synthetic reference", http.StatusBadRequest)
			return
		}
		if failDelivery.Swap(false) {
			failOutput()
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"status": "completed", "output": []any{map[string]any{
			"type": "message", "status": "completed", "role": "assistant", "content": []any{map[string]string{"type": "output_text", "text": string(answer)}},
		}}, "usage": map[string]int{"total_tokens": 12}})
	}))
	t.Cleanup(modelServer.Close)
	model, err := llm.NewClient(llm.Config{ReasoningEffort: "none", ConnectTimeout: 5 * time.Second, LLMBaseURL: modelServer.URL, LLMKey: "isolated-key", LLMModel: "isolated-model"})
	if err != nil {
		t.Fatal(err)
	}
	cfg := conf.Config{TaskResultTTL: 600 * time.Second, LLMConnectTimeout: 5 * time.Second, StorageConnectTimeout: 5 * time.Second, DBSchema: "app", PublicURL: "http://prefill.test", SessionSecret: strings.Repeat("p", 32),
		StorageProvider: "local", LocalStorageDir: t.TempDir(), URLTTL: 60, UploadLimit: 1024, WorkerConcurrency: 1}
	store, err := storage.NewStorage(StorageOptions(cfg), false)
	if err != nil {
		t.Fatal(err)
	}
	address := os.Getenv("PONCIS_REDIS_TEST_ADDRESS")
	if address != "127.0.0.1:56380" {
		t.Fatal("requires isolated Redis at 127.0.0.1:56380")
	}
	memory := redisstore.New(address, "")
	defer memory.Close()
	runtime, err := New(pool, cfg, store, model, false, memory)
	if err != nil {
		t.Fatal(err)
	}
	service, err := runtime.API()
	if err != nil {
		t.Fatal(err)
	}
	ready := make(chan int64, 2)
	service.PrefillResults = &observedPrefillSource{PrefillResultSource: service.PrefillResults, ready: ready}
	analysisReady := make(chan int64, 2)
	service.AnalysisResults = &observedAnalysisSource{AnalysisResultSource: service.AnalysisResults, ready: analysisReady}
	server := httptest.NewServer(service.Handler())
	t.Cleanup(server.Close)
	request := func(method, path, token string, body any, status int) map[string]json.RawMessage {
		t.Helper()
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		req, err := http.NewRequestWithContext(ctx, method, server.URL+"/api"+path, bytes.NewReader(raw))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Origin", cfg.PublicURL)
		req.Header.Set("Content-Type", "application/json")
		response, err := server.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		var value map[string]json.RawMessage
		if err := json.NewDecoder(response.Body).Decode(&value); err != nil || response.StatusCode != status {
			t.Fatalf("%s %s returned %d: %s (%v)", method, path, response.StatusCode, value, err)
		}
		return value
	}
	field := func(object map[string]json.RawMessage, key string) string {
		t.Helper()
		var value string
		if err := json.Unmarshal(object[key], &value); err != nil {
			t.Fatal("missing string field", key, err)
		}
		return value
	}
	newUser := func(name string) (int64, string) {
		t.Helper()
		account, err := service.Identity.CreateAccount(ctx, biz.Actor{Admin: true}, iam.CreateAccountCommand{Name: name, Email: name + "@example.invalid", Password: "short6"})
		if err != nil {
			t.Fatal(err)
		}
		login, err := service.Identity.Login(ctx, account.Email, "short6")
		if err != nil {
			t.Fatal(err)
		}
		return account.ID, login.Token
	}
	ownerID, owner := newUser("prefill-owner")
	otherID, other := newUser("prefill-peer")
	team := field(request("POST", "/teams", owner, map[string]any{"name": "Synthetic team"}, 201), "id")
	work := field(request("POST", "/project-sets", owner, map[string]any{"team_id": team, "name": "Synthetic work", "source_language": "ja", "target_language": "zh-CN"}, 201), "id")
	project := field(request("POST", "/projects", owner, map[string]any{"team_id": team, "project_set_id": work, "name": "Synthetic chapter", "source_language": "ja"}, 201), "id")
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, query, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO membership(user_id,team_id,role_id) SELECT $1,$2,id FROM role WHERE team_id=$2 AND template_code='translator'`, otherID, team)
	var fileID, sourceID int64
	if err := pool.QueryRow(ctx, `INSERT INTO page(project_id,name,display_name,kind) VALUES($1,'synthetic.txt','synthetic','text') RETURNING id`, project).Scan(&fileID); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO source(page_id,"order",raw) VALUES($1,1,'保存された原文') RETURNING id`, fileID).Scan(&sourceID); err != nil {
		t.Fatal(err)
	}

	connect := func(token string) *websocket.Conn {
		t.Helper()
		conn, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(server.URL, "http")+"/ws?project_id="+project,
			&websocket.DialOptions{HTTPHeader: http.Header{"Authorization": {"Bearer " + token}, "Origin": {cfg.PublicURL}}})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = conn.CloseNow() })
		return conn
	}
	ownerWS, otherWS := connect(owner), connect(other)
	seen := map[int64]bool{}
	for len(seen) < 2 {
		select {
		case actor := <-ready:
			seen[actor] = true
		case <-ctx.Done():
			t.Fatal("WebSocket subscriptions did not become ready")
		}
	}
	if !seen[ownerID] || !seen[otherID] {
		t.Fatal("WebSocket subscriptions lost actor identity")
	}
	// The analysis subscription shares the connection and must be ready before admission so no
	// publication can happen before both actors observe it.
	seenAnalysis := map[int64]bool{}
	for len(seenAnalysis) < 2 {
		select {
		case actor := <-analysisReady:
			seenAnalysis[actor] = true
		case <-ctx.Done():
			t.Fatal("analysis subscriptions did not become ready")
		}
	}
	if !seenAnalysis[ownerID] || !seenAnalysis[otherID] {
		t.Fatal("analysis subscriptions lost actor identity")
	}
	// Independent adapters model the two process boundary; only the engine consumes jobs.
	engineMemory := redisstore.New(address, "")
	failOutput = func() { _ = engineMemory.Close() }
	defer engineMemory.Close()
	engine, err := New(pool, cfg, store, model, true, engineMemory)
	if err != nil {
		t.Fatal(err)
	}
	engineCtx, stopEngine := context.WithCancel(ctx)
	engineDone := make(chan error, 1)
	engine.config.HeartbeatFile = t.TempDir() + "/heartbeat.json"
	go func() { engineDone <- engine.Worker(engineCtx) }()
	listenerCtx, stopListener := context.WithCancel(ctx)
	listenerDone := make(chan struct{})
	go func() { defer close(listenerDone); runtime.ServeResults(listenerCtx) }()
	t.Cleanup(func() {
		stopEngine()
		if err := <-engineDone; err != nil {
			t.Error(err)
		}
		stopListener()
		<-listenerDone
	})
	// Pub/Sub initialization can lag admission; model responses are fast, so synchronize it.
	control := redis.NewClient(&redis.Options{Addr: address})
	defer control.Close()
	for {
		listeners, err := control.PubSubNumSub(ctx, "poncis:result:analysis", "poncis:result:prefill").Result()
		if err != nil {
			t.Fatal(err)
		}
		if listeners["poncis:result:analysis"] > 0 && listeners["poncis:result:prefill"] > 0 {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal("listeners not ready")
		case <-time.After(10 * time.Millisecond):
		}
	}
	submission := request("POST", "/projects/"+project+"/prefill", owner, map[string]any{}, 202)
	var ids []string
	if err := json.Unmarshal(submission["task_ids"], &ids); err != nil || len(ids) != 1 {
		t.Fatal("batch did not admit exactly one page", submission, err)
	}
	var event struct {
		Kind string `json:"kind"`
		Task struct {
			ID     string                  `json:"id"`
			Result *automation.ModelResult `json:"result"`
		} `json:"task"`
	}
	if err := wsjson.Read(ctx, ownerWS, &event); err != nil || event.Kind != "prefill_result" || event.Task.ID != ids[0] || event.Task.Result == nil || len(event.Task.Result.Items) != 1 || event.Task.Result.Items[0].Translation != "仅在内存中的译文" {
		t.Fatal("initiator did not receive the complete transient result", event, err)
	}
	if modelCalls.Load() != 1 {
		t.Fatal("engine did not execute exactly one model request", modelCalls.Load())
	}
	ownerRead := request("GET", "/prefill-tasks/"+ids[0], owner, nil, 200)
	peerRead := request("GET", "/prefill-tasks/"+ids[0], other, nil, 200)
	if string(ownerRead["result"]) == "null" || !bytes.Contains(ownerRead["result"], []byte("仅在内存中的译文")) || string(peerRead["result"]) != "null" {
		t.Fatal("memory result was missing or leaked to another project member", ownerRead, peerRead)
	}
	var groupID int64
	if err := pool.QueryRow(ctx, `SELECT id FROM work_run WHERE initiated_by=$1 AND kind='prefill' ORDER BY id DESC LIMIT 1`, ownerID).Scan(&groupID); err != nil {
		t.Fatal(err)
	}
	detailPath := "/tasks/" + strconv.FormatInt(groupID, 10) + "?team_id=" + team
	assertAvailable := func(detail map[string]json.RawMessage, want bool) {
		t.Helper()
		var items []struct {
			Available bool `json:"available"`
		}
		if err := json.Unmarshal(detail["items"], &items); err != nil || len(items) != 1 || items[0].Available != want {
			t.Fatal("task center advertised the wrong transient result lifetime", items, want, err)
		}
	}
	assertAvailable(request("GET", detailPath, owner, nil, 200), true)
	assertAvailable(request("GET", detailPath, other, nil, 200), false)
	// A missing result source cannot advertise recovery. Real Redis TTL expiry is checked by the data adapter test.
	freshAPI, err := runtime.API()
	if err != nil {
		t.Fatal(err)
	}
	readRecords, err := data.NewTaskRepository(pool, nil)
	if err != nil {
		t.Fatal(err)
	}
	withoutResultSources, err := tasks.NewService(readRecords, taskControls{automation: runtime.automation, exports: runtime.exports, terms: runtime.termTasks})
	if err != nil {
		t.Fatal(err)
	}
	freshAPI.Tasks = withoutResultSources
	req := httptest.NewRequest("GET", "/api"+detailPath, nil)
	req.Header.Set("Authorization", "Bearer "+owner)
	recorder := httptest.NewRecorder()
	freshAPI.Handler().ServeHTTP(recorder, req)
	var expired map[string]json.RawMessage
	if recorder.Code != 200 || json.Unmarshal(recorder.Body.Bytes(), &expired) != nil {
		t.Fatal("task metadata disappeared with its result transport", recorder.Code, recorder.Body.String())
	}
	assertAvailable(expired, false)
	readCtx, stopRead := context.WithTimeout(ctx, 250*time.Millisecond)
	defer stopRead()
	var peerEvent map[string]any
	if err := wsjson.Read(readCtx, otherWS, &peerEvent); err == nil {
		t.Fatal("another project member received a private result", peerEvent)
	}
	var original, status, queue string
	var translations int
	if err := pool.QueryRow(ctx, `SELECT raw FROM source WHERE id=$1`, sourceID).Scan(&original); err != nil || original != "保存された原文" {
		t.Fatal("automation changed the saved original", original, err)
	}
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM translation WHERE source_id=$1`, sourceID).Scan(&translations); err != nil || translations != 0 {
		t.Fatal("automation wrote a formal translation", translations, err)
	}
	if err := pool.QueryRow(ctx, `SELECT t.status FROM app.task t JOIN app.work_run r ON r.id=t.run_id WHERE t.id=$1 AND r.kind='prefill'`, ids[0]).Scan(&status); err != nil || status != "succeeded" {
		t.Fatal("missing successful metadata", status, err)
	}
	if err := pool.QueryRow(ctx, `SELECT queue FROM river_job WHERE kind=$2 AND args->>'task_id'=$1`, ids[0], (data.TaskArgs{}).Kind()).Scan(&queue); err != nil || queue != data.PrefillQueue {
		t.Fatal("page job escaped the engine's shared queue", queue, err)
	}
	var forbiddenColumns int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM information_schema.columns WHERE table_schema='app' AND table_name IN ('task','work_run','task_item') AND column_name=ANY($1::text[])`,
		[]string{"retain_result", "input_json", "result_json", "skipped_count", "attempt", "model_request_metadata", "error", "request_key"}).Scan(&forbiddenColumns); err != nil || forbiddenColumns != 0 {
		t.Fatal("removed prefill columns remain in the actual database", forbiddenColumns, err)
	}
	// Real recognition chain: synthetic PNG page, the same HTTP page queue, a private in-memory
	// result and a WebSocket delivery. Only the paid model is replaced by the local server above.
	canvas := image.NewRGBA(image.Rect(0, 0, 1, 1))
	canvas.Set(0, 0, color.White)
	var pngBytes bytes.Buffer
	if err := png.Encode(&pngBytes, canvas); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(pngBytes.Bytes())
	checksum := hex.EncodeToString(sum[:])
	pngRef := delivery.ObjectRef{Path: "analysis/page.png"}
	if _, err := store.Put(ctx, pngRef, bytes.NewReader(pngBytes.Bytes()),
		delivery.PutMetadata{Size: int64(pngBytes.Len()), ContentType: "image/png", Checksum: checksum}); err != nil {
		t.Fatal(err)
	}
	var imageAsset, imageSource, imageOriginalID int64
	if err := pool.QueryRow(ctx, `INSERT INTO asset(project_id,purpose,name,path,size_bytes,content_type,checksum,status)
 VALUES($1,'source_image','page.png',$2,$3,'image/png',$4,'ready') RETURNING id`,
		project, pngRef.Path, pngBytes.Len(), checksum).Scan(&imageAsset); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO page(project_id,name,display_name,kind,asset_id) VALUES($1,'page.png','page','image',$2) RETURNING id`,
		project, imageAsset).Scan(&imageSource); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO source(page_id,"order",raw) VALUES($1,1,'画像の原文') RETURNING id`, imageSource).Scan(&imageOriginalID); err != nil {
		t.Fatal(err)
	}
	submission = request("POST", "/projects/"+project+"/analysis", owner, map[string]any{}, 202)
	var analysisIDs []string
	if err := json.Unmarshal(submission["task_ids"], &analysisIDs); err != nil || len(analysisIDs) != 1 {
		t.Fatal("analysis admission did not create exactly one page", submission, err)
	}
	var analysisEvent struct {
		Kind string `json:"kind"`
		Task struct {
			ID              string                  `json:"id"`
			PageID          string                  `json:"page_id"`
			Result          *automation.ModelResult `json:"result"`
			CapturedSources []json.RawMessage       `json:"captured_sources"`
			QueuedAt        time.Time               `json:"queued_at"`
			StartedAt       *time.Time              `json:"started_at"`
			FinishedAt      *time.Time              `json:"finished_at"`
		} `json:"task"`
	}
	if err := wsjson.Read(ctx, ownerWS, &analysisEvent); err != nil || analysisEvent.Kind != "analysis_result" ||
		analysisEvent.Task.ID != analysisIDs[0] || analysisEvent.Task.PageID != strconv.FormatInt(imageSource, 10) ||
		len(analysisEvent.Task.CapturedSources) != 1 ||
		analysisEvent.Task.Result == nil || len(analysisEvent.Task.Result.Items) != 1 ||
		derefText(analysisEvent.Task.Result.Items[0].Content) != "画像の原文" ||
		analysisEvent.Task.Result.Items[0].SourceID == nil || *analysisEvent.Task.Result.Items[0].SourceID != imageOriginalID ||
		analysisEvent.Task.Result.Items[0].Order == nil || *analysisEvent.Task.Result.Items[0].Order != 1 {
		t.Fatal("initiator did not receive the complete recognition baseline", analysisEvent, err)
	}
	// The shared lifecycle keeps database-generated times in their one order.
	lifecycle := analysisEvent.Task
	if lifecycle.QueuedAt.IsZero() || lifecycle.StartedAt == nil || lifecycle.FinishedAt == nil ||
		lifecycle.StartedAt.Before(lifecycle.QueuedAt) || lifecycle.FinishedAt.Before(*lifecycle.StartedAt) {
		t.Fatal("analysis lifecycle timestamps are missing or out of order", lifecycle)
	}
	if modelCalls.Load() != 2 {
		t.Fatal("the engine did not execute the recognition call", modelCalls.Load())
	}
	peerCtx, stopPeer := context.WithTimeout(ctx, 250*time.Millisecond)
	defer stopPeer()
	var peerAnalysisEvent map[string]any
	if err := wsjson.Read(peerCtx, otherWS, &peerAnalysisEvent); err == nil {
		t.Fatal("another project member received a private recognition result", peerAnalysisEvent)
	}
	ownerAnalysis := request("GET", "/analysis-tasks/"+analysisIDs[0], owner, nil, 200)
	peerAnalysis := request("GET", "/analysis-tasks/"+analysisIDs[0], other, nil, 200)
	if string(ownerAnalysis["result"]) == "null" || !bytes.Contains(ownerAnalysis["result"], []byte("画像の原文")) ||
		len(ownerAnalysis["captured_sources"]) == 0 || string(peerAnalysis["result"]) != "null" {
		t.Fatal("recognition result was missing or leaked to another member", ownerAnalysis, peerAnalysis)
	}
	var analysisGroup int64
	if err := pool.QueryRow(ctx, `SELECT id FROM work_run WHERE initiated_by=$1 AND kind='analysis' AND project_id=$2 ORDER BY id DESC LIMIT 1`,
		ownerID, project).Scan(&analysisGroup); err != nil {
		t.Fatal(err)
	}
	analysisDetail := "/tasks/" + strconv.FormatInt(analysisGroup, 10) + "?team_id=" + team
	assertAvailable(request("GET", analysisDetail, owner, nil, 200), true)
	assertAvailable(request("GET", analysisDetail, other, nil, 200), false)
	freshAnalysisAPI, err := runtime.API()
	if err != nil {
		t.Fatal(err)
	}
	freshAnalysisAPI.Tasks = withoutResultSources
	analysisReq := httptest.NewRequest("GET", "/api"+analysisDetail, nil)
	analysisReq.Header.Set("Authorization", "Bearer "+owner)
	analysisRecorder := httptest.NewRecorder()
	freshAnalysisAPI.Handler().ServeHTTP(analysisRecorder, analysisReq)
	var analysisExpired map[string]json.RawMessage
	if analysisRecorder.Code != 200 || json.Unmarshal(analysisRecorder.Body.Bytes(), &analysisExpired) != nil {
		t.Fatal("analysis metadata disappeared with its transport", analysisRecorder.Code, analysisRecorder.Body.String())
	}
	assertAvailable(analysisExpired, false)
	var imageOriginal string
	var imageTranslations int
	if err := pool.QueryRow(ctx, `SELECT raw FROM source WHERE page_id=$1`, imageSource).Scan(&imageOriginal); err != nil || imageOriginal != "画像の原文" {
		t.Fatal("recognition changed the saved original", imageOriginal, err)
	}
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM translation WHERE source_id IN (SELECT id FROM source WHERE page_id=$1)`, imageSource).Scan(&imageTranslations); err != nil || imageTranslations != 0 {
		t.Fatal("recognition wrote a formal translation", imageTranslations, err)
	}
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM information_schema.columns WHERE table_schema='app' AND table_name IN ('task','work_run','analysis_run','task_item') AND column_name=ANY($1::text[])`,
		[]string{"file_version_id", "input_json", "arguments", "result_json", "model_request_metadata", "filled_count", "skipped_count", "error", "retain_result"}).Scan(&forbiddenColumns); err != nil || forbiddenColumns != 0 {
		t.Fatal("removed analysis columns remain in the actual database", forbiddenColumns, err)
	}
	var analysisQueue string
	if err := pool.QueryRow(ctx, `SELECT queue FROM river_job WHERE kind=$2 AND args->>'task_id'=$1`, analysisIDs[0], (data.TaskArgs{}).Kind()).Scan(&analysisQueue); err != nil || analysisQueue != data.PrefillQueue {
		t.Fatal("analysis job escaped the engine's shared queue", analysisQueue, err)
	}
	// Page requests keep synchronous HTTP behavior while execution belongs only to the engine.
	singlePrefill := request("POST", "/pages/"+strconv.FormatInt(fileID, 10)+"/prefill", owner, map[string]any{}, 200)
	if string(singlePrefill["status"]) != `"succeeded"` || string(singlePrefill["result"]) == "null" {
		t.Fatal("page prefill did not return engine result", singlePrefill)
	}
	singleAnalysis := request("POST", "/pages/"+strconv.FormatInt(imageSource, 10)+"/analysis", owner, map[string]any{"page_id": strconv.FormatInt(imageSource, 10)}, 200)
	if string(singleAnalysis["status"]) != `"succeeded"` || string(singleAnalysis["result"]) == "null" {
		t.Fatal("page analysis did not return engine result", singleAnalysis)
	}
	// Lose only the engine's Redis connection after paid inference, before receipt commit.
	// The HTTP service uses its own live adapter, so failure cannot masquerade as a cache miss.
	failDelivery.Store(true)
	failed := request("POST", "/pages/"+strconv.FormatInt(fileID, 10)+"/prefill", owner, map[string]any{}, 200)
	if string(failed["status"]) != `"failed"` || string(failed["result"]) != "null" {
		t.Fatal("cache failure left a succeeded receipt", failed)
	}
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM translation WHERE source_id=$1`, sourceID).Scan(&translations); err != nil || translations != 0 {
		t.Fatal("failed publication wrote formal text", translations, err)
	}
	service.CloseStreams()
	if err := wsjson.Read(ctx, ownerWS, &event); err == nil {
		t.Fatal("WebSocket survived stream shutdown")
	}
	t.Log("separate server/engine adapters delivered batch and page results; cache failure rolled success back; saved text unchanged")

}

func derefText(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}

type transportModelContent struct {
	Type     string `json:"type"`
	Text     string `json:"text"`
	ImageURL string `json:"image_url"`
}

// Translation and recognition deliberately have separate wire contracts. An
// optional image alone cannot distinguish them: translation accepts images too.
func transportModelAnswer(content []transportModelContent) ([]byte, error) {
	if len(content) < 1 || len(content) > 2 || content[0].Type != "input_text" ||
		(len(content) == 2 && (content[1].Type != "input_image" || content[1].ImageURL == "")) {
		return nil, errors.New("unexpected synthetic content parts")
	}
	var reference map[string]json.RawMessage
	if err := json.Unmarshal([]byte(content[0].Text), &reference); err != nil {
		return nil, err
	}
	_, recognition := reference["items"]
	_, translation := reference["sources"]
	if recognition == translation {
		return nil, errors.New("requires exactly one recognition or translation reference")
	}
	key, identity := "sources", "id"
	if recognition {
		key, identity = "items", "source_id"
		if len(content) != 2 {
			return nil, errors.New("recognition requires the clean page image")
		}
	}
	var entries []map[string]json.RawMessage
	if err := json.Unmarshal(reference[key], &entries); err != nil || len(entries) != 1 {
		return nil, errors.New("requires one saved entry in the synthetic reference")
	}
	entry := entries[0]
	var id, original string
	var order int64
	if json.Unmarshal(entry[identity], &id) != nil || json.Unmarshal(entry["content"], &original) != nil ||
		json.Unmarshal(entry["order"], &order) != nil || order != 1 || (!recognition && strings.TrimSpace(original) == "") {
		return nil, errors.New("saved entry is missing its identity, original or order")
	}
	if value, err := strconv.ParseInt(id, 10, 64); err != nil || value <= 0 {
		return nil, errors.New("saved entry identity is not a database ID string")
	}
	if recognition {
		if len(entry) != 6 || entry["x"] == nil || entry["y"] == nil || entry["position_type"] == nil {
			return nil, errors.New("recognition requires its six-field entry contract")
		}
		return json.Marshal(map[string]any{"items": []any{map[string]any{
			"source_id": id, "content": "画像の原文", "x": 0.3, "y": 0.2, "position_type": "inside", "order": order,
		}}})
	}
	return json.Marshal(map[string]any{"items": []any{map[string]string{
		"item_key": "1", "source_id": id, "translation": "仅在内存中的译文",
	}}})
}

func TestTransportModelFixtureKeepsTranslationAndRecognitionContractsSeparate(t *testing.T) {
	translation := transportModelContent{Type: "input_text", Text: `{"sources":[{"id":"9007199254740999","content":"保存された原文","order":1}]}`}
	recognition := transportModelContent{Type: "input_text", Text: `{"items":[{"source_id":"9007199254740999","content":"画像の原文","x":null,"y":null,"position_type":null,"order":1}]}`}
	image := transportModelContent{Type: "input_image", ImageURL: "data:image/png;base64,synthetic"}
	for _, tc := range []struct {
		name        string
		content     []transportModelContent
		ok          bool
		recognition bool
	}{
		{"translation", []transportModelContent{translation}, true, false},
		{"translation with image", []transportModelContent{translation, image}, true, false},
		{"recognition", []transportModelContent{recognition, image}, true, true},
		{"recognition without image", []transportModelContent{recognition}, false, true},
		{"mixed references", []transportModelContent{{Type: "input_text", Text: `{"sources":[],"items":[]}`}, image}, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw, err := transportModelAnswer(tc.content)
			if (err == nil) != tc.ok {
				t.Fatal("unexpected protocol acceptance", err)
			}
			if !tc.ok {
				return
			}
			var output struct {
				Items []map[string]json.RawMessage `json:"items"`
			}
			if json.Unmarshal(raw, &output) != nil || len(output.Items) != 1 {
				t.Fatal("invalid synthetic output", string(raw))
			}
			item := output.Items[0]
			if tc.recognition {
				if len(item) != 6 || item["item_key"] != nil || item["translation"] != nil || item["content"] == nil {
					t.Fatal("recognition emitted the translation wire contract", string(raw))
				}
			} else if len(item) != 3 || item["item_key"] == nil || item["translation"] == nil || item["content"] != nil {
				t.Fatal("translation emitted the recognition wire contract", string(raw))
			}
			if string(item["source_id"]) != `"9007199254740999"` {
				t.Fatal("synthetic output changed the stable ID", string(raw))
			}
		})
	}
}
