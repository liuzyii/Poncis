package editing

import (
	"context"
	"errors"
	"testing"
	"time"

	"poncis/backend/internal/biz"
)

type memoryRepository struct {
	pair     Pair
	proof    ProofPair
	records  []Translation
	proofs   []Proof
	failure  error
	storedAt *time.Time
}
type memoryWriter struct {
	repository *memoryRepository
	pair       Pair
	proof      ProofPair
	records    []Translation
	proofs     []Proof
	sources    []Source
	pageID     int64
	actorID    int64
	storedAt   *time.Time
}

func (r *memoryRepository) newWriter(actorID int64) *memoryWriter {
	w := &memoryWriter{
		repository: r, pair: r.pair, proof: r.proof,
		records: append([]Translation{}, r.records...), proofs: append([]Proof{}, r.proofs...),
		actorID: actorID, storedAt: r.storedAt,
	}
	if r.pair.Source.ID != 0 {
		w.sources = []Source{{ID: r.pair.Source.ID, ProjectID: r.pair.Source.ProjectID, PageID: r.pair.Source.PageID, Order: 1}}
	}
	return w
}

// WithinSave mirrors the repository contract: one command runs against a cloned writer, commits
// only when it succeeds, and a configured commit failure leaves the previous state untouched.
func (r *memoryRepository) WithinSave(_ context.Context, actorID int64, _ SaveCommand, command func(SaveWriter) (SaveResult, error)) (SaveResult, error) {
	w := r.newWriter(actorID)
	result, err := command(w)
	if err != nil {
		return SaveResult{}, err
	}
	if r.failure != nil {
		return SaveResult{}, r.failure
	}
	r.pair, r.proof = w.pair, w.proof
	r.records, r.proofs = w.records, w.proofs
	return result, nil
}

func (r *memoryRepository) Within(ctx context.Context, actorID int64, command func(Writer) error) error {
	w := r.newWriter(actorID)
	if err := command(w); err != nil {
		return err
	}
	if r.failure != nil {
		return r.failure
	}
	r.pair, r.proof = w.pair, w.proof
	r.records, r.proofs = w.records, w.proofs
	return nil
}
func (w *memoryWriter) LoadForSource(context.Context, int64) (Pair, error) {
	return w.pair, nil
}
func (w *memoryWriter) LoadProofForSource(context.Context, int64) (ProofPair, error) {
	return w.proof, nil
}

// Store appends a record with its own identity; an earlier record is never reused or rewritten.
func (w *memoryWriter) Store(_ context.Context, value Translation) (Translation, error) {
	value.ID = 3143702852 + int64(len(w.records))
	if w.storedAt != nil {
		value.CreatedAt = w.storedAt
	}
	w.records = append(w.records, value)
	w.pair.Current, w.pair.Exists = value, true
	return value, nil
}
func (w *memoryWriter) StoreProof(_ context.Context, value Proof) (Proof, error) {
	value.ID = 2718281828 + int64(len(w.proofs))
	if w.storedAt != nil {
		value.CreatedAt = w.storedAt
	}
	w.proofs = append(w.proofs, value)
	w.proof.Current, w.proof.Exists = value, true
	return value, nil
}

// TranslationRecord and ProofRecord answer only for the named source, like the SQL identity join.
func (w *memoryWriter) TranslationRecord(_ context.Context, sourceID, id int64) (Translation, error) {
	for _, record := range w.records {
		if record.ID == id && record.SourceID == sourceID {
			return record, nil
		}
	}
	return Translation{}, &biz.Error{Code: biz.CodeNotFound, Message: "translation record not found"}
}
func (w *memoryWriter) ProofRecord(_ context.Context, sourceID, id int64) (Proof, error) {
	for _, record := range w.proofs {
		if record.ID == id && record.SourceID == sourceID {
			return record, nil
		}
	}
	return Proof{}, &biz.Error{Code: biz.CodeNotFound, Message: "proof record not found"}
}

func (w *memoryWriter) DeleteSource(context.Context, Source) error { return nil }

// LockPage names the page of this save without a second page identity query.
func (w *memoryWriter) LockPage(_ context.Context, id int64) (PageState, error) {
	w.pageID = id
	return PageState{Page: Page{ID: id, ProjectID: w.pair.Source.ProjectID, Kind: "image"}, ProjectArchived: w.pair.Source.ProjectArchived}, nil
}

func (w *memoryWriter) CreateSource(_ context.Context, state PageState, value Source) (Source, error) {
	value.ID = 4500000000 + int64(len(w.sources))
	value.ProjectID = state.Page.ProjectID
	value.PageID = state.Page.ID
	w.sources = append(w.sources, value)
	return value, nil
}

