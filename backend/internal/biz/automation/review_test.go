package automation

import (
	"context"
	"testing"

	"poncis/backend/internal/biz"
	"poncis/backend/internal/biz/editing"
)

type reviewedWorkflowFixture struct {
	*workflowFixture
	live      editing.Source
	lastActor int64
	saved     editing.Translation
}

func (f *reviewedWorkflowFixture) Within(ctx context.Context, actor int64, run func(Writer) error) error {
	f.lastActor = actor
	return run(f)
}
func (f *reviewedWorkflowFixture) SourceLanguage(context.Context, int64) (string, error) {
	return "ja", nil
}
func (f *reviewedWorkflowFixture) LoadSource(context.Context, int64) (editing.SourcePage, error) {
	return editing.SourcePage{Source: f.live, CurrentVersion: true, Kind: "image"}, nil
}
func (f *reviewedWorkflowFixture) StoreSource(_ context.Context, change editing.SourceChange) (editing.Source, error) {
	f.writes++
	f.live = change.Value
	return f.live, nil
}
func (f *reviewedWorkflowFixture) Store(_ context.Context, value editing.Translation) (editing.Translation, error) {
	f.writes++
	f.saved = value
	return value, nil
}
func (f *reviewedWorkflowFixture) CreateSource(_ context.Context, _ editing.PageState, value editing.Source) (editing.Source, error) {
	f.writes++
	value.ID, value.Version, value.TextVersion = 100, 1, 1
	f.live = value
	return value, nil
}
func (f *reviewedWorkflowFixture) LoadForSource(ctx context.Context, sourceID, targetID int64) (editing.Pair, error) {
	if f.live.ID == sourceID && len(f.currentPairs) == 0 {
		return editing.Pair{
			Source:   editing.SourceState{ID: sourceID, ProjectID: f.live.ProjectID, FileVersionID: f.live.FileVersionID, TextVersion: f.live.TextVersion, CurrentVersion: true},
			TargetID: targetID, TargetProjectID: f.live.ProjectID,
		}, nil
	}
	return f.workflowFixture.LoadForSource(ctx, sourceID, targetID)
}
func (*reviewedWorkflowFixture) Notify(context.Context, int64, int64, string) error { return nil }

func TestReviewedInitialOriginalPreservesWhitespace(t *testing.T) {
	for _, analysis := range []bool{false, true} {
		name := "prefill"
		if analysis {
			name = "analysis"
		}
		t.Run(name, func(t *testing.T) {
			result := ModelResult{Items: []Item{{ItemKey: "new-line", Content: new("识别原文"), X: new(0.2), Y: new(0.3), PositionType: new("inside"), Translation: "译文"}}}
			fixture := &reviewedWorkflowFixture{workflowFixture: &workflowFixture{page: admittedPage()}}
			fixture.page.File.Kind = "image"
			fixture.task = PrefillTask{ID: 30, ProjectID: 2, TargetID: 3, Status: "awaiting_save", Result: &result,
				Input: Input{FileID: 1, FileVersionID: 4, SourceSetVersion: 2, SourceLanguage: "ja", TargetLanguage: "zh-CN", InitialPage: true}}
			fixture.analysis = AnalysisTask{ID: 31, ProjectID: 2, FileID: 1, FileVersionID: 4, Status: "awaiting_save", Result: &result,
				Arguments: AnalyzeArguments{Mode: "both", SourceSetVersion: 2}, Snapshot: AnalysisSnapshot{SourceLanguage: "ja", InitialPage: true}}
			service, err := NewService(fixture, nil, nil, nil)
			if err != nil {
				t.Fatal(err)
			}
			reviewed := ModelResult{Items: append([]Item(nil), result.Items...)}
			content := " \t人工确认原文\n第二行 \n"
			reviewed.Items[0].Content = &content
			if analysis {
				_, err = service.ApplyAnalysis(context.Background(), biz.Actor{ID: 88}, 31, reviewed)
			} else {
				_, err = service.Apply(context.Background(), biz.Actor{ID: 88}, 30, reviewed)
			}
			if err != nil || fixture.finishes != 1 || fixture.live.Content != content {
				t.Fatalf("reviewed original whitespace was lost: content=%q err=%v", fixture.live.Content, err)
			}
		})
	}
}

