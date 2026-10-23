//go:build api && experiment

package api_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
	"poncis/backend/internal/biz/automation"
	"poncis/backend/internal/biz/editing"
	testkit "poncis/backend/test"
)

type analysisExperimentCase struct {
	StartedAt             string                   `json:"started_at"`
	FixturePage           string                   `json:"fixture_page"`
	Case                  string                   `json:"case"`
	ProjectID             string                   `json:"project_id,omitempty"`
	PageID                string                   `json:"page_id,omitempty"`
	TaskID                string                   `json:"task_id,omitempty"`
	Status                string                   `json:"status,omitempty"`
	ExecutionState        string                   `json:"execution_state"`
	Executed              bool                     `json:"executed"`
	LatencyMS             int64                    `json:"latency_ms"`
	Fixture               []pageSource             `json:"fixture"`
	Before                []pageSource             `json:"before"`
	Captured              []pageSource             `json:"captured"`
	Result                []originalItem           `json:"result"`
	ResultPresent         bool                     `json:"result_present"`
	Saved                 []pageSource             `json:"saved,omitempty"`
	FixtureIDs            map[string]string        `json:"fixture_source_by_clone_id,omitempty"`
	DerivedNonblank       []string                 `json:"derived_nonblank_source_ids,omitempty"`
	DerivedKind           string                   `json:"derived_nonblank_kind,omitempty"`
	ScenarioCoverage      analysisScenarioCoverage `json:"scenario_coverage"`
	NewCount              int                      `json:"new_count"`
	ExistingOrdersShifted int                      `json:"existing_orders_shifted"`
	CInsertionTriggered   bool                     `json:"c_insertion_triggered"`
	StructurePass         bool                     `json:"structure_pass"`
	SavePass              bool                     `json:"save_pass"`
	ContractPass          bool                     `json:"contract_pass"`
	QualityPass           bool                     `json:"quality_pass"`
	QualityEvaluated      bool                     `json:"quality_evaluated"`
	RequiredBlocks        int                      `json:"required_blocks"`
	MatchedBlocks         int                      `json:"matched_blocks"`
	TextBindingPass       bool                     `json:"text_binding_pass"`
	OrderPass             bool                     `json:"order_pass"`
	OrderEvaluated        bool                     `json:"order_evaluated"`
	Passed                bool                     `json:"passed"`
	Errors                []string                 `json:"errors"`
	QualityErrors         []string                 `json:"quality_errors"`
	CleanupErrors         []string                 `json:"cleanup_errors,omitempty"`
	FixtureUnchanged      *bool                    `json:"fixture_unchanged"`
}

type analysisScenarioCoverage struct {
	Evaluated bool     `json:"evaluated"`
	Passed    bool     `json:"passed"`
	Errors    []string `json:"errors"`
}

type analysisExperimentCounts struct {
	Planned             *int     `json:"planned"`
	Executed            int      `json:"executed"`
	Qualified           int      `json:"qualified"`
	QualityEvaluated    int      `json:"quality_evaluated"`
	ContractQualified   int      `json:"contract_qualified"`
	ContractSuccessRate *float64 `json:"contract_success_rate"`
	PlanKnown           bool     `json:"plan_known"`
}

func experimentCounts(cases []*analysisExperimentCase, planKnown bool) analysisExperimentCounts {
	counts := analysisExperimentCounts{PlanKnown: planKnown}
	if planKnown {
		counts.Planned = new(len(cases))
	}
	for _, entry := range cases {
		if entry.Executed {
			counts.Executed++
		}
		if entry.QualityEvaluated {
			counts.QualityEvaluated++
		}
		if entry.Executed && entry.ExecutionState == "completed" && entry.QualityEvaluated && entry.Passed {
			counts.Qualified++
		}
		if entry.Executed && entry.ExecutionState == "completed" && entry.ContractPass {
			counts.ContractQualified++
		}
	}
	if planKnown && len(cases) > 0 {
		counts.ContractSuccessRate = new(float64(counts.ContractQualified) / float64(len(cases)))
	}
	return counts
}

func experimentScenarios(value string) ([]string, error) {
	scenarios := strings.FieldsFunc(value, func(r rune) bool { return r == ',' || unicode.IsSpace(r) })
	if len(scenarios) == 0 {
		return []string{"a_empty", "b_blank_anchors", "c_missing_middle"}, nil
	}
	seen := map[string]bool{}
	for _, scenario := range scenarios {
		if (scenario != "a_empty" && scenario != "b_blank_anchors" && scenario != "c_missing_middle") || seen[scenario] {
			return nil, fmt.Errorf("experiment scenarios must be distinct a_empty, b_blank_anchors or c_missing_middle values")
		}
		seen[scenario] = true
	}
	return scenarios, nil
}

const analysisContractSentinel = "[自动化合规测试：此原文必须保留]"

const analysisQualityBoundary = "The primary metric is contract_qualified/planned (contract_success_rate); OCR quality and scenario_coverage are independent diagnostics and do not fail this compliance experiment. Contract acceptance checks the delivered structure, existing identities/positions/relative chain, and ordinary-save protection; it does not prove that all image text or intended insertion gaps were recovered. passed/qualified require evaluated quality as well as contract acceptance. Gold covers reviewed existing text blocks only; extra unlabelled logos, page numbers and newly discovered text need separate human review. Matching uses NFKC, removes Unicode whitespace, and equates FULLWIDTH TILDE (U+FF5E, ～) with WAVE DASH (U+301C, 〜); other punctuation is not removed. order_evaluated is false for empty-page discovery or fewer than two matched blocks. The c case derives one nonblank clone from available gold or an explicit contract-test sentinel; fixture pages are never changed. quality_evaluated=false means OCR quality was not assessed. A running/setting_up report is unfinished; legacy reports without an explicit plan have planned=null and contract_success_rate=null. This small regression set is not a population success-rate estimate."