func (w *memoryWriter) Notify(context.Context, int64, int64, string) error { return nil }

func (w *memoryWriter) PageSources(context.Context, int64) ([]Source, error) {
	return append([]Source{}, w.sources...), nil
}

func (w *memoryWriter) SetSourceOrder(_ context.Context, _ int64, ids []int64) error {
	for i, id := range ids {
		for j := range w.sources {
			if w.sources[j].ID == id {
				w.sources[j].Order = int64(i + 1)
			}
		}
	}
	return nil
}
func (w *memoryWriter) LoadSource(_ context.Context, id int64) (SourcePage, error) {
	return SourcePage{
		Source:          Source{ID: id, ProjectID: w.pair.Source.ProjectID, PageID: w.pageID},
		Kind:            "image",
		ProjectArchived: w.pair.Source.ProjectArchived,
	}, nil
}
func (w *memoryWriter) StoreSource(_ context.Context, change Source) (Source, error) {
	change.ProjectID = w.pair.Source.ProjectID
	change.PageID = w.pageID
	for i := range w.sources {
		if w.sources[i].ID == change.ID {
			w.sources[i] = change
			return change, nil
		}
	}
	w.sources = append(w.sources, change)
	return change, nil
}

func (r *memoryRepository) Proofs(context.Context, int64) ([]Proof, error) {
	return append([]Proof{}, r.proofs...), nil
}
func (r *memoryRepository) Source(context.Context, int64) (Source, error) {
	return Source{ID: r.pair.Source.ID, ProjectID: r.pair.Source.ProjectID}, nil
}
func (r *memoryRepository) Translations(context.Context, int64) ([]Translation, error) {
	return append([]Translation{}, r.records...), nil
}

func translationSaveCommand(sourceID int64, content string) SaveCommand {
	return SaveCommand{
		ProjectID: 4106060478,
		Pages: []PageEdits{{PageID: 18, Entries: []EntryEdits{{
			SourceID: sourceID, Translation: &TranslationEdit{Content: content},
		}}}},
	}
}

func TestUnifiedSaveAppendsRecordsAndAttributesTheWriter(t *testing.T) {
	r := &memoryRepository{pair: Pair{Source: SourceState{ID: int64(466561496), ProjectID: int64(4106060478)}}}
	s, err := NewService(r)
	if err != nil {
		t.Fatal(err)
	}
	firstPage, err := s.Save(context.Background(), biz.Actor{ID: 1216469057}, translationSaveCommand(466561496, "first text"))
	if err != nil {
		t.Fatal(err)
	}
	lastPage, err := s.Save(context.Background(), biz.Actor{ID: 2885211357}, translationSaveCommand(466561496, "second text"))
	if err != nil {
		t.Fatal(err)
	}
	first, last := firstPage.Pages[0].Translations[0], lastPage.Pages[0].Translations[0]
	if last.ID == first.ID || last.Content != "second text" || last.CreatedBy == nil || *last.CreatedBy != 2885211357 {
		t.Fatalf("save reused the saved record instead of appending: %+v", last)
	}
	if len(r.records) != 2 || r.records[0].Content != "first text" || r.records[1].Content != "second text" || r.records[0].ID == r.records[1].ID {
		t.Fatalf("each changed save must append one record: %+v", r.records)
	}
	// An unchanged text keeps the current record instead of appending a new one.
	samePage, err := s.Save(context.Background(), biz.Actor{ID: 1216469057}, translationSaveCommand(466561496, "second text"))
	if err != nil || samePage.Pages[0].Translations[0].ID != last.ID || len(r.records) != 2 {
		t.Fatalf("unchanged save appended a record: %+v, %v", r.records, err)
	}
}

func TestSavePropagatesFailedCommitAndKeepsPreviousState(t *testing.T) {
	failure := errors.New("commit unavailable")
	r := &memoryRepository{pair: Pair{Source: SourceState{ID: int64(466561496), ProjectID: int64(4106060478)}}, failure: failure}
	s, err := NewService(r)
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.Save(context.Background(), biz.Actor{ID: 1216469057}, translationSaveCommand(466561496, "uncommitted"))
	if !errors.Is(err, failure) || r.pair.Exists || len(r.records) != 0 {
		t.Fatalf("failed transaction reported success or changed state: %v", err)
	}
}