func TestInferenceStagesWithoutWritingAndExplicitReviewedSaveWritesOnce(t *testing.T) {
	for _, analysis := range []bool{false, true} {
		name := "prefill"
		if analysis {
			name = "analysis"
		}
		t.Run(name, func(t *testing.T) {
			source := editing.Source{ID: 6, ProjectID: 2, FileVersionID: 4, Content: "原文", TextVersion: 1, Version: 1, Requirement: "required"}
			result := ModelResult{Items: []Item{{ItemKey: "line", SourceID: new(int64(6)), Content: new("识别原文"), Translation: "机器译文"}}}
			fixture := &reviewedWorkflowFixture{workflowFixture: &workflowFixture{page: admittedPage(), currentPairs: map[int64]editing.Pair{6: {
				Source: editing.SourceState{ID: 6, ProjectID: 2, FileVersionID: 4, TextVersion: 1, CurrentVersion: true}, TargetID: 3, TargetProjectID: 2,
			}}}, live: source}
			fixture.page.File.Kind = "image"
			fixture.task = PrefillTask{ID: 30, ProjectID: 2, TargetID: 3, InitiatedBy: 9, Status: "running", Result: &result,
				Input: Input{FileID: 1, FileVersionID: 4, SourceSetVersion: 2, SourceLanguage: "ja", TargetLanguage: "zh-CN", Sources: []SourceInput{{Source: source}}}}
			fixture.claimed = fixture.task
			fixture.analysis = AnalysisTask{ID: 31, ProjectID: 2, FileID: 1, FileVersionID: 4, InitiatedBy: 9, Status: "running", Result: &result,
				Arguments: AnalyzeArguments{Mode: "text", Overwrite: true, SourceSetVersion: 2}, Snapshot: AnalysisSnapshot{SourceLanguage: "ja", Sources: []editing.Source{source}}}
			fixture.claimedCall = fixture.analysis
			service, err := NewService(fixture, nil, nil, nil)
			if err != nil {
				t.Fatal(err)
			}
			if analysis {
				err = service.RunAnalysis(context.Background(), 31)
			} else {
				err = service.Run(context.Background(), 30)
			}
			status := fixture.task.Status
			if analysis {
				status = fixture.analysis.Status
			}
			if err != nil || status != "awaiting_save" || fixture.stages != 1 || fixture.writes != 0 || fixture.finishes != 0 || fixture.live.Content != "原文" {
				t.Fatal("inference wrote formal editing data before save", status, fixture, err)
			}
			if analysis {
				err = service.RunAnalysis(context.Background(), 31)
			} else {
				err = service.Run(context.Background(), 30)
			}
			if err != nil || fixture.stages != 1 || fixture.writes != 0 {
				t.Fatal("worker reapplied a staged result", err)
			}
			reviewed := ModelResult{Items: []Item{{ItemKey: "line", SourceID: new(int64(6)), Content: new("确认后的原文"), Translation: "确认后的译文"}}}
			actor := biz.Actor{ID: 88}
			if analysis {
				_, err = service.ApplyAnalysis(context.Background(), actor, 31, reviewed)
			} else {
				_, err = service.Apply(context.Background(), actor, 30, reviewed)
			}
			if err != nil || fixture.writes != 1 || fixture.finishes != 1 || fixture.lastActor != actor.ID {
				t.Fatal("explicit save did not apply under saving user's identity", fixture, err)
			}
			if analysis {
				if fixture.analysis.Status != "succeeded" || fixture.analysis.Applied["line"] != source.ID || fixture.live.Content != "确认后的原文" {
					t.Fatal("analysis reviewed receipt", fixture.analysis, fixture.live)
				}
			} else if fixture.task.Status != "succeeded" || fixture.task.Applied["line"] != source.ID || fixture.saved.Content != "确认后的译文" || fixture.saved.ContributorID != actor.ID {
				t.Fatal("translation reviewed receipt and byline", fixture.task, fixture.saved)
			}
			if analysis {
				_, err = service.ApplyAnalysis(context.Background(), actor, 31, reviewed)
			} else {
				_, err = service.Apply(context.Background(), actor, 30, reviewed)
			}
			if err != nil || fixture.writes != 1 || fixture.finishes != 1 {
				t.Fatal("repeated reviewed save duplicated formal data", err)
			}
		})
	}
}

