package automation

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"poncis/backend/internal/biz"
	"poncis/backend/internal/biz/editing"
	"poncis/backend/internal/biz/tasks"
)

func TestProjectAnalysisRecordsOneOrderedGroupPerSubmission(t *testing.T) {
	f := newProjectAnalysisFixture(3, 1)
	service := projectAnalysisService(t, f)
	admission := Admission{Actor: biz.Actor{ID: 9}, CanEditSource: true}
	ids, err := service.AnalyzeProject(context.Background(), admission, 2, AnalyzeProjectArguments{Mode: "text"})
	want := []tasks.Record{{Kind: "analysis", Scope: "project", Mode: "text", ProjectID: 2, ActorID: 9,
		Targets: []tasks.Target{{TaskID: 100, ProjectID: 2, PageID: 3}, {TaskID: 101, ProjectID: 2, PageID: 1}}}}
	if err != nil || !reflect.DeepEqual(f.groups, want) || !reflect.DeepEqual(f.batches, [][]int64{ids}) {
		t.Fatalf("one admitted action must record one ordered group: groups=%+v ids=%v err=%v", f.groups, ids, err)
	}
	if submitted, err := service.AnalyzeProject(context.Background(), admission, 2, AnalyzeProjectArguments{Mode: "text"}); err != nil ||
		reflect.DeepEqual(submitted, ids) || len(f.groups) != 2 {
		t.Fatalf("separate submissions reused work: ids=%v groups=%+v err=%v", submitted, f.groups, err)
	}
}

func TestAnalysisGroupAdmissionPropagatesRecordFailureAndSkipsEmptyBatch(t *testing.T) {
	f := newProjectAnalysisFixture()
	service := projectAnalysisService(t, f)
	admission := Admission{Actor: biz.Actor{ID: 9}, CanEditSource: true}
	if ids, err := service.AnalyzeProject(context.Background(), admission, 2, AnalyzeProjectArguments{Mode: "text"}); err != nil || len(ids) != 0 || len(f.groups) != 0 {
		t.Fatal("empty receipt created a parent", ids, f.groups, err)
	}
	f = newProjectAnalysisFixture(1)
	f.groupError = errors.New("parent write failed")
	if _, err := projectAnalysisService(t, f).AnalyzeProject(context.Background(), admission, 2, AnalyzeProjectArguments{Mode: "text"}); !errors.Is(err, f.groupError) {
		t.Fatal("failed parent was accepted as success", err)
	}
}

func TestPageAnalysisRecordsPageScopeAfterAdmission(t *testing.T) {
	f := &independentAnalysisFixture{workflowFixture: &workflowFixture{page: admittedPage()}}
	f.page.Page.Kind, f.page.Page.AssetID = "image", new(int64(7))
	service, err := NewService(f, f, f, nil)
	if err != nil {
		t.Fatal(err)
	}
	_, err = service.Analyze(context.Background(), Admission{Actor: biz.Actor{ID: 9}, CanEditSource: true}, 1, AnalyzeArguments{PageID: 1, Mode: "text"})
	want := []tasks.Record{{Kind: "analysis", Scope: "page", Mode: "text", ProjectID: 2, PageID: 1, ActorID: 9,
		Targets: []tasks.Target{{TaskID: 31, ProjectID: 2, PageID: 1}}}}
	if err != nil || !reflect.DeepEqual(f.groups, want) || f.analysisJobs != 1 || f.analysis.Status != "queued" {
		t.Fatal("wrong page group or queue admission", f.groups, f.analysisJobs, err)
	}
}

func TestPrefillRecordsItsActualScopeAndDoesNotRecordAnEmptyAdmission(t *testing.T) {
	for _, page := range []bool{false, true} {
		f := &workflowFixture{page: admittedPage(), sources: []editing.Source{{ID: 6, Raw: "original", Requirement: "required"}}}
		service, err := NewService(f, nil, nil, translationModel(func(context.Context, TranslationInput) (ModelResult, ModelMetadata, error) {
			t.Fatal("admission must not call inference")
			return ModelResult{}, ModelMetadata{}, nil
		}))
		if err != nil {
			t.Fatal(err)
		}
		input := StartInput{}
		want := tasks.Record{Kind: "prefill", Scope: "project", ProjectID: 2, ActorID: 9, Targets: []tasks.Target{{TaskID: 30, ProjectID: 2, PageID: 1}}}
		if page {
			input.ScopePageID, want.Scope, want.PageID = new(int64(1)), "page", 1
		}
		admission := Admission{Actor: biz.Actor{ID: 9}, CanEditTranslation: true}
		if _, err := service.Start(context.Background(), admission, 2, input); err != nil || !reflect.DeepEqual(f.groups, []tasks.Record{want}) {
			t.Fatal("wrong prefill scope", f.groups, err)
		}
		f.sources, f.groups = nil, nil
		if ids, err := service.Start(context.Background(), admission, 2, input); err != nil || len(ids) != 0 || len(f.groups) != 0 {
			t.Fatal("empty prefill recorded a group", ids, f.groups, err)
		}
	}
}