// This opt-in experiment submits paid recognition jobs to the local development
// service. It never edits a fixture page. Uploaded copies remain in archived
// test projects under the same cleanup contract as the ordinary API journeys.
func TestAPIAnalysisExperiment(t *testing.T) {
	contractOnly := os.Getenv("ANALYSIS_EXPERIMENT_CONTRACT_ONLY") == "1"
	scenarios, err := experimentScenarios(os.Getenv("ANALYSIS_EXPERIMENT_SCENARIOS"))
	if err != nil {
		t.Fatal(err)
	}
	reportPath := os.Getenv("ANALYSIS_EXPERIMENT_REPORT")
	if reportPath == "" {
		t.Fatal("ANALYSIS_EXPERIMENT_REPORT must name a private local report file")
	}
	goldPath := os.Getenv("ANALYSIS_EXPERIMENT_GOLD")
	if goldPath == "" {
		goldPath = filepath.Join("testdata", "analysis_quality.json")
	}
	pages := strings.FieldsFunc(os.Getenv("ANALYSIS_EXPERIMENT_PAGES"), func(r rune) bool { return r == ',' || unicode.IsSpace(r) })
	if len(pages) == 0 {
		pages = []string{"1894", "2395", "2899"}
	}
	seen := map[string]bool{}
	for _, page := range pages {
		id, err := strconv.ParseInt(page, 10, 64)
		if err != nil || id <= 0 || strconv.FormatInt(id, 10) != page || seen[page] {
			t.Fatal("experiment pages must be distinct positive decimal IDs")
		}
		seen[page] = true
	}
	var report struct {
		analysisExperimentCounts
		StartedAt     string                    `json:"started_at"`
		FinishedAt    string                    `json:"finished_at,omitempty"`
		Revision      string                    `json:"revision"`
		Version       string                    `json:"version"`
		Boundary      string                    `json:"quality_boundary"`
		PrimaryMetric string                    `json:"primary_metric"`
		ContractOnly  bool                      `json:"contract_only"`
		Cases         []*analysisExperimentCase `json:"cases"`
	}
	report.StartedAt = time.Now().UTC().Format(time.RFC3339)
	report.Boundary = analysisQualityBoundary
	report.PrimaryMetric = "contract_success_rate"
	report.ContractOnly = contractOnly
	planned := map[string][]*analysisExperimentCase{}
	for _, page := range pages {
		for _, scenario := range scenarios {
			entry := &analysisExperimentCase{FixturePage: page, Case: scenario, ExecutionState: "not_executed", Errors: []string{}}
			report.Cases = append(report.Cases, entry)
			planned[page] = append(planned[page], entry)
		}
	}
	flush := func() {
		report.analysisExperimentCounts = experimentCounts(report.Cases, true)
		data, err := json.MarshalIndent(report, "", "  ")
		if err == nil {
			err = os.MkdirAll(filepath.Dir(reportPath), 0700)
		}
		if err == nil {
			err = os.WriteFile(reportPath, append(data, '\n'), 0600)
		}
		if err != nil {
			t.Error("could not write experiment report")
		}
	}
	// Freeze the complete denominator before authentication, reads, or uploads.
	flush()
	defer func() { report.FinishedAt = time.Now().UTC().Format(time.RFC3339); flush() }()
	t.Cleanup(func() {
		if t.Failed() {
			for _, entry := range report.Cases {
				if !entry.Executed && entry.ExecutionState == "not_executed" {
					entry.ExecutionState = "setup_failed"
					entry.Errors = append(entry.Errors, "experiment setup failed before this case could execute")
				}
			}
		}
		flush()
	})
	var gold map[string]map[string]string
	goldData, goldErr := os.ReadFile(goldPath)
	if goldErr == nil {
		goldErr = json.Unmarshal(goldData, &gold)
	}
	if !contractOnly {
		if goldErr != nil {
			t.Fatal("cannot read the reviewed original-text gold file")
		}
		for _, page := range pages {
			if len(gold[page]) == 0 {
				t.Fatalf("no reviewed gold for fixture page %s", page)
			}
		}
	}
	client := testkit.Session(t)
	identity := client.Map(t, http.MethodGet, "/healthz", nil, http.StatusOK)
	report.Revision, _ = identity["revision"].(string)
	report.Version, _ = identity["version"].(string)
	for _, fixturePage := range pages {
		t.Run(fixturePage, func(t *testing.T) {
			t.Cleanup(func() {
				if t.Failed() {
					for _, entry := range planned[fixturePage] {
						if !entry.Executed && entry.ExecutionState == "not_executed" {
							entry.ExecutionState = "setup_failed"
							entry.Errors = append(entry.Errors, "fixture setup failed before this case could execute")
						}
					}
				}
				flush()
			})
			fixture := readEditingPage(t, client, fixturePage)
			for _, source := range fixture {
				if !contractOnly && normalizeAnalysisText(gold[fixturePage][source.ID]) == "" {
					t.Fatalf("gold is missing reviewed text for fixture source %s", source.ID)
				}
			}
			for _, scenario := range scenarios {
				if scenario == "c_missing_middle" && len(fixture) < 3 {
					t.Fatal("the missing-middle case requires at least three existing fixture markers")
				}
				if scenario == "b_blank_anchors" && len(fixture) == 0 {
					t.Fatal("the blank-anchor case requires existing fixture markers")
				}
			}
			image := experimentFixtureImage(t, client, fixturePage)
			w := newWorkspace(t, client)
			assetID := experimentUpload(t, client, w.projectID, image)
			t.Cleanup(func() {
				var unchanged *bool
				defer func() {
					for _, entry := range planned[fixturePage] {
						entry.FixtureUnchanged = unchanged
						if unchanged == nil || !*unchanged {
							entry.ContractPass, entry.Passed = false, false
							entry.Errors = append(entry.Errors, "original fixture could not be verified unchanged after the experiment")
						}
					}
					flush()
				}()
				unchanged = new(reflect.DeepEqual(readEditingPage(t, client, fixturePage), fixture))
				if !*unchanged {
					t.Error("experiment changed the original fixture page")
				}
			})
			for _, entry := range planned[fixturePage] {
				entry.StartedAt, entry.ProjectID = time.Now().UTC().Format(time.RFC3339), w.projectID
				entry.Fixture, entry.RequiredBlocks = fixture, len(fixture)
				t.Run(entry.Case, func(t *testing.T) {
					deliveryFailed := true
					// This defer runs before test-resource cleanup, including after Fatal.
					defer func() { deliveryFailed = t.Failed() }()
					entry.ExecutionState = "setting_up"
					flush()
					t.Cleanup(func() {
						entry.ContractPass = entry.Executed && entry.ExecutionState == "completed" && entry.StructurePass && entry.SavePass && !deliveryFailed
						entry.Passed = entry.ContractPass && entry.QualityEvaluated && entry.QualityPass
						if t.Failed() && !deliveryFailed {
							entry.CleanupErrors = append(entry.CleanupErrors, "test-resource cleanup failed after delivery checks; see test status")
						}
						if deliveryFailed && len(entry.Errors) == 0 {
							entry.Errors = append(entry.Errors, "setup, API request or ordinary save failed; see test status")
						}
						if entry.ExecutionState == "setting_up" {
							entry.ExecutionState = "setup_failed"
						} else if entry.ExecutionState == "running" {
							entry.ExecutionState = "execution_failed"
						}
						flush()
					})
					experimentAnalysisCase(t, client, w, assetID, fixture, gold[fixturePage], !contractOnly, entry, flush)
				})
			}
		})
	}
}

