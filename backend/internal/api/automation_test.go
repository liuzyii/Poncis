package api

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"poncis/backend/internal/biz/automation"
	"poncis/backend/internal/biz/editing"
	"poncis/backend/internal/biz/iam"
)

type automationAccessFixture struct {
	permissions []string
	resolves    int
	reads       int
	resource    iam.Resource
}

func (f *automationAccessFixture) Resolve(_ context.Context, value iam.Resource) (iam.Scope, error) {
	f.resolves++
	f.resource = value
	return iam.Scope{Kind: "project", ID: 2458445621}, nil
}

func (f *automationAccessFixture) Grants(context.Context, int64, iam.Scope) (iam.GrantSnapshot, error) {
	f.reads++
	return iam.GrantSnapshot{Direct: iam.Grant{Exists: true, Active: true, Permissions: f.permissions}, Team: iam.Grant{Exists: true, Active: true}}, nil
}

type automationReadFixture struct {
	automation.Repository
	initialPage bool
}

func (f *automationReadFixture) Task(context.Context, int64) (automation.PrefillTask, error) {
	return automation.PrefillTask{ID: 4098394220, ProjectID: 2458445621, Status: "queued", Input: automation.Input{AssetID: 3395841544, InitialPage: f.initialPage}}, nil
}
func (*automationReadFixture) Analysis(context.Context, int64) (automation.AnalysisTask, error) {
	return automation.AnalysisTask{ID: 3156543011, ProjectID: 2458445621, Status: "queued", Snapshot: automation.AnalysisSnapshot{AssetID: 3395841544}}, nil
}

