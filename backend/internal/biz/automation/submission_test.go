package automation

import (
	"context"
	"errors"
	"fmt"
	"poncis/backend/internal/biz"
	"testing"

	"poncis/backend/internal/biz/editing"
)

type submissionFixture struct {
	page            editing.SourcePage
	pair            editing.Pair
	writes          int
	filled, skipped int
}

func (f *submissionFixture) LoadSource(context.Context, int64) (editing.SourcePage, error) {
	return f.page, nil
}
func (f *submissionFixture) StoreSource(_ context.Context, change editing.SourceChange) (editing.Source, error) {
	f.writes++
	f.page.Source = change.Value
	return change.Value, nil
}
func (f *submissionFixture) LoadForSource(context.Context, int64, int64) (editing.Pair, error) {
	return f.pair, nil
}
func (f *submissionFixture) Store(context.Context, editing.Translation) (editing.Translation, error) {
	f.writes++
	return editing.Translation{}, errors.New("manual translation must not be overwritten")
}
func (*submissionFixture) LockPage(context.Context, int64) (editing.PageState, error) {
	return editing.PageState{}, errors.New("captured source must not become a discovery")
}
func (*submissionFixture) CreateSource(context.Context, editing.PageState, editing.Source) (editing.Source, error) {
	return editing.Source{}, errors.New("captured source must not be recreated")
}
func (*submissionFixture) Notify(context.Context, int64, int64, string) error {
	return errors.New("skipped submission must not publish a change")
}
func (f *submissionFixture) FinishTask(_ context.Context, _ PrefillTask, filled, skipped int, _ map[string]int64) error {
	f.filled, f.skipped = filled, skipped
	return nil
}
func (f *submissionFixture) FinishAnalysis(_ context.Context, _ AnalysisTask, filled, skipped int, _ map[string]int64) error {
	f.filled, f.skipped = filled, skipped
	return nil
}

func TestAnalysisSkipsManualOriginalAndStillUpdatesUntouchedLine(t *testing.T) {
	original := editing.Source{ID: 1, Content: "原文", Version: 4, TextVersion: 2, Requirement: "required"}
	call := AnalysisTask{Arguments: AnalyzeArguments{Mode: "text", Overwrite: true}, Snapshot: AnalysisSnapshot{Sources: []editing.Source{original}}}
	result := ModelResult{Items: []Item{{ItemKey: "line", SourceID: new(int64(1)), Content: new("识别后的原文")}}}
	for _, edited := range []bool{true, false} {
		live := original
		if edited {
			live.Content, live.Version = "人工原文", 5
		}
		fixture := &submissionFixture{page: editing.SourcePage{Source: live, Kind: "image", CurrentVersion: true}}
		if err := (&Service{}).applyAnalysis(context.Background(), fixture, call, result); err != nil {
			t.Fatal(err)
		}
		if edited && (fixture.writes != 0 || fixture.skipped != 1 || fixture.page.Source.Content != "人工原文") {
			t.Fatal("late model result overwrote manual original")
		}
		if !edited && (fixture.writes != 1 || fixture.filled != 1 || fixture.page.Source.Content != "识别后的原文") {
			t.Fatal("untouched line was not updated")
		}
	}
}

func TestPrefillNeverReplacesManualTranslationWrittenDuringInference(t *testing.T) {
	source := editing.Source{ID: 1, Version: 4, TextVersion: 2}
	fixture := &submissionFixture{
		page: editing.SourcePage{Source: source, CurrentVersion: true},
		pair: editing.Pair{Exists: true, Current: editing.Translation{ID: 10, Version: 6, Content: "人工译文"}},
	}
	task := PrefillTask{Input: Input{Sources: []SourceInput{{Source: source, Current: &CurrentText{ID: 10, Version: 5, Content: "旧译文"}}}}}
	result := ModelResult{Items: []Item{{ItemKey: "line", SourceID: new(int64(1)), Translation: "机器译文"}}}
	if err := (&Service{}).apply(context.Background(), fixture, task, result, biz.Actor{ID: 9}); err != nil {
		t.Fatal(err)
	}
	if fixture.writes != 0 || fixture.filled != 0 || fixture.skipped != 1 || fixture.pair.Current.Content != "人工译文" {
		t.Fatal("late prefill overwrote manual draft")
	}
}

