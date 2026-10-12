package api

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"poncis/backend/internal/biz/automation"
	"poncis/backend/internal/biz/editing"
	"poncis/backend/internal/biz/iam"
)

type checkHTTPReader struct {
	calls int
	empty bool
}

func (r *checkHTTPReader) CheckSnapshot(_ context.Context, in automation.CheckRequest) (automation.CheckSnapshot, error) {
	r.calls++
	active := int64(2)
	lines := []automation.CheckLine{{SourceID: 4, SourceTextVersion: 1, Source: "天気がいい", TranslationID: 5, TranslationVersion: 7, TranslationSourceTextVersion: 1, Target: "天气睛朗"}}
	if r.empty {
		lines = nil
	}
	return automation.CheckSnapshot{Page: editing.PageState{FileState: editing.FileState{File: editing.File{ID: 1, ProjectID: 9, Kind: "image", ActiveVersionID: &active}}, Version: editing.FileVersion{ID: 2, FileID: 1}}, LanguagePair: automation.LanguagePair{ProjectID: 9, Source: "ja", Target: "zh-CN"}, Lines: lines, TermBaseID: 6, TermBaseVersion: 8}, nil
}

type checkHTTPModel struct {
	calls int
	input automation.TextCheckInput
}

func (m *checkHTTPModel) CheckText(_ context.Context, in automation.TextCheckInput) ([]automation.TextCheckFinding, automation.ModelMetadata, error) {
	m.calls++
	m.input = in
	return []automation.TextCheckFinding{{SourceID: 4, Kind: "typo", Before: "睛朗", After: "晴朗", Reason: "错别字"}}, automation.ModelMetadata{RequestID: "private metadata"}, nil
}

func TestTextCheckHTTPAuthorizationAndProjection(t *testing.T) {
	gin.SetMode(gin.ReleaseMode)
	reader, model := &checkHTTPReader{}, &checkHTTPModel{}
	service, err := automation.NewCheckService(reader, model)
	if err != nil {
		t.Fatal(err)
	}
	grants := &automationAccessFixture{permissions: []string{iam.ReadFile, iam.EditTranslation}}
	access, err := iam.NewAccessService(grants)
	if err != nil {
		t.Fatal(err)
	}
	a := &API{Dependencies: Dependencies{Access: access, TextChecks: service}}
	router := gin.New()
	g := router.Group("/api", func(c *gin.Context) { c.Set("actor", iam.Account{ID: 7}); c.Next() }, a.authorize())
	a.registerTextChecks(g)
	request := func(body string) *httptest.ResponseRecorder {
		out := httptest.NewRecorder()
		req := httptest.NewRequest("POST", "/api/files/1/check-text", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		router.ServeHTTP(out, req)
		return out
	}
	good := `{"file_version_id":"2","target_id":"3"}`
	out := request(good)
	var wire map[string]any
	if err := json.Unmarshal(out.Body.Bytes(), &wire); err != nil {
		t.Fatal(err)
	}
	if out.Code != 200 || grants.reads != 1 || grants.resolves != 1 || reader.calls != 1 || model.calls != 1 || wire["file_id"] != "1" || wire["term_base_id"] != "6" || strings.Contains(out.Body.String(), "private metadata") {
		t.Fatal("bad authorization/projection", out.Code, out.Body.String(), grants)
	}
	for _, permissions := range [][]string{{iam.ReadFile}, {iam.EditTranslation}, nil} {
		grants.permissions = permissions
		if out := request(good); out.Code != 403 {
			t.Fatal("read or edit alone reached inference", out.Code, out.Body.String())
		}
	}
	if reader.calls != 1 || model.calls != 1 {
		t.Fatal("forbidden request read text/called model")
	}
	grants.permissions = []string{iam.ReadFile, iam.EditTranslation}
	for _, body := range []string{`{}`, `{"file_version_id":"0","target_id":"3"}`, `{"file_version_id":2,"target_id":"3"}`, `{"file_version_id":"2","target_id":"9223372036854775808"}`, `{"file_version_id":"2","target_id":"3","sources":[]}`, `{"file_version_id":"2","target_id":"3","project_id":"9"}`, `{"file_version_id":"2","target_id":"3","scope":"project"}`, good + `{}`} {
		if out := request(body); out.Code != 400 {
			t.Fatal("invalid input admitted", body, out.Code, out.Body.String())
		}
	}
	out = request(`{"file_version_id":"2","target_id":"3","drafts":[{"source_id":"4","source":"今日は快晴","target":"今天天气睛朗"}]}`)
	if out.Code != 200 || len(model.input.Lines) != 1 || model.input.Lines[0].Source != "今日は快晴" || model.input.Lines[0].Target != "今天天气睛朗" || !strings.Contains(out.Body.String(), `"source":"天気がいい"`) || !strings.Contains(out.Body.String(), `"target":"天气睛朗"`) || !strings.Contains(out.Body.String(), `"checked_source":"今日は快晴"`) || !strings.Contains(out.Body.String(), `"checked_target":"今天天气睛朗"`) {
		t.Fatal("draft overrides lost the saved baseline", out.Code, out.Body.String(), model.input)
	}
	for _, body := range []string{
		`{"file_version_id":"2","target_id":"3","drafts":[{"source_id":"99","target":"陌生页面"}]}`,
		`{"file_version_id":"2","target_id":"3","drafts":[{"source_id":"4"}]}`,
		`{"file_version_id":"2","target_id":"3","drafts":[{"source_id":"4","target":"甲"},{"source_id":"4","target":"乙"}]}`,
		`{"file_version_id":"2","target_id":"3","drafts":[{"source_id":4,"target":"甲"}]}`,
	} {
		if response := request(body); response.Code != 400 {
			t.Fatal("invalid draft admitted", response.Code, response.Body.String())
		}
	}
	paidCalls := model.calls
	reader.empty = true
	out = request(good)
	if out.Code != 200 || !strings.Contains(out.Body.String(), `"lines":[]`) || !strings.Contains(out.Body.String(), `"findings":[]`) || model.calls != paidCalls {
		t.Fatal("empty page paid or has null collections", out.Code, out.Body.String())
	}
}