func TestAutomationEntryUsesOneActualScopeAndCapabilitySnapshot(t *testing.T) {
	gin.SetMode(gin.ReleaseMode)
	service, err := automation.NewService(&automationReadFixture{}, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	rows := []struct {
		method      string
		path        string
		permissions []string
	}{
		{"POST", "/files/:id/analysis", []string{iam.Prefill, iam.ReadFile, iam.EditSource}},
		{"POST", "/projects/:id/analysis", []string{iam.Prefill, iam.ReadFile, iam.EditSource}},
		{"POST", "/files/:id/prefill", []string{iam.Prefill, iam.ReadFile, iam.EditTranslation}},
		{"POST", "/projects/:id/prefill", []string{iam.Prefill, iam.ReadFile, iam.EditTranslation}},
		{"POST", "/projects/:id/extract-terms", []string{iam.ManageProject, iam.ReadFile}},
		{"POST", "/projects/:id/extracted-terms/apply", []string{iam.ManageProject, iam.ReadFile}},
		{"GET", "/analysis-tasks/:id", []string{iam.ReadFile}},
		{"GET", "/prefill-tasks/:id", []string{iam.ReadFile}},
		{"POST", "/analysis-tasks/:id/cancel", []string{iam.Prefill}},
		{"POST", "/analysis-tasks/:id/retry", []string{iam.Prefill, iam.ReadFile, iam.EditSource}},
		{"POST", "/analysis-tasks/:id/apply", []string{iam.ReadFile, iam.EditSource}},
		{"POST", "/prefill-tasks/:id/cancel", []string{iam.Prefill}},
		{"POST", "/prefill-tasks/:id/retry", []string{iam.Prefill, iam.ReadFile, iam.EditTranslation}},
		{"POST", "/prefill-tasks/:id/apply", []string{iam.ReadFile, iam.EditTranslation}},
	}
	for _, row := range rows {
		t.Run(row.method+row.path, func(t *testing.T) {
			fixture := &automationAccessFixture{permissions: row.permissions}
			access, err := iam.NewAccessService(fixture)
			if err != nil {
				t.Fatal(err)
			}
			a := &API{Dependencies: Dependencies{Access: access, Automation: service}}
			router := gin.New()
			router.Handle(row.method, "/api"+row.path, func(c *gin.Context) {
				c.Set("actor", iam.Account{ID: 410349263})
				handled, err := a.authorizeAutomation(c)
				if !handled {
					t.Fatal("unhandled automation route")
				}
				if err != nil {
					a.fail(c, err)
					return
				}
				switch {
				case strings.HasPrefix(row.path, "/analysis-tasks/"):
					value, _ := c.Get("automationAnalysis")
					task, ok := value.(automation.AnalysisTask)
					if !ok || task.ID != 3156543011 || task.ProjectID != 2458445621 {
						t.Fatal("resolved analysis task missing from handler context", value)
					}
				case strings.HasPrefix(row.path, "/prefill-tasks/"):
					value, _ := c.Get("automationPrefill")
					task, ok := value.(automation.PrefillTask)
					if !ok || task.ID != 4098394220 || task.ProjectID != 2458445621 {
						t.Fatal("resolved prefill task missing from handler context", value)
					}
				default:
					value, _ := c.Get("automationEntry")
					entry, ok := value.(automationEntry)
					if !ok || entry.ProjectID != 2458445621 || entry.Admission.Actor.ID != 410349263 {
						t.Fatal("invented request scope", entry)
					}
					if strings.HasPrefix(row.path, "/files/") {
						if entry.FileID == nil || *entry.FileID != 1873661890 {
							t.Fatal("file admission lost its requested page", entry)
						}
					} else if entry.FileID != nil {
						t.Fatal("project admission invented a page restriction", entry)
					}
				}
				c.Status(204)
			})
			call := func() *httptest.ResponseRecorder {
				out := httptest.NewRecorder()
				id := int64(1873661890)
				if strings.HasPrefix(row.path, "/projects/") {
					id = 2458445621
				}
				router.ServeHTTP(out, httptest.NewRequest(row.method, "/api"+strings.ReplaceAll(row.path, ":id", strconv.FormatInt(id, 10)), nil))
				return out
			}
			out := call()
			if out.Code != 204 || fixture.resolves != 1 || fixture.reads != 1 {
				t.Fatal("authorization was duplicated or failed", out.Code, fixture)
			}
			if strings.Contains(row.path, "-tasks/") && fixture.resource.ID != 2458445621 {
				t.Fatal("task ID used as project", fixture.resource)
			}
			fixture.permissions = nil
			out = call()
			if out.Code != 403 || fixture.reads != 2 {
				t.Fatal("new request missed revoked permission", out.Code, fixture)
			}
			if strings.HasSuffix(row.path, "/analysis") || strings.HasSuffix(row.path, "/prefill") || strings.HasSuffix(row.path, "/extract-terms") {
				fixture.permissions = []string{iam.Prefill, iam.ManageProject}
				if out = call(); out.Code != 403 {
					t.Fatal("model admission without original read permission", out.Code)
				}
			}
			if strings.HasSuffix(row.path, "/retry") {
				for _, permissions := range [][]string{{iam.Prefill, iam.ReadFile}, {iam.Prefill, iam.EditSource, iam.EditTranslation}} {
					fixture.permissions = permissions
					before := fixture.reads
					if out = call(); out.Code != 403 || fixture.reads != before+1 {
						t.Fatal("retry admitted after write/read authority was revoked, or reread roles", out.Code, fixture)
					}
				}
			}
		})
	}
}

func TestPrefillRetryRequiresOriginalWriteForInitialPages(t *testing.T) {
	for _, initial := range []bool{false, true} {
		t.Run(strconv.FormatBool(initial), func(t *testing.T) {
			fixture := &automationAccessFixture{permissions: []string{iam.Prefill, iam.ReadFile, iam.EditTranslation}}
			access, _ := iam.NewAccessService(fixture)
			service, err := automation.NewService(&automationReadFixture{initialPage: initial}, nil, nil, nil)
			if err != nil {
				t.Fatal(err)
			}
			a := &API{Dependencies: Dependencies{Access: access, Automation: service}}
			gin.SetMode(gin.ReleaseMode)
			router := gin.New()
			router.POST("/api/prefill-tasks/:id/retry", func(c *gin.Context) {
				c.Set("actor", iam.Account{ID: 410349263})
				if _, err := a.authorizeAutomation(c); err != nil {
					a.fail(c, err)
					return
				}
				c.Status(204)
			})
			call := func() *httptest.ResponseRecorder {
				response := httptest.NewRecorder()
				router.ServeHTTP(response, httptest.NewRequest("POST", "/api/prefill-tasks/4098394220/retry", nil))
				return response
			}
			wantStatus := 204
			if initial {
				wantStatus = 403
			}
			if response := call(); response.Code != wantStatus || fixture.reads != 1 {
				t.Fatal("initial task retried without original-write capability, or existing-source task required it", response.Code, fixture)
			}
			if initial {
				fixture.permissions = append(fixture.permissions, iam.EditSource)
				if response := call(); response.Code != 204 || fixture.reads != 2 {
					t.Fatal("fully authorized initial-page retry rejected", response.Code, fixture)
				}
			}
		})
	}
}

func TestAutomationPublicTaskDTOExposesReviewResultAndExcludesPrivateMetadata(t *testing.T) {
	result := automation.ModelResult{Items: []automation.Item{{ItemKey: "review-output"}}}
	analysis := automation.AnalysisTask{ID: int64(3826002220), Arguments: automation.AnalyzeArguments{SourceSetVersion: 7}, Snapshot: automation.AnalysisSnapshot{AssetID: int64(256117861)}, Result: &result}
	prefill := automation.PrefillTask{ID: int64(4111221743), Input: automation.Input{AssetID: int64(256117861), SourceSetVersion: 7}, Result: &result}
	for _, value := range []any{analysisDTO(analysis), prefillDTO(prefill)} {
		raw, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(raw), "private-") || strings.Contains(string(raw), "model_request") || strings.Contains(string(raw), "snapshot") {
			t.Fatal("private inference state leaked", string(raw))
		}
		var fields map[string]json.RawMessage
		if err := json.Unmarshal(raw, &fields); err != nil {
			t.Fatal(err)
		}
		for _, private := range []string{"input", "metadata"} {
			if _, exists := fields[private]; exists {
				t.Fatal("private inference field leaked", private, string(raw))
			}
		}
		for _, public := range []string{"result", "captured_sources", "applied_items", "source_set_version"} {
			if _, exists := fields[public]; !exists {
				t.Fatal("missing review field", public, string(raw))
			}
		}
		if string(fields["source_set_version"]) != "7" {
			t.Fatal("task did not expose its captured page revision as a top-level integer", string(raw))
		}
	}
}