func experimentFixtureImage(t *testing.T, client *testkit.Client, pageID string) []byte {
	t.Helper()
	var detail struct {
		Page struct {
			AssetID string `json:"asset_id"`
		}
	}
	client.JSON(t, http.MethodGet, "/api/pages/"+pageID, nil, http.StatusOK, &detail)
	if detail.Page.AssetID == "" {
		t.Fatal("fixture page has no asset")
	}
	access := client.Map(t, http.MethodGet, "/api/assets/"+detail.Page.AssetID+"/access", nil, http.StatusOK)
	address, ok := access["url"].(string)
	if !ok {
		t.Fatal("fixture has no readable asset URL")
	}
	response, err := (&http.Client{Timeout: time.Minute}).Get(address)
	if err != nil {
		t.Fatal("fixture image download failed") // Never print signed URLs.
	}
	defer response.Body.Close()
	image, err := io.ReadAll(response.Body)
	if err != nil || response.StatusCode != http.StatusOK || len(image) == 0 {
		t.Fatal("fixture image was not readable")
	}
	return image
}

func experimentUpload(t *testing.T, client *testkit.Client, projectID string, image []byte) string {
	t.Helper()
	name := fmt.Sprintf("analysis-experiment-%d.jpg", time.Now().UnixNano())
	var upload bytes.Buffer
	form := multipart.NewWriter(&upload)
	file, err := form.CreateFormFile("file", name)
	if err != nil {
		t.Fatal("cannot prepare fixture image upload")
	}
	if _, err = file.Write(image); err != nil {
		t.Fatal("cannot copy fixture image")
	}
	if err = form.Close(); err != nil {
		t.Fatal("cannot finish fixture image upload")
	}
	raw := client.Must(t, http.MethodPost, "/api/projects/"+projectID+"/assets", &upload, http.StatusCreated,
		http.Header{"Content-Type": {form.FormDataContentType()}, "Idempotency-Key": {name}})
	var asset struct{ ID string }
	if err = json.Unmarshal(raw, &asset); err != nil || asset.ID == "" {
		t.Fatal("fixture upload returned no asset ID")
	}
	return asset.ID
}

func experimentAnalysisCase(t *testing.T, client *testkit.Client, w workspace, assetID string, fixture []pageSource, gold map[string]string, evaluateQuality bool, report *analysisExperimentCase, progress func()) {
	t.Helper()
	created := client.Map(t, http.MethodPost, "/api/projects/"+w.projectID+"/pages", map[string]any{
		"name": report.Case + ".jpg", "kind": "image",
	}, http.StatusCreated)
	report.PageID = responseID(t, created)
	t.Cleanup(func() {
		groups := client.Map(t, http.MethodGet, testkit.Query("/api/tasks", "team_id", w.teamID, "page_id", report.PageID), nil, http.StatusOK)["items"].([]any)
		client.Must(t, http.MethodDelete, "/api/pages/"+report.PageID, nil, http.StatusNoContent)
		for _, value := range groups {
			client.Must(t, http.MethodDelete, "/api/tasks/"+responseID(t, value.(map[string]any)), nil, http.StatusNoContent)
		}
	})
	client.Must(t, http.MethodPut, "/api/pages/"+report.PageID+"/asset", map[string]any{"asset_id": assetID}, http.StatusOK)
	report.FixtureIDs = map[string]string{}
	if report.Case != "a_empty" {
		var edits []entryEdit
		for index, source := range fixture {
			if report.Case == "c_missing_middle" && index%3 == 1 {
				continue
			}
			raw := source.Raw
			if report.Case == "b_blank_anchors" {
				raw = ""
			} else if report.Case == "c_missing_middle" && len(edits) == 0 && strings.TrimSpace(raw) == "" {
				// The real fixtures have blank originals. Derive one explicit
				// nonblank clone to test preservation without changing a fixture.
				raw, report.DerivedKind = analysisContractSentinel, "contract_sentinel"
				if strings.TrimSpace(gold[source.ID]) != "" {
					raw, report.DerivedKind = gold[source.ID], "reviewed_gold"
				}
				report.DerivedNonblank = append(report.DerivedNonblank, source.ID)
			}
			edit := entryEdit{ClientKey: source.ID, Source: map[string]any{"raw": raw, "order": len(edits) + 1,
				"x": source.X, "y": source.Y, "position_type": source.PositionType}}
			if source.Translation != nil {
				edit.Translation = &textEdit{Content: source.Translation.Content}
			}
			if source.Proof != nil {
				edit.Proof = &textEdit{Content: source.Proof.Content}
			}
			edits = append(edits, edit)
		}
		seed := saveEditing(t, client, w.projectID, pageEdit{PageID: report.PageID, Entries: edits})
		for _, page := range seed.Pages {
			for fixtureID, cloneID := range page.SourceIDs {
				report.FixtureIDs[cloneID] = fixtureID
			}
		}
	}
	report.Before = readEditingPage(t, client, report.PageID)
	if failures := experimentScenarioSetup(fixture, report); len(failures) > 0 {
		report.Errors = append(report.Errors, failures...)
		t.Fatal("cloned case does not meet its scenario prerequisites", failures)
	}
	report.Executed, report.ExecutionState = true, "running"
	progress()
	started := time.Now()
	receipt, err := experimentExtract(t, client, report.PageID)
	report.LatencyMS = time.Since(started).Milliseconds()
	report.TaskID, report.Status, report.Captured = receipt.ID, receipt.Status, receipt.Captured
	if receipt.Result != nil {
		report.ResultPresent = true
		report.Result = receipt.Result.Items
	}
	experimentScenarioCoverage(fixture, report)
	if err != nil {
		report.ExecutionState = "execution_failed"
		report.Errors = append(report.Errors, err.Error())
		t.Error(err)
		return
	}
	report.ExecutionState = "completed"
	structureErrors := experimentStructure(report.Before, receipt)
	if !reflect.DeepEqual(readEditingPage(t, client, report.PageID), report.Before) {
		structureErrors = append(structureErrors, "recognition changed saved data before ordinary saving")
	}
	report.StructurePass = len(structureErrors) == 0
	if evaluateQuality {
		report.QualityErrors = experimentQuality(fixture, gold, report)
	}
	report.Errors = append(report.Errors, structureErrors...)
	if report.StructurePass {
		baseline := map[string]pageSource{}
		for _, source := range report.Before {
			baseline[source.ID] = source
		}
		edits := make([]entryEdit, len(report.Result))
		for index, item := range report.Result {
			patch := map[string]any{"order": item.Order}
			if current, exists := baseline[item.SourceID]; exists {
				if strings.TrimSpace(current.Raw) == "" {
					patch["raw"] = item.Content
				}
				edits[index] = entryEdit{SourceID: item.SourceID, Source: patch}
			} else {
				patch["raw"], patch["x"], patch["y"], patch["position_type"] = item.Content, *item.X, *item.Y, *item.PositionType
				edits[index] = entryEdit{ClientKey: item.ItemKey, Source: patch}
			}
		}
		if len(edits) > 0 {
			saveEditing(t, client, w.projectID, pageEdit{PageID: report.PageID, Entries: edits})
		}
		report.Saved = readEditingPage(t, client, report.PageID)
		saveErrors := experimentSaved(baseline, report.Result, report.Saved)
		report.SavePass = len(saveErrors) == 0
		report.Errors = append(report.Errors, saveErrors...)
	}
	for _, failure := range report.Errors {
		t.Error(failure)
	}
	if len(report.QualityErrors) > 0 {
		t.Logf("OCR quality diagnostic: %d/%d blocks matched; %d quality findings", report.MatchedBlocks, report.RequiredBlocks, len(report.QualityErrors))
	}
}