func TestRestoreTranslationAppendsRecordAndKeepsProof(t *testing.T) {
	storedAt := time.Date(2026, 10, 17, 10, 0, 0, 0, time.UTC)
	author := int64(51)
	repo := &memoryRepository{storedAt: &storedAt, pair: Pair{
		Source: SourceState{ID: 11, ProjectID: 21},
		Exists: true, Current: Translation{ID: 41, SourceID: 11, CreatedBy: &author, Content: "保存正文\n"},
	}, records: []Translation{{ID: 41, SourceID: 11, Content: "保存正文\n", CreatedBy: &author},
		{ID: 42, SourceID: 11, Content: "更早正文", CreatedBy: &author}},
		proof: ProofPair{Source: SourceState{ID: 11, ProjectID: 21}, Exists: true,
			Current: Proof{ID: 71, Content: "校对稿"}}}
	service, err := NewService(repo)
	if err != nil {
		t.Fatal(err)
	}
	restored, err := service.RestoreTranslation(context.Background(), biz.Actor{ID: 71}, RestoreTranslationCommand{SourceID: 11, RecordID: 42})
	if err != nil || restored.ID == 42 || restored.ID == 41 || restored.Content != "更早正文" || restored.CreatedBy == nil || *restored.CreatedBy != 71 {
		t.Fatalf("restore did not append a newly attributed record: %+v, %v", restored, err)
	}
	if restored.CreatedAt == nil || !restored.CreatedAt.Equal(storedAt) {
		t.Fatalf("restore did not record this operation's time: %+v", restored)
	}
	if repo.proof.Current.Content != "校对稿" {
		t.Fatal("restoring a translation changed independent proofreading text")
	}
	if len(repo.records) != 3 {
		t.Fatalf("restore must append exactly one record: %+v", repo.records)
	}
	// Restoring the current text itself is still a new record with this operation's author.
	again, err := service.RestoreTranslation(context.Background(), biz.Actor{ID: 72}, RestoreTranslationCommand{SourceID: 11, RecordID: 41})
	if err != nil || again.ID == 41 || again.ID == restored.ID || again.Content != "保存正文\n" || again.CreatedBy == nil || *again.CreatedBy != 72 {
		t.Fatalf("same-content translation restore did not append: %+v, %v", again, err)
	}
	if len(repo.records) != 4 {
		t.Fatalf("same-content translation restore did not preserve history: %+v", repo.records)
	}
}

func TestRestoreTranslationRejectsMissingIdentityUnknownRecordAndFailedCommit(t *testing.T) {
	failure := errors.New("commit unavailable")
	author := int64(51)
	repo := &memoryRepository{pair: Pair{Source: SourceState{ID: 11, ProjectID: 21},
		Exists: true, Current: Translation{ID: 41, SourceID: 11, CreatedBy: &author, Content: "当前译文"}},
		records: []Translation{{ID: 41, SourceID: 11, Content: "当前译文"}}}
	service, _ := NewService(repo)
	for _, in := range []RestoreTranslationCommand{{SourceID: 0, RecordID: 1}, {SourceID: 11, RecordID: 0}} {
		var missing *biz.Error
		if _, err := service.RestoreTranslation(context.Background(), biz.Actor{ID: 71}, in); !errors.As(err, &missing) || missing.Code != biz.CodeInvalid {
			t.Fatal("restore accepted a missing identity", err)
		}
	}
	var unknown *biz.Error
	if _, err := service.RestoreTranslation(context.Background(), biz.Actor{ID: 71}, RestoreTranslationCommand{SourceID: 11, RecordID: 999}); !errors.As(err, &unknown) || unknown.Code != biz.CodeNotFound {
		t.Fatal("restore accepted a record of another source", err)
	}
	repo.failure = failure
	if _, err := service.RestoreTranslation(context.Background(), biz.Actor{ID: 71}, RestoreTranslationCommand{SourceID: 11, RecordID: 41}); !errors.Is(err, failure) || repo.pair.Current.Content != "当前译文" {
		t.Fatal("failed restore leaked outside its transaction", err)
	}
}

func TestServiceRequiresRepositoryAtConstruction(t *testing.T) {
	if _, err := NewService(nil); err == nil {
		t.Fatal("missing repository accepted")
	}
}

func TestTranslationsReadListsSavedRecords(t *testing.T) {
	repo := &memoryRepository{pair: Pair{Source: SourceState{ID: int64(466561496), ProjectID: 703916114}}}
	service, err := NewService(repo)
	if err != nil {
		t.Fatal(err)
	}
	values, err := service.Translations(context.Background(), int64(466561496))
	if err != nil || len(values) != 0 {
		t.Fatal("missing translation became an error or fake row")
	}
	author := int64(1216469057)
	repo.records = []Translation{{ID: 3144579647, SourceID: 466561496, Content: "", CreatedBy: &author}}
	values, err = service.Translations(context.Background(), 466561496)
	if err != nil || len(values) != 1 || values[0].ID != 3144579647 || values[0].Content != "" {
		t.Fatal("empty saved text became a missing row")
	}
}