func TestPrefillReviewDTOKeepsStringIDsAndCapturedTranslationBaseline(t *testing.T) {
	const sourceID = int64(9007199254740993)
	value := prefillDTO(automation.PrefillTask{
		Input:   automation.Input{Sources: []automation.SourceInput{{Source: editing.Source{ID: sourceID, Version: 4, TextVersion: 3}, Current: &automation.CurrentText{ID: sourceID + 2, Version: 8, Content: "当前译文", Selected: true}}}},
		Applied: map[string]int64{"item": sourceID},
	})
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	for _, expected := range []string{`"item":"9007199254740993"`, `"9007199254740993":{"id":"9007199254740995","version":8,"content":"当前译文","selected":true}`, `"captured_sources":[{"id":"9007199254740993"`} {
		if !strings.Contains(string(raw), expected) {
			t.Fatal("review lost captured baseline or ID precision", expected, string(raw))
		}
	}
}

func TestReviewedTaskRequestRequiresExplicitItemsButAllowsDiscardingAll(t *testing.T) {
	for _, row := range []struct {
		body  string
		valid bool
	}{
		{`{}`, false}, {`{"result":null}`, false}, {`{"result":{}}`, false}, {`{"result":{"items":null}}`, false},
		{`{"result":{"items":[]}}`, true}, {`{"result":{"items":[],"unknown":true}}`, false},
	} {
		ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
		ctx.Request = httptest.NewRequest("POST", "/apply", strings.NewReader(row.body))
		ctx.Request.Header.Set("Content-Type", "application/json")
		_, err := reviewedTaskResult(ctx)
		if (err == nil) != row.valid {
			t.Fatal("explicit reviewed result contract", row.body, err)
		}
	}
}