func experimentScenarioSetup(fixture []pageSource, report *analysisExperimentCase) []string {
	var failures []string
	if report.Case == "a_empty" {
		if len(report.Before) != 0 {
			failures = append(failures, "scenario setup: empty-page case was not empty")
		}
		return failures
	}
	expected := len(fixture)
	if report.Case == "c_missing_middle" {
		for index := range fixture {
			if index%3 == 1 {
				expected--
			}
		}
	}
	if len(report.Before) != expected || len(report.FixtureIDs) != expected {
		failures = append(failures, "scenario setup: seeded identities do not cover the intended existing scope")
	}
	if report.Case == "b_blank_anchors" {
		for _, source := range report.Before {
			if strings.TrimSpace(source.Raw) != "" {
				failures = append(failures, "scenario setup: blank-anchor case contains a nonblank original")
			}
		}
		return failures
	}
	if report.Case == "c_missing_middle" {
		hasNonblank := false
		for _, source := range report.Before {
			hasNonblank = hasNonblank || strings.TrimSpace(source.Raw) != ""
		}
		if !hasNonblank {
			failures = append(failures, "scenario setup: insertion case has no nonblank original to protect")
		}
	}
	return failures
}

func experimentScenarioCoverage(fixture []pageSource, report *analysisExperimentCase) {
	report.NewCount, report.ExistingOrdersShifted, report.CInsertionTriggered = 0, 0, false
	orders := map[string]int{}
	for _, source := range report.Before {
		orders[source.ID] = source.Order
	}
	positions := map[string]int{}
	for _, item := range report.Result {
		if item.SourceID == "" {
			report.NewCount++
		} else if oldOrder, exists := orders[item.SourceID]; exists && oldOrder != item.Order {
			report.ExistingOrdersShifted++
		}
		if fixtureID := report.FixtureIDs[item.SourceID]; fixtureID != "" {
			positions[fixtureID] = item.Order
		}
	}
	report.CInsertionTriggered = report.Case == "c_missing_middle" && report.NewCount > 0 && report.ExistingOrdersShifted > 0
	report.ScenarioCoverage = analysisScenarioCoverage{Evaluated: report.Executed && report.Status == "succeeded" && report.ResultPresent, Errors: []string{}}
	if !report.ScenarioCoverage.Evaluated {
		return
	}
	var failures []string
	if len(report.Result) < len(fixture) {
		failures = append(failures, "coverage: result has fewer entries than known fixture text blocks")
	}
	if report.Case != "c_missing_middle" {
		report.ScenarioCoverage.Passed = len(failures) == 0
		report.ScenarioCoverage.Errors = failures
		return
	}
	previousFixture, previousOrder := -1, 0
	for index, source := range fixture {
		if index%3 == 1 {
			continue
		}
		order := positions[source.ID]
		if order == 0 || order-previousOrder-1 < index-previousFixture-1 {
			failures = append(failures, "coverage: missing insertion space before existing fixture source "+source.ID)
		}
		previousFixture, previousOrder = index, order
	}
	if len(report.Result)-previousOrder < len(fixture)-previousFixture-1 {
		failures = append(failures, "coverage: trailing omitted fixture entries were not restored")
	}
	report.ScenarioCoverage.Passed = len(failures) == 0
	report.ScenarioCoverage.Errors = failures
}

func experimentExtract(t *testing.T, client *testkit.Client, pageID string) (originalReceipt, error) {
	t.Helper()
	var receipt originalReceipt
	status, body := client.Do(t, http.MethodPost, "/api/pages/"+pageID+"/analysis", map[string]any{"page_id": pageID, "mode": "text"})
	if status != http.StatusOK {
		return receipt, fmt.Errorf("analysis submission returned HTTP %d", status)
	}
	if err := json.Unmarshal(body, &receipt); err != nil || receipt.ID == "" {
		return receipt, fmt.Errorf("analysis submission returned an invalid receipt")
	}
	deadline := time.Now().Add(4 * time.Minute)
	for receipt.Status == "queued" || receipt.Status == "running" {
		if time.Now().After(deadline) {
			return receipt, fmt.Errorf("analysis exceeded the four-minute experiment deadline")
		}
		time.Sleep(250 * time.Millisecond)
		status, body = client.Do(t, http.MethodGet, "/api/analysis-tasks/"+receipt.ID, nil)
		if status != http.StatusOK {
			return receipt, fmt.Errorf("analysis result fetch returned HTTP %d", status)
		}
		var current originalReceipt
		if err := json.Unmarshal(body, &current); err != nil {
			return receipt, fmt.Errorf("analysis result receipt could not be decoded")
		}
		receipt = current
	}
	if receipt.Status != "succeeded" || receipt.Result == nil {
		return receipt, fmt.Errorf("analysis did not deliver a result: status=%s", receipt.Status)
	}
	return receipt, nil
}

