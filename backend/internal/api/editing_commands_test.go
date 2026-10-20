package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"

	"github.com/gin-gonic/gin"

	"poncis/backend/internal/biz"
	"poncis/backend/internal/biz/editing"
	"poncis/backend/internal/biz/iam"
)

// commandRepository models the append-only save contract: every write appends a record and the
// newest record is the current value.
type commandRepository struct {
	pair    editing.Pair
	page    editing.SourcePage
	proof   editing.ProofPair
	records []editing.Translation
	proofs  []editing.Proof
}
type commandWriter struct {
	pair    editing.Pair
	page    editing.SourcePage
	proof   editing.ProofPair
	records []editing.Translation
	proofs  []editing.Proof
}

// WithinSave keeps the fake explicit about the atomic save port; the save entry test embeds this
// fixture and overrides the method with its own scope assertion.
func (r *commandRepository) WithinSave(context.Context, int64, editing.SaveCommand, func(editing.SaveWriter) (editing.SaveResult, error)) (editing.SaveResult, error) {
	return editing.SaveResult{}, errors.New("save is not configured by this fixture")
}

func (r *commandRepository) Within(ctx context.Context, _ int64, command func(editing.Writer) error) error {
	w := &commandWriter{
		pair: r.pair, page: r.page, proof: r.proof,
		records: append([]editing.Translation{}, r.records...), proofs: append([]editing.Proof{}, r.proofs...),
	}
	if err := command(w); err != nil {
		return err
	}
	r.pair = w.pair
	r.page = w.page
	r.proof = w.proof
	r.records = w.records
	r.proofs = w.proofs
	return nil
}
func (w *commandWriter) LoadForSource(context.Context, int64) (editing.Pair, error) {
	return w.pair, nil
}
func (w *commandWriter) Store(_ context.Context, value editing.Translation) (editing.Translation, error) {
	value.ID = 2474391558 + int64(len(w.records))
	w.records = append([]editing.Translation{value}, w.records...)
	w.pair.Current, w.pair.Exists = value, true
	return value, nil
}
func (w *commandWriter) LoadProofForSource(context.Context, int64) (editing.ProofPair, error) {
	return w.proof, nil
}
func (w *commandWriter) StoreProof(_ context.Context, value editing.Proof) (editing.Proof, error) {
	value.ID = 500 + int64(len(w.proofs))
	w.proofs = append([]editing.Proof{value}, w.proofs...)
	w.proof.Current, w.proof.Exists = value, true
	return value, nil
}
func (w *commandWriter) TranslationRecord(_ context.Context, sourceID, id int64) (editing.Translation, error) {
	for _, record := range w.records {
		if record.ID == id && record.SourceID == sourceID {
			return record, nil
		}
	}
	return editing.Translation{}, errRecordNotFound()
}
func (w *commandWriter) ProofRecord(_ context.Context, sourceID, id int64) (editing.Proof, error) {
	for _, record := range w.proofs {
		if record.ID == id && record.SourceID == sourceID {
			return record, nil
		}
	}
	return editing.Proof{}, errRecordNotFound()
}

func (w *commandWriter) DeleteSource(context.Context, editing.Source) error { return nil }

func (w *commandWriter) LoadSource(context.Context, int64) (editing.SourcePage, error) {
	return w.page, nil
}
func (w *commandWriter) StoreSource(_ context.Context, value editing.Source) (editing.Source, error) {
	w.page.Source = value
	return value, nil
}
func (w *commandWriter) PageSources(context.Context, int64) ([]editing.Source, error) {
	if w.page.Source.ID == 0 {
		return nil, nil
	}
	return []editing.Source{w.page.Source}, nil
}
func (w *commandWriter) SetSourceOrder(_ context.Context, _ int64, ids []int64) error {
	for index, id := range ids {
		if id == w.page.Source.ID {
			w.page.Source.Order = int64(index + 1)
		}
	}
	return nil
}

func (r *commandRepository) Source(context.Context, int64) (editing.Source, error) {
	return r.page.Source, nil
}
func (r *commandRepository) Translations(context.Context, int64) ([]editing.Translation, error) {
	return append([]editing.Translation{}, r.records...), nil
}
func (r *commandRepository) Proofs(context.Context, int64) ([]editing.Proof, error) {
	return append([]editing.Proof{}, r.proofs...), nil
}

func TestTranslationRestoreAppendsServerAttributedRecord(t *testing.T) {
	gin.SetMode(gin.ReleaseMode)
	const source int64 = 2440836320
	const account int64 = 2524724415
	const current int64 = 2440836301
	const earlier int64 = 2440836300
	repo := &commandRepository{
		page: editing.SourcePage{Source: editing.Source{ID: source, ProjectID: 4106060478, PageID: 1, Requirement: "required"}},
		pair: editing.Pair{Source: editing.SourceState{ID: source, ProjectID: int64(4106060478), PageID: 1}, Exists: true,
			Current: editing.Translation{ID: current, SourceID: source, Content: "当前译文"}},
		records: []editing.Translation{
			{ID: current, SourceID: source, Content: "当前译文"},
			{ID: earlier, SourceID: source, Content: "原译文"},
		},
	}
	service, err := editing.NewService(repo)
	if err != nil {
		t.Fatal(err)
	}
	a := &API{Dependencies: Dependencies{Editing: service}}
	router := gin.New()
	group := router.Group("/api", func(c *gin.Context) { c.Set("actor", iam.Account{ID: account}); c.Next() })
	a.registerEditing(group)
	request := func(path string) *httptest.ResponseRecorder {
		t.Helper()
		recorder := httptest.NewRecorder()
		router.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, path, nil))
		return recorder
	}
	response := request("/api/sources/" + strconv.FormatInt(source, 10) + "/translations/" + strconv.FormatInt(earlier, 10) + "/restore")
	if response.Code != 200 {
		t.Fatalf("restore returned %d: %s", response.Code, response.Body.String())
	}
	var created map[string]any
	if err := json.Unmarshal(response.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{"id", "project_id", "source_id", "content", "created_by", "creator_name", "created_at"} {
		if _, ok := created[field]; !ok {
			t.Fatalf("missing saved-record JSON field %s", field)
		}
	}
	for _, removed := range []string{"contributor_id", "updated_by", "updated_at", "target_id", "version", "selected", "source_text_version"} {
		if _, ok := created[removed]; ok {
			t.Fatalf("removed translation field exposed: %s", removed)
		}
	}
	if created["content"] != "原译文" || created["created_by"] != strconv.FormatInt(account, 10) || created["created_at"] != nil {
		t.Fatal("attribution/null metadata changed")
	}
	if len(repo.records) != 3 || repo.records[0].Content != "原译文" || repo.records[0].CreatedBy == nil || *repo.records[0].CreatedBy != account || repo.pair.Current.Content != "原译文" {
		t.Fatalf("restore must append a newly attributed record: %+v", repo.records)
	}
	if response := request("/api/sources/" + strconv.FormatInt(source, 10) + "/translations/0/restore"); response.Code != 400 {
		t.Fatalf("missing record id accepted: %d %s", response.Code, response.Body.String())
	}
	if response := request("/api/sources/" + strconv.FormatInt(source, 10) + "/translations/999999/restore"); response.Code != 404 {
		t.Fatalf("unknown record accepted: %d %s", response.Code, response.Body.String())
	}
}

func errRecordNotFound() error {
	return &biz.Error{Code: biz.CodeNotFound, Message: "record not found"}
}
