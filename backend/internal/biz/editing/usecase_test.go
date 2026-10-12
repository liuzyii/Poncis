package editing

import (
	"context"
	"errors"
	"testing"

	"poncis/backend/internal/biz"
)

type memoryRepository struct {
	pair    Pair
	failure error
}
type memoryWriter struct {
	pair    Pair
	actorID int64
}

func (r *memoryRepository) Within(ctx context.Context, actorID int64, command func(Writer) error) error {
	w := &memoryWriter{pair: r.pair, actorID: actorID}
	if err := command(w); err != nil {
		return err
	}
	if r.failure != nil {
		return r.failure
	}
	r.pair = w.pair
	return nil
}
func (w *memoryWriter) LoadForSource(context.Context, int64, int64) (Pair, error) {
	return w.pair, nil
}
func (w *memoryWriter) LoadForTranslation(context.Context, int64) (Pair, error) { return w.pair, nil }
func (w *memoryWriter) Store(_ context.Context, value Translation) (Translation, error) {
	if value.ID == 0 {
		value.ID = 3143702852
	}
	value.Version++
	w.pair.Current, w.pair.Exists = value, true
	return value, nil
}

func (w *memoryWriter) LoadSource(context.Context, int64) (SourcePage, error) {
	return SourcePage{}, errors.New("source command is not configured by this translation fixture")
}
func (w *memoryWriter) StoreSource(context.Context, SourceChange) (Source, error) {
	return Source{}, errors.New("source command is not configured by this translation fixture")
}
func (w *memoryWriter) StoreProofreading(ctx context.Context, value Translation) (Translation, error) {
	return w.Store(ctx, value)
}
func (w *memoryWriter) HistoryContent(context.Context, int64, int64) (string, error) {
	return "historical text", nil
}

func (r *memoryRepository) Source(context.Context, int64) (Source, error) {
	return Source{ID: r.pair.Source.ID, ProjectID: r.pair.Source.ProjectID}, nil
}
func (r *memoryRepository) Translation(context.Context, int64) (Translation, error) {
	return r.pair.Current, nil
}
func (r *memoryRepository) TargetProject(context.Context, int64) (int64, error) {
	return r.pair.TargetProjectID, nil
}
func (r *memoryRepository) Translations(context.Context, int64, int64) ([]Translation, error) {
	if !r.pair.Exists {
		return []Translation{}, nil
	}
	return []Translation{r.pair.Current}, nil
}
func (r *memoryRepository) SourceHistory(context.Context, int64) ([]SourceRevision, error) {
	return []SourceRevision{}, nil
}
func (r *memoryRepository) TranslationHistory(context.Context, int64) ([]TranslationRevision, error) {
	return []TranslationRevision{}, nil
}

func TestHumanCommandsShareCurrentRowAndAttributeLastEditor(t *testing.T) {
	r := &memoryRepository{pair: Pair{Source: SourceState{ID: int64(466561496), ProjectID: int64(4106060478), TextVersion: 1, CurrentVersion: true}, TargetID: 845187144, TargetProjectID: int64(4106060478)}}
	s, err := NewService(r)
	if err != nil {
		t.Fatal(err)
	}
	first, err := s.SaveTranslation(context.Background(), biz.Actor{ID: 1216469057}, SaveTranslationCommand{SourceID: 466561496, TargetID: 845187144, Content: "first text"})
	if err != nil {
		t.Fatal(err)
	}
	last, err := s.EditTranslation(context.Background(), biz.Actor{ID: 2885211357}, EditTranslationCommand{ID: first.ID, Content: "second text"})
	if err != nil {
		t.Fatal(err)
	}
	if last.ID != first.ID || last.Content != "second text" || last.ContributorID != 1216469057 || last.Version != 2 || last.UpdatedBy == nil || *last.UpdatedBy != 2885211357 {
		t.Fatalf("save/edit did not share one current row: %+v", last)
	}
}

func TestSavePropagatesFailedCommitAndKeepsPreviousState(t *testing.T) {
	failure := errors.New("commit unavailable")
	r := &memoryRepository{pair: Pair{Source: SourceState{ID: int64(466561496), ProjectID: int64(4106060478), TextVersion: 1, CurrentVersion: true}, TargetID: 845187144, TargetProjectID: int64(4106060478)}, failure: failure}
	s, err := NewService(r)
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.SaveTranslation(context.Background(), biz.Actor{ID: 1216469057}, SaveTranslationCommand{SourceID: 466561496, TargetID: 845187144, Content: "uncommitted"})
	if !errors.Is(err, failure) || r.pair.Exists {
		t.Fatalf("failed transaction reported success or changed state: %v", err)
	}
}

func TestServiceRequiresRepositoryAtConstruction(t *testing.T) {
	if _, err := NewService(nil); err == nil {
		t.Fatal("missing repository accepted")
	}
}

func TestTranslationsReadGuardsChapterAndKeepsSingleCurrent(t *testing.T) {
	repo := &memoryRepository{pair: Pair{Source: SourceState{ID: int64(466561496), ProjectID: 703916114}, TargetProjectID: int64(4225381501)}}
	service, err := NewService(repo)
	if err != nil {
		t.Fatal(err)
	}
	_, err = service.Translations(context.Background(), 466561496, 845187144)
	var failure *biz.Error
	if !errors.As(err, &failure) || failure.Code != biz.CodeInvalid {
		t.Fatalf("read accepted a target from another chapter: %v", err)
	}
	repo.pair.TargetProjectID = 703916114
	values, err := service.Translations(context.Background(), int64(466561496), 845187144)
	if err != nil || len(values) != 0 {
		t.Fatal("missing translation became an error or fake row")
	}
	repo.pair.Exists = true
	repo.pair.Current = Translation{ID: 3144579647, Content: "", ContributorID: 1216469057}
	values, err = service.Translations(context.Background(), 466561496, 845187144)
	if err != nil || len(values) != 1 || values[0].ID != 3144579647 || values[0].Content != "" {
		t.Fatal("empty shared current text became a missing row or member candidates")
	}
}