func experimentStructure(before []pageSource, receipt originalReceipt) []string {
	var failures []string
	if receipt.Status != "succeeded" || receipt.Result == nil {
		return []string{"recognition did not deliver a successful result"}
	}
	if len(receipt.Result.Items) > automation.MaxModelItems {
		failures = append(failures, "recognition exceeded the result item limit")
	}
	if !reflect.DeepEqual(before, receipt.Captured) {
		failures = append(failures, "captured sources differ from the saved baseline")
	}
	known := map[string]pageSource{}
	for _, source := range before {
		known[source.ID] = source
	}
	keys, orders := map[string]bool{}, map[string]int{}
	for index, item := range receipt.Result.Items {
		if item.Order != index+1 || item.ItemKey == "" || keys[item.ItemKey] || strings.TrimSpace(item.Content) == "" || utf8.RuneCountInString(item.Content) > editing.MaxBodyCharacters {
			failures = append(failures, fmt.Sprintf("item %d has blank text, invalid key or non-contiguous order", index+1))
		}
		keys[item.ItemKey] = true
		if item.PositionType == nil || (*item.PositionType != "inside" && *item.PositionType != "outside") {
			failures = append(failures, fmt.Sprintf("item %d has invalid position type", index+1))
		}
		for _, coordinate := range []*float64{item.X, item.Y} {
			if coordinate == nil || math.IsNaN(*coordinate) || math.IsInf(*coordinate, 0) || *coordinate < 0 || *coordinate > 1 || math.Abs(*coordinate*10000-math.Round(*coordinate*10000)) > 1e-7 {
				failures = append(failures, fmt.Sprintf("item %d has missing or non-canonical coordinates", index+1))
			}
		}
		if item.SourceID != "" {
			source, exists := known[item.SourceID]
			if !exists || orders[item.SourceID] != 0 {
				failures = append(failures, "unknown or duplicate existing source "+item.SourceID)
			}
			orders[item.SourceID] = item.Order
			if source.X != nil && !reflect.DeepEqual(source.X, item.X) || source.Y != nil && !reflect.DeepEqual(source.Y, item.Y) || source.PositionType != nil && !reflect.DeepEqual(source.PositionType, item.PositionType) {
				failures = append(failures, "saved marker changed for source "+item.SourceID)
			}
		}
	}
	previous := 0
	for _, source := range before {
		if orders[source.ID] <= previous {
			failures = append(failures, "existing source was omitted or reordered: "+source.ID)
		}
		previous = orders[source.ID]
	}
	return failures
}

func normalizeAnalysisText(text string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) {
			return -1
		}
		// NFKC already turns FULLWIDTH TILDE into ASCII tilde. WAVE DASH
		// can denote the same printed glyph, without making other punctuation optional.
		if r == '\u301c' {
			return '~'
		}
		return r
	}, norm.NFKC.String(text))
}

func experimentQuality(fixture []pageSource, gold map[string]string, report *analysisExperimentCase) []string {
	var failures []string
	report.QualityEvaluated = true
	report.RequiredBlocks, report.MatchedBlocks = len(fixture), 0
	report.TextBindingPass, report.OrderPass, report.OrderEvaluated = len(fixture) > 0, false, false
	// Existing IDs are checked directly, so swapped labels cannot pass by mere
	// bag-of-words coverage. Newly discovered blocks consume distinct matches.
	cloneByFixture := map[string]string{}
	for cloneID, fixtureID := range report.FixtureIDs {
		cloneByFixture[fixtureID] = cloneID
	}
	used := map[int]bool{}
	matchedPositions := make([]int, len(fixture))
	for fixtureIndex, source := range fixture {
		want := normalizeAnalysisText(gold[source.ID])
		matched := -1
		cloneID := cloneByFixture[source.ID]
		for index, item := range report.Result {
			if used[index] || (cloneID != "" && item.SourceID != cloneID) || (cloneID == "" && item.SourceID != "") {
				continue
			}
			if normalizeAnalysisText(item.Content) == want {
				matched = index
				break
			}
		}
		if matched < 0 {
			report.TextBindingPass = false
			failures = append(failures, "text_binding: gold text missing, mismatched or bound to wrong ID: fixture source "+source.ID)
			matchedPositions[fixtureIndex] = -1
			continue
		}
		used[matched] = true
		report.MatchedBlocks++
		matchedPositions[fixtureIndex] = matched
	}
	// First find every text independently. Only then judge sequence, so one
	// misplaced insertion cannot be reported as several later missing originals.
	if report.Case != "a_empty" && report.MatchedBlocks >= 2 {
		report.OrderPass, report.OrderEvaluated = true, true
		previous := -1
		for index, matched := range matchedPositions {
			if matched < 0 {
				continue
			}
			if matched <= previous {
				report.OrderPass = false
				failures = append(failures, "order: matched text violates the original chain order: fixture source "+fixture[index].ID)
			}
			previous = matched
		}
	}
	report.QualityPass = report.TextBindingPass && (!report.OrderEvaluated || report.OrderPass)
	return failures
}

func experimentSaved(baseline map[string]pageSource, result []originalItem, saved []pageSource) []string {
	var failures []string
	if len(saved) != len(result) {
		failures = append(failures, "ordinary saving did not retain every result item")
	}
	seen := map[string]bool{}
	for index, source := range saved {
		if source.Order != index+1 {
			failures = append(failures, "saved reading order is not contiguous")
		}
		if old, exists := baseline[source.ID]; exists {
			seen[source.ID] = true
			if !reflect.DeepEqual(old.Translation, source.Translation) || !reflect.DeepEqual(old.Proof, source.Proof) ||
				!reflect.DeepEqual(old.X, source.X) || !reflect.DeepEqual(old.Y, source.Y) || !reflect.DeepEqual(old.PositionType, source.PositionType) ||
				(strings.TrimSpace(old.Raw) != "" && old.Raw != source.Raw) {
				failures = append(failures, "ordinary saving changed protected existing data: source "+source.ID)
			}
		}
		if index < len(result) {
			item := result[index]
			if (item.SourceID != "" && source.ID != item.SourceID) || strings.TrimSpace(source.Raw) == "" {
				failures = append(failures, "saved text is blank or existing identity moved to the wrong order")
			}
			if old, existed := baseline[source.ID]; existed && strings.TrimSpace(old.Raw) == "" && source.Raw != item.Content {
				failures = append(failures, "saved completion differs from the delivered original text")
			}
			if _, existed := baseline[source.ID]; !existed && (source.Raw != item.Content || !reflect.DeepEqual(source.X, item.X) || !reflect.DeepEqual(source.Y, item.Y) || !reflect.DeepEqual(source.PositionType, item.PositionType)) {
				failures = append(failures, "saved discovery differs from the delivered item")
			}
		}
	}
	if len(seen) != len(baseline) {
		failures = append(failures, "ordinary saving lost existing identities")
	}
	return failures
}