func TestReviewedResultAllowsRemovalButRefusesAnotherSourceOrInventedItem(t *testing.T) {
	original := ModelResult{Items: []Item{{ItemKey: "first", SourceID: new(int64(1))}, {ItemKey: "second"}}}
	for _, result := range []ModelResult{{Items: []Item{}}, {Items: []Item{{ItemKey: "first", SourceID: new(int64(1)), Translation: "人工调整"}}}} {
		if err := validateReviewedResult(&original, result); err != nil {
			t.Fatal("reviewed subset refused", err)
		}
	}
	for _, result := range []ModelResult{{Items: []Item{{ItemKey: "invented"}}}, {Items: []Item{{ItemKey: "first", SourceID: new(int64(2))}}}, {Items: []Item{{ItemKey: "second", SourceID: new(int64(1))}}}} {
		if err := validateReviewedResult(&original, result); err == nil {
			t.Fatal("review changed task's captured source binding", result)
		}
	}
}

func TestReviewedTranslationMayBeClearedOrAllCandidatesDiscarded(t *testing.T) {
	input := Input{Sources: []SourceInput{{Source: editing.Source{ID: 1}}}}
	cleared := ModelResult{Items: []Item{{ItemKey: "line", SourceID: new(int64(1)), Translation: ""}}}
	if err := validateTranslationResult(input, cleared, true); err != nil {
		t.Fatal("reviewed clearing a translation was refused", err)
	}
	if err := validateResult(input, cleared); err == nil {
		t.Fatal("generated empty translation was accepted")
	}
	if err := validateTranslationResult(input, ModelResult{Items: []Item{}}, true); err != nil {
		t.Fatal("discarding all proposals was refused", err)
	}
}

func TestEmptyInferenceResultFinishesWithoutWaitingForSave(t *testing.T) {
	for _, analysis := range []bool{false, true} {
		name := "prefill"
		if analysis {
			name = "analysis"
		}
		t.Run(name, func(t *testing.T) {
			result := ModelResult{Items: []Item{}}
			source := editing.Source{ID: 6, Content: "原文", Version: 1, TextVersion: 1}
			fixture := &reviewedWorkflowFixture{workflowFixture: &workflowFixture{page: admittedPage()}}
			fixture.page.File.Kind = "image"
			fixture.task = PrefillTask{ID: 30, ProjectID: 2, TargetID: 3, InitiatedBy: 9, Status: "running", Result: &result,
				Input: Input{FileID: 1, FileVersionID: 4, SourceSetVersion: 2, SourceLanguage: "ja", TargetLanguage: "zh-CN", Sources: []SourceInput{{Source: source}}}}
			fixture.claimed = fixture.task
			fixture.analysis = AnalysisTask{ID: 31, ProjectID: 2, FileID: 1, FileVersionID: 4, InitiatedBy: 9, Status: "running", Result: &result,
				Arguments: AnalyzeArguments{Mode: "text", Overwrite: true, SourceSetVersion: 2}, Snapshot: AnalysisSnapshot{SourceLanguage: "ja", Sources: []editing.Source{source}}}
			fixture.claimedCall = fixture.analysis
			service, err := NewService(fixture, nil, nil, nil)
			if err != nil {
				t.Fatal(err)
			}
			if analysis {
				err = service.RunAnalysis(context.Background(), 31)
			} else {
				err = service.Run(context.Background(), 30)
			}
			status := fixture.task.Status
			if analysis {
				status = fixture.analysis.Status
			}
			if err != nil || status != "succeeded" || fixture.finishes != 1 || fixture.stages != 0 || fixture.writes != 0 {
				t.Fatal("empty model answer left an unfillable pending save or wrote formal data", status, fixture.finishes, fixture.stages, fixture.writes, err)
			}
		})
	}
}