type discoverySubmissionFixture struct {
	*submissionFixture
	created      []editing.Source
	translations []editing.Translation
}

func (*discoverySubmissionFixture) LockPage(context.Context, int64) (editing.PageState, error) {
	page := admittedPage()
	page.File.Kind = "image"
	return page, nil
}

func (f *discoverySubmissionFixture) CreateSource(_ context.Context, _ editing.PageState, value editing.Source) (editing.Source, error) {
	// Deliberately decreasing IDs prove the reading order belongs to OrderKey, not allocation order.
	value.ID = int64(100 - len(f.created)*3)
	value.Version, value.TextVersion = 1, 1
	f.created = append(f.created, value)
	return value, nil
}

func (*discoverySubmissionFixture) Notify(context.Context, int64, int64, string) error { return nil }

func (f *discoverySubmissionFixture) LoadForSource(_ context.Context, sourceID, targetID int64) (editing.Pair, error) {
	for _, source := range f.created {
		if source.ID == sourceID {
			return editing.Pair{
				Source:   editing.SourceState{ID: sourceID, ProjectID: source.ProjectID, FileVersionID: source.FileVersionID, TextVersion: source.TextVersion, CurrentVersion: true},
				TargetID: targetID, TargetProjectID: source.ProjectID,
			}, nil
		}
	}
	return editing.Pair{}, errors.New("discovered source missing")
}

func (f *discoverySubmissionFixture) Store(_ context.Context, value editing.Translation) (editing.Translation, error) {
	f.translations = append(f.translations, value)
	return value, nil
}

func TestInitialDiscoveriesKeepReadingOrderForOriginalEditing(t *testing.T) {
	result := ModelResult{}
	for index := range 3 {
		result.Items = append(result.Items, Item{
			ItemKey: fmt.Sprintf("bubble-%d", index), Content: new(fmt.Sprintf("原文%d", index+1)), Translation: fmt.Sprintf("译文%d", index+1),
			X: new(0.2), Y: new(0.3), PositionType: new("inside"),
		})
	}
	for _, workflow := range []string{"prefill", "both", "text"} {
		t.Run(workflow, func(t *testing.T) {
			fixture := &discoverySubmissionFixture{submissionFixture: &submissionFixture{}}
			var err error
			if workflow == "prefill" {
				err = (&Service{}).apply(context.Background(), fixture, PrefillTask{Input: Input{InitialPage: true, FileVersionID: 4}, TargetID: 3}, result, biz.Actor{ID: 9})
			} else {
				err = (&Service{}).applyAnalysis(context.Background(), fixture, AnalysisTask{Snapshot: AnalysisSnapshot{InitialPage: true}, FileVersionID: 4, Arguments: AnalyzeArguments{Mode: workflow}}, result)
			}
			if err != nil || fixture.filled != 3 || fixture.skipped != 0 || len(fixture.created) != 3 {
				t.Fatalf("initial page submission failed: filled=%d skipped=%d created=%d err=%v", fixture.filled, fixture.skipped, len(fixture.created), err)
			}
			if workflow == "prefill" && len(fixture.translations) != 3 {
				t.Fatalf("initial prefill saved %d translations, want 3", len(fixture.translations))
			}
			for index, source := range fixture.created {
				if source.OrderKey != int64(index+1) || source.Content != *result.Items[index].Content || source.ProjectID != 2 || source.FileVersionID != 4 {
					t.Fatalf("discovery reading order was lost: %+v", source)
				}
				if workflow == "prefill" && (fixture.translations[index].SourceID != source.ID || fixture.translations[index].Content != result.Items[index].Translation) {
					t.Fatal("translation moved to another discovered line")
				}
			}
			if workflow != "prefill" && len(fixture.translations) != 0 {
				t.Fatal("recognition wrote translations")
			}
		})
	}
}