// The evaluator itself must reject impressive-looking but incomplete or
// misbound results; this test runs without a service or provider account.
func TestAnalysisExperimentQualityChecks(t *testing.T) {
	fixture := []pageSource{{ID: "old-a"}, {ID: "old-b"}, {ID: "old-c"}}
	gold := map[string]string{"old-a": "Ａ、", "old-b": "乙", "old-c": "丙"}
	for _, tc := range []struct {
		name   string
		report analysisExperimentCase
		pass   bool
	}{
		{"empty page coverage permits extra discoveries", analysisExperimentCase{Case: "a_empty", Result: []originalItem{{Content: "A、"}, {Content: "乙"}, {Content: "丙"}, {Content: "extra"}}}, true},
		{"missing text is not success", analysisExperimentCase{Case: "a_empty", Result: []originalItem{{Content: "A、"}, {Content: "乙"}}}, false},
		{"punctuation is meaningful", analysisExperimentCase{Case: "a_empty", Result: []originalItem{{Content: "A"}, {Content: "乙"}, {Content: "丙"}}}, false},
		{"blank anchors require correct bindings", analysisExperimentCase{Case: "b_blank_anchors", FixtureIDs: map[string]string{"1": "old-a", "2": "old-b", "3": "old-c"}, Result: []originalItem{{SourceID: "1", Content: "乙"}, {SourceID: "2", Content: "A、"}, {SourceID: "3", Content: "丙"}}}, false},
		{"restored chain", analysisExperimentCase{Case: "c_missing_middle", FixtureIDs: map[string]string{"1": "old-a", "3": "old-c"}, Result: []originalItem{{SourceID: "1", Content: " A、\n"}, {Content: "乙"}, {SourceID: "3", Content: "丙"}}}, true},
		{"appending missing middle is not restoration", analysisExperimentCase{Case: "c_missing_middle", FixtureIDs: map[string]string{"1": "old-a", "3": "old-c"}, Result: []originalItem{{SourceID: "1", Content: "A、"}, {SourceID: "3", Content: "丙"}, {Content: "乙"}}}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			failures := experimentQuality(fixture, gold, &tc.report)
			if (len(failures) == 0) != tc.pass {
				t.Fatal("quality evaluator accepted a missing, misbound or misordered original", failures)
			}
		})
	}
}

func TestAnalysisExperimentQualityMeasurements(t *testing.T) {
	fixture := []pageSource{{ID: "a"}, {ID: "b"}, {ID: "c"}}
	gold := map[string]string{"a": "甲～", "b": "乙", "c": "丙"}
	for _, tc := range []struct {
		name                string
		items               []originalItem
		matched             int
		textPass, orderPass bool
	}{
		{"equivalent printed wave glyph", []originalItem{{SourceID: "1", Content: "甲〜"}, {Content: "乙"}, {SourceID: "3", Content: "丙"}}, 3, true, true},
		{"wrong character remains wrong", []originalItem{{SourceID: "1", Content: "申〜"}, {Content: "乙"}, {SourceID: "3", Content: "丙"}}, 2, false, true},
		{"missing block remains missing", []originalItem{{SourceID: "1", Content: "甲〜"}, {SourceID: "3", Content: "丙"}}, 2, false, true},
		{"other punctuation is not ignored", []originalItem{{SourceID: "1", Content: "甲、"}, {Content: "乙"}, {SourceID: "3", Content: "丙"}}, 2, false, true},
		{"wrong existing ID is not covered by identical text", []originalItem{{SourceID: "9", Content: "甲〜"}, {Content: "乙"}, {SourceID: "3", Content: "丙"}}, 2, false, true},
		{"wrong order does not become missing text", []originalItem{{SourceID: "1", Content: "甲〜"}, {SourceID: "3", Content: "丙"}, {Content: "乙"}}, 3, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			report := analysisExperimentCase{Case: "c_missing_middle", FixtureIDs: map[string]string{"1": "a", "3": "c"}, Result: tc.items}
			failures := experimentQuality(fixture, gold, &report)
			if report.RequiredBlocks != 3 || report.MatchedBlocks != tc.matched || report.TextBindingPass != tc.textPass || report.OrderPass != tc.orderPass || report.QualityPass != (tc.textPass && tc.orderPass) {
				t.Fatal("quality metrics conflated missing text with wrong order", report, failures)
			}
			if !tc.orderPass && (len(failures) != 1 || !strings.HasPrefix(failures[0], "order:")) {
				t.Fatal("one misordered insertion caused cascading text errors", failures)
			}
		})
	}
}

// Rescore an existing report using precisely the live experiment's evaluator.
// This path never logs in, creates resources, or calls a model. Preserve the
// original report by requiring a different output file.
func TestAnalysisExperimentRescore(t *testing.T) {
	inputPath := os.Getenv("ANALYSIS_EXPERIMENT_REPLAY")
	if inputPath == "" {
		t.Skip("ANALYSIS_EXPERIMENT_REPLAY is not set")
	}
	outputPath := os.Getenv("ANALYSIS_EXPERIMENT_REPORT")
	inputAbsolute, _ := filepath.Abs(inputPath)
	outputAbsolute, _ := filepath.Abs(outputPath)
	if outputPath == "" || inputAbsolute == outputAbsolute {
		t.Fatal("offline rescoring requires a different ANALYSIS_EXPERIMENT_REPORT output path")
	}
	goldPath := os.Getenv("ANALYSIS_EXPERIMENT_GOLD")
	if goldPath == "" {
		goldPath = filepath.Join("testdata", "analysis_quality.json")
	}
	inputRaw, err := os.ReadFile(inputPath)
	var report map[string]json.RawMessage
	if err != nil || json.Unmarshal(inputRaw, &report) != nil {
		t.Fatal("cannot load the original experiment report")
	}
	var contractOnly bool
	_ = json.Unmarshal(report["contract_only"], &contractOnly)
	contractOnly = contractOnly || os.Getenv("ANALYSIS_EXPERIMENT_CONTRACT_ONLY") == "1"
	var gold map[string]map[string]string
	if !contractOnly {
		goldRaw, err := os.ReadFile(goldPath)
		if err != nil || json.Unmarshal(goldRaw, &gold) != nil {
			t.Fatal("cannot load the reviewed gold file for offline rescoring")
		}
	}
	var cases []json.RawMessage
	if err := json.Unmarshal(report["cases"], &cases); err != nil {
		t.Fatal("original report has no cases")
	}
	passed := 0
	var scored []*analysisExperimentCase
	for index, raw := range cases {
		var entry analysisExperimentCase
		var preserved map[string]json.RawMessage
		if json.Unmarshal(raw, &entry) != nil || json.Unmarshal(raw, &preserved) != nil {
			t.Fatal("invalid original experiment case")
		}
		if err := rescoreAnalysisExperimentCase(&entry, gold[entry.FixturePage], !contractOnly); err != nil {
			t.Fatal(err)
		}
		if entry.Passed {
			passed++
		}
		updated, _ := json.Marshal(entry)
		var updatedFields map[string]json.RawMessage
		_ = json.Unmarshal(updated, &updatedFields)
		for key, value := range updatedFields {
			preserved[key] = value
		}
		cases[index], _ = json.Marshal(preserved)
		scored = append(scored, &entry)
	}
	var planKnown bool
	_ = json.Unmarshal(report["plan_known"], &planKnown)
	countsRaw, _ := json.Marshal(experimentCounts(scored, planKnown))
	var countFields map[string]json.RawMessage
	_ = json.Unmarshal(countsRaw, &countFields)
	for key, value := range countFields {
		report[key] = value
	}
	report["cases"], _ = json.Marshal(cases)
	report["quality_boundary"], _ = json.Marshal(analysisQualityBoundary)
	report["primary_metric"], _ = json.Marshal("contract_success_rate")
	report["contract_only"], _ = json.Marshal(contractOnly)
	report["rescored_at"], _ = json.Marshal(time.Now().UTC().Format(time.RFC3339))
	output, err := json.MarshalIndent(report, "", "  ")
	if err == nil {
		err = os.MkdirAll(filepath.Dir(outputPath), 0700)
	}
	if err == nil {
		err = os.WriteFile(outputPath, append(output, '\n'), 0600)
	}
	if err != nil {
		t.Fatal("could not write the offline rescore report")
	}
	counts := experimentCounts(scored, planKnown)
	t.Logf("offline rescoring: contract_qualified=%d executed=%d quality-qualified=%d recorded=%d plan_known=%t; no model calls", counts.ContractQualified, counts.Executed, passed, len(cases), planKnown)
}

