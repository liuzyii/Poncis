package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"poncis/backend/internal/biz/editing"
	"poncis/backend/internal/biz/iam"
)

type commandRepository struct {
	pair editing.Pair
	page editing.SourcePage
}
type commandWriter struct {
	pair editing.Pair
	page editing.SourcePage
}

func (r *commandRepository) Within(ctx context.Context, _ int64, command func(editing.Writer) error) error {
	w := &commandWriter{pair: r.pair, page: r.page}
	if err := command(w); err != nil {
		return err
	}
	r.pair = w.pair
	r.page = w.page
	return nil
}
func (w *commandWriter) LoadForSource(context.Context, int64, int64) (editing.Pair, error) {
	return w.pair, nil
}
func (w *commandWriter) LoadForTranslation(context.Context, int64) (editing.Pair, error) {
	return w.pair, nil
}
func (w *commandWriter) Store(_ context.Context, value editing.Translation) (editing.Translation, error) {
	if value.ID == 0 {
		value.ID = 2474391558
	}
	value.Version++
	w.pair.Current, w.pair.Exists = value, true
	return value, nil
}

func (w *commandWriter) LoadSource(context.Context, int64) (editing.SourcePage, error) {
	return w.page, nil
}
func (w *commandWriter) StoreSource(_ context.Context, change editing.SourceChange) (editing.Source, error) {
	change.Value.Version++
	w.page.Source = change.Value
	return change.Value, nil
}
func (w *commandWriter) StoreProofreading(ctx context.Context, value editing.Translation) (editing.Translation, error) {
	return w.Store(ctx, value)
}
func (w *commandWriter) HistoryContent(context.Context, int64, int64) (string, error) {
	return "historical text", nil
}

func (r *commandRepository) Source(context.Context, int64) (editing.Source, error) {
	return r.page.Source, nil
}
func (r *commandRepository) Translation(context.Context, int64) (editing.Translation, error) {
	return r.pair.Current, nil
}
func (r *commandRepository) TargetProject(context.Context, int64) (int64, error) {
	return r.pair.TargetProjectID, nil
}
func (r *commandRepository) Translations(context.Context, int64, int64) ([]editing.Translation, error) {
	if !r.pair.Exists {
		return []editing.Translation{}, nil
	}
	return []editing.Translation{r.pair.Current}, nil
}
func (r *commandRepository) SourceHistory(context.Context, int64) ([]editing.SourceRevision, error) {
	return []editing.SourceRevision{}, nil
}
func (r *commandRepository) TranslationHistory(context.Context, int64) ([]editing.TranslationRevision, error) {
	return []editing.TranslationRevision{}, nil
}

func TestTranslationRoutesPreserveJSONAndServerAttribution(t *testing.T) {
	gin.SetMode(gin.ReleaseMode)
	const source int64 = 2440836320
	const target int64 = 2491169177
	const account int64 = 2524724415
	repo := &commandRepository{pair: editing.Pair{Source: editing.SourceState{ID: source, ProjectID: int64(4106060478), TextVersion: 1, CurrentVersion: true}, TargetID: target, TargetProjectID: int64(4106060478)}}
	service, err := editing.NewService(repo)
	if err != nil {
		t.Fatal(err)
	}
	a := &API{Dependencies: Dependencies{Editing: service}}
	router := gin.New()
	group := router.Group("/api", func(c *gin.Context) { c.Set("actor", iam.Account{ID: account}); c.Next() })
	a.registerEditing(group)
	request := func(method string, path string, body string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		recorder := httptest.NewRecorder()
		router.ServeHTTP(recorder, req)
		return recorder
	}
	for _, bad := range []string{`{"target_id":"` + strconv.FormatInt(target, 10) + `"}`, `{"target_id":"` + strconv.FormatInt(target, 10) + `","content":null}`, `{"target_id":"` + strconv.FormatInt(target, 10) + `","content":"text","expected_version":-1}`, `{"target_id":"` + strconv.FormatInt(target, 10) + `","content":"text","contributor_id":"forged"}`} {
		if response := request(http.MethodPut, "/api/sources/"+strconv.FormatInt(source, 10)+"/translation", bad); response.Code != 400 {
			t.Fatalf("bad request returned %d: %s", response.Code, response.Body.String())
		}
	}
	response := request(http.MethodPut, "/api/sources/"+strconv.FormatInt(source, 10)+"/translation", `{"target_id":"`+strconv.FormatInt(target, 10)+`","content":"原译文"}`)
	if response.Code != 200 {
		t.Fatalf("create returned %d: %s", response.Code, response.Body.String())
	}
	var created map[string]any
	if err := json.Unmarshal(response.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{"id", "source_id", "target_id", "contributor_id", "content", "selected", "selector_id", "selected_at", "source_text_version", "version", "updated_by", "created_at", "updated_at"} {
		if _, ok := created[field]; !ok {
			t.Fatalf("missing existing JSON field %s", field)
		}
	}
	if created["content"] != "原译文" || created["contributor_id"] != strconv.FormatInt(account, 10) || created["updated_by"] != strconv.FormatInt(account, 10) || created["selector_id"] != nil || created["created_at"] != nil {
		t.Fatal("attribution/null metadata changed")
	}
	response = request(http.MethodPatch, "/api/translations/"+created["id"].(string), `{"content":"","expected_version":0}`)
	if response.Code != 200 {
		t.Fatalf("clear returned %d: %s", response.Code, response.Body.String())
	}
	if repo.pair.Current.Content != "" || repo.pair.Current.Version != 2 {
		t.Fatal("clear failed or went through a different save path")
	}
	response = request(http.MethodPatch, "/api/translations/"+created["id"].(string), `{"content":"日本語","expected_version":1}`)
	if response.Code != 200 || repo.pair.Current.Content != "日本語" || repo.pair.Current.Version != 3 {
		t.Fatalf("stale human version blocked a save or changed its text: %d %s", response.Code, response.Body.String())
	}
}