func rescoreAnalysisExperimentCase(entry *analysisExperimentCase, gold map[string]string, evaluateQuality bool) error {
	if entry.ExecutionState == "" {
		// Legacy receipts prove execution, but cannot establish a planned denominator.
		entry.Executed = entry.TaskID != "" || entry.LatencyMS > 0
		entry.ExecutionState = "execution_unknown"
		if entry.Executed {
			entry.ExecutionState = "completed"
			if entry.Status != "succeeded" {
				entry.ExecutionState = "execution_failed"
			}
		}
	}
	entry.ResultPresent = entry.ResultPresent || entry.Result != nil
	var retainedErrors []string
	for _, failure := range entry.Errors {
		if strings.HasPrefix(failure, "gold text missing,") || strings.HasPrefix(failure, "recovered text violates") ||
			strings.HasPrefix(failure, "text_binding:") || strings.HasPrefix(failure, "order:") || strings.HasPrefix(failure, "scenario contract:") {
			continue
		}
		retainedErrors = append(retainedErrors, failure)
	}
	entry.Errors = retainedErrors
	entry.QualityEvaluated, entry.QualityPass = false, false
	entry.TextBindingPass, entry.OrderPass, entry.OrderEvaluated = false, false, false
	entry.MatchedBlocks, entry.QualityErrors = 0, nil
	if evaluateQuality && entry.Executed && entry.ResultPresent {
		for _, source := range entry.Fixture {
			if normalizeAnalysisText(gold[source.ID]) == "" {
				return fmt.Errorf("reviewed gold is incomplete for fixture page %s", entry.FixturePage)
			}
		}
		entry.QualityErrors = experimentQuality(entry.Fixture, gold, entry)
	}
	experimentScenarioCoverage(entry.Fixture, entry)
	entry.StructurePass = false
	if entry.Executed && entry.ExecutionState == "completed" && entry.Status == "succeeded" && entry.ResultPresent {
		receipt := originalReceipt{Status: entry.Status, Captured: entry.Captured}
		receipt.Result = &struct {
			Items []originalItem `json:"items"`
		}{Items: entry.Result}
		structureErrors := experimentStructure(entry.Before, receipt)
		entry.StructurePass = len(structureErrors) == 0
		entry.Errors = append(entry.Errors, structureErrors...)
		// A recorded save must exist; rescoring never invents successful saving.
		if entry.SavePass {
			baseline := map[string]pageSource{}
			for _, source := range entry.Before {
				baseline[source.ID] = source
			}
			saveErrors := experimentSaved(baseline, entry.Result, entry.Saved)
			entry.SavePass = len(saveErrors) == 0
			entry.Errors = append(entry.Errors, saveErrors...)
		}
	}
	entry.ContractPass = entry.Executed && entry.ExecutionState == "completed" && entry.StructurePass && entry.SavePass && len(entry.Errors) == 0 && (entry.FixtureUnchanged == nil || *entry.FixtureUnchanged)
	entry.Passed = entry.ContractPass && entry.QualityEvaluated && entry.QualityPass
	return nil
}

func TestAnalysisExperimentCountsAndUnassessedOrder(t *testing.T) {
	cases := []*analysisExperimentCase{
		{Executed: true, ExecutionState: "completed", ContractPass: true, QualityPass: false},
		{Executed: true, ExecutionState: "completed", ContractPass: true, QualityEvaluated: true, QualityPass: true, Passed: true},
		{ExecutionState: "setup_failed", ContractPass: true, Passed: true}, {ExecutionState: "not_executed", ContractPass: true, Passed: true},
		{Executed: true, ExecutionState: "running", ContractPass: true, Passed: true},
	}
	counts := experimentCounts(cases, true)
	if counts.Planned == nil || *counts.Planned != 5 || counts.Executed != 3 || counts.ContractQualified != 2 || counts.Qualified != 1 || counts.ContractSuccessRate == nil || *counts.ContractSuccessRate != 0.4 {
		t.Fatal("setup failures or unfinished cases disappeared, or OCR quality changed contract acceptance", counts)
	}
	legacy := experimentCounts(cases, false)
	if legacy.Planned != nil || legacy.ContractSuccessRate != nil || legacy.Executed != 3 || legacy.ContractQualified != 2 {
		t.Fatal("legacy report invented a planned denominator", legacy)
	}
	fixture := []pageSource{{ID: "1"}, {ID: "2"}, {ID: "3"}}
	gold := map[string]string{"1": "甲", "2": "乙", "3": "丙"}
	failed := analysisExperimentCase{Case: "c_missing_middle", Status: "failed"}
	_ = experimentQuality(fixture, gold, &failed)
	if failed.MatchedBlocks != 0 || failed.OrderEvaluated || failed.OrderPass || failed.QualityPass {
		t.Fatal("empty failed output was presented as successful reading order", failed)
	}
	discovery := analysisExperimentCase{Case: "a_empty", Result: []originalItem{{Content: "甲"}, {Content: "乙"}, {Content: "丙"}}}
	_ = experimentQuality(fixture, gold, &discovery)
	if discovery.OrderEvaluated || discovery.OrderPass || !discovery.QualityPass {
		t.Fatal("unordered discovery coverage was presented as a reading-order assessment", discovery)
	}
}

func TestAnalysisExperimentScenarioSelection(t *testing.T) {
	for _, value := range []string{"", "a_empty", "c_missing_middle", "b_blank_anchors,c_missing_middle"} {
		got, err := experimentScenarios(value)
		if err != nil || len(got) == 0 {
			t.Fatal("valid scenario selection was rejected", value, err)
		}
		if value != "" && strings.Join(got, ",") != value {
			t.Fatal("scenario selection changed scope or order", value, got)
		}
	}
	for _, value := range []string{"wrong", "a_empty,a_empty", "b_blank_anchors,wrong"} {
		if _, err := experimentScenarios(value); err == nil {
			t.Fatal("invalid or repeated scenario accepted", value)
		}
	}
}

func TestAnalysisExperimentContractDiagnosticsAndLegacyRescore(t *testing.T) {
	old := pageSource{ID: "1", Order: 1, Raw: analysisContractSentinel, X: new(0.2), Y: new(0.3), PositionType: new("inside")}
	item := originalItem{ItemKey: "source-1", SourceID: "1", Content: "provider text", Order: 1, X: old.X, Y: old.Y, PositionType: old.PositionType}
	entry := analysisExperimentCase{
		Case: "c_missing_middle", FixturePage: "99", Fixture: []pageSource{{ID: "a"}, {ID: "b"}, {ID: "c"}},
		TaskID: "completed-legacy-task", Status: "succeeded", Before: []pageSource{old}, Captured: []pageSource{old},
		Result: []originalItem{item}, Saved: []pageSource{old}, FixtureIDs: map[string]string{"1": "a"}, SavePass: true,
		QualityEvaluated: true, QualityPass: true, Errors: []string{"scenario contract: result has fewer entries than known fixture text blocks", "text_binding: old quality finding"},
	}
	if err := rescoreAnalysisExperimentCase(&entry, nil, false); err != nil {
		t.Fatal("contract-only scoring required manual gold", err)
	}
	if !entry.ContractPass || entry.QualityEvaluated || entry.QualityPass || entry.Passed || entry.ScenarioCoverage.Passed || !entry.ScenarioCoverage.Evaluated || len(entry.Errors) > 0 {
		t.Fatal("coverage or unevaluated OCR quality changed contract acceptance", entry)
	}
	if entry.ExecutionState != "completed" || !entry.Executed {
		t.Fatal("legacy receipt evidence was lost", entry)
	}
	for _, state := range []string{"not_executed", "setting_up", "running", "execution_failed"} {
		copy := entry
		copy.ExecutionState = state
		copy.Executed = state == "running" || state == "execution_failed"
		if err := rescoreAnalysisExperimentCase(&copy, nil, false); err != nil || copy.ContractPass {
			t.Fatal("unfinished or unexecuted case counted as success", state, copy, err)
		}
	}
	empty := analysisExperimentCase{Case: "a_empty", Executed: true, ExecutionState: "completed", Status: "succeeded", ResultPresent: true, SavePass: true}
	if err := rescoreAnalysisExperimentCase(&empty, nil, false); err != nil || !empty.ContractPass {
		t.Fatal("an explicitly delivered empty result has a valid empty-page contract", empty, err)
	}
	empty.ResultPresent = false
	if err := rescoreAnalysisExperimentCase(&empty, nil, false); err != nil || empty.ContractPass {
		t.Fatal("missing output was mistaken for delivered empty output", empty, err)
	}
}

func TestAnalysisExperimentScenarioAndNonblankPreservation(t *testing.T) {
	fixture := []pageSource{{ID: "a"}, {ID: "b"}, {ID: "c"}}
	for _, tc := range []struct {
		name              string
		report            analysisExperimentCase
		coverage          bool
		newCount, shifted int
		triggered         bool
	}{
		{"partial empty-page discovery is coverage only", analysisExperimentCase{Case: "a_empty", Result: []originalItem{{Order: 1}, {Order: 2}}}, false, 2, 0, false},
		{"middle insertion shifts following anchor", analysisExperimentCase{Case: "c_missing_middle", Before: []pageSource{{ID: "1", Order: 1, Raw: "preserve"}, {ID: "3", Order: 2}}, FixtureIDs: map[string]string{"1": "a", "3": "c"}, Result: []originalItem{{SourceID: "1", Order: 1}, {Order: 2}, {SourceID: "3", Order: 3}}}, true, 1, 1, true},
		{"appending does not exercise existing order shifts", analysisExperimentCase{Case: "c_missing_middle", Before: []pageSource{{ID: "1", Order: 1}, {ID: "3", Order: 2}}, FixtureIDs: map[string]string{"1": "a", "3": "c"}, Result: []originalItem{{SourceID: "1", Order: 1}, {SourceID: "3", Order: 2}, {Order: 3}}}, false, 1, 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.report.Executed, tc.report.Status, tc.report.ResultPresent = true, "succeeded", true
			tc.report.ContractPass = true
			experimentScenarioCoverage(fixture, &tc.report)
			if tc.report.ScenarioCoverage.Passed != tc.coverage || !tc.report.ScenarioCoverage.Evaluated || tc.report.NewCount != tc.newCount || tc.report.ExistingOrdersShifted != tc.shifted || tc.report.CInsertionTriggered != tc.triggered {
				t.Fatal("scenario evidence was not measured independently", tc.report)
			}
			if !tc.report.ContractPass || len(tc.report.Errors) != 0 {
				t.Fatal("image coverage contaminated contract acceptance", tc.report)
			}
		})
	}
	if failures := experimentScenarioSetup(fixture, &analysisExperimentCase{Case: "b_blank_anchors", Before: []pageSource{{ID: "1", Raw: "not blank"}, {ID: "2"}, {ID: "3"}}, FixtureIDs: map[string]string{"1": "a", "2": "b", "3": "c"}}); len(failures) == 0 {
		t.Fatal("invalid blank-anchor setup was accepted")
	}
	if failures := experimentScenarioSetup(fixture, &analysisExperimentCase{Case: "c_missing_middle", Before: []pageSource{{ID: "1"}, {ID: "3"}}, FixtureIDs: map[string]string{"1": "a", "3": "c"}}); len(failures) == 0 {
		t.Fatal("insertion case did not require a nonblank original to protect")
	}
	old := pageSource{ID: "1", Order: 1, Raw: "existing original", X: new(0.2), Y: new(0.3), PositionType: new("inside"), Translation: &savedText{Content: "translation"}, Proof: &savedText{Content: "proof"}}
	result := []originalItem{{SourceID: "1", Content: "provider rewrite", Order: 1}}
	if failures := experimentSaved(map[string]pageSource{"1": old}, result, []pageSource{old}); len(failures) != 0 {
		t.Fatal("default saving must retain a nonblank existing original", failures)
	}
	changed := old
	changed.Raw = "provider rewrite"
	if failures := experimentSaved(map[string]pageSource{"1": old}, result, []pageSource{changed}); len(failures) == 0 {
		t.Fatal("nonblank original overwrite was accepted")
	}
}
