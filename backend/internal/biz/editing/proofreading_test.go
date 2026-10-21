package editing

import (
	"context"
	"errors"
	"strings"
	"testing"

	"poncis/backend/internal/biz"
)

func proofRepository() *memoryRepository {
	first := int64(51)
	translationAuthor := int64(1211052853)
	return &memoryRepository{
		source: SourcePage{Source: Source{ID: 11, ProjectID: 4106060478,
			Translation: &Translation{ID: 41, Content: "正文", CreatedBy: &translationAuthor},
			Proof:       &Proof{ID: 71, ProjectID: 4106060478, SourceID: 11, CreatedBy: &first, Content: "旧校对正文"}}},
		records: []Translation{{ID: 41, SourceID: 11, Content: "正文", CreatedBy: &translationAuthor}},
		proofs:  []Proof{{ID: 71, ProjectID: 4106060478, SourceID: 11, CreatedBy: &first, Content: "旧校对正文"}},
	}
}

const (
	proofTestProject = int64(4106060478)
	proofTestPage    = int64(18)
)

func proofSaveCommand(sourceID int64, content string) SaveCommand {
	return SaveCommand{ProjectID: proofTestProject, Pages: []PageEdits{{PageID: proofTestPage, Entries: []EntryEdits{{
		SourceID: sourceID, Proof: &ProofEdit{Content: content},
	}}}}}
}

func saveProofThroughSave(t *testing.T, service *Service, actor biz.Actor, sourceID int64, content string) (Proof, error) {
	t.Helper()
	result, err := service.Save(context.Background(), actor, proofSaveCommand(sourceID, content))
	if err != nil {
		return Proof{}, err
	}
	return result.Pages[0].Proofs[0], nil
}

func TestSaveProofAppendsIndependentTextWithoutReplacingTranslation(t *testing.T) {
	repo := proofRepository()
	service, err := NewService(repo)
	if err != nil {
		t.Fatal(err)
	}
	saved, err := saveProofThroughSave(t, service, biz.Actor{ID: 829999642}, 11, "校对正文")
	if err != nil || saved.ID == 71 || saved.Content != "校对正文" || saved.CreatedBy == nil || *saved.CreatedBy != 829999642 {
		t.Fatalf("proof was not appended independently: %+v, %v", saved, err)
	}
	if repo.records[0].ID != 41 || repo.records[0].Content != "正文" {
		t.Fatalf("saving proof replaced the translation: %+v", repo.records)
	}
	if len(repo.proofs) != 2 || repo.proofs[0].Content != "旧校对正文" {
		t.Fatalf("an earlier proof record was rewritten: %+v", repo.proofs)
	}
}

func TestSaveProofCreatesOneIndependentRowAndKeepsEmptyText(t *testing.T) {
	repo := proofRepository()
	repo.source.Source.Proof = nil
	repo.proofs = nil
	service, _ := NewService(repo)
	created, err := saveProofThroughSave(t, service, biz.Actor{ID: 829999642}, 11, "")
	if err != nil || created.ID != 2718281828 || created.Content != "" || created.CreatedBy == nil || *created.CreatedBy != 829999642 || created.ProjectID != proofTestProject {
		t.Fatalf("empty proof did not create its own record: %+v, %v", created, err)
	}
	if repo.source.Source.Translation.ID != 41 || repo.source.Source.Translation.Content != "正文" {
		t.Fatal("proof creation touched the translation")
	}
}

func TestSaveProofKeepsCurrentRecordWhenTextIsUnchanged(t *testing.T) {
	repo := proofRepository()
	service, _ := NewService(repo)
	saved, err := saveProofThroughSave(t, service, biz.Actor{ID: 829999642}, 11, "旧校对正文")
	if err != nil || saved.ID != 71 || saved.Content != "旧校对正文" {
		t.Fatalf("an unchanged proof save did not keep the current record: %+v, %v", saved, err)
	}
	if len(repo.proofs) != 1 || repo.proofs[0].ID != 71 {
		t.Fatalf("an unchanged proof save appended a new record: %+v", repo.proofs)
	}
}

func TestSaveProofRejectsUnavailableAndOversizedInput(t *testing.T) {
	for _, row := range []struct {
		name    string
		prepare func(*memoryRepository)
		command SaveCommand
		code    biz.Code
	}{
		{"empty pages", nil, SaveCommand{ProjectID: proofTestProject}, biz.CodeInvalid},
		{"empty entries", nil, SaveCommand{ProjectID: proofTestProject, Pages: []PageEdits{{PageID: proofTestPage}}}, biz.CodeInvalid},
		{"missing entry identity", nil, SaveCommand{ProjectID: proofTestProject, Pages: []PageEdits{{PageID: proofTestPage, Entries: []EntryEdits{{Proof: &ProofEdit{Content: "校对"}}}}}}, biz.CodeInvalid},
		{"archived project", func(r *memoryRepository) { r.source.ProjectArchived = true }, proofSaveCommand(11, "校对"), biz.CodeConflict},
		{"archived new source", func(r *memoryRepository) { r.source.ProjectArchived = true }, SaveCommand{ProjectID: proofTestProject, Pages: []PageEdits{{PageID: proofTestPage, Entries: []EntryEdits{{ClientKey: "new", Source: &SourcePatch{Raw: new("new original")}}}}}}, biz.CodeConflict},
		{"oversized", nil, proofSaveCommand(11, strings.Repeat("校", MaxBodyCharacters+1)), biz.CodeInvalid},
	} {
		t.Run(row.name, func(t *testing.T) {
			repo := proofRepository()
			if row.prepare != nil {
				row.prepare(repo)
			}
			service, _ := NewService(repo)
			_, err := service.Save(context.Background(), biz.Actor{ID: 829999642}, row.command)
			var failure *biz.Error
			if !errors.As(err, &failure) || failure.Code != row.code || repo.source.Source.Proof.Content != "旧校对正文" {
				t.Fatalf("want %s, got %v", row.code, err)
			}
			if len(repo.proofs) != 1 {
				t.Fatal("rejected proof appended a record")
			}
		})
	}
}

func TestSaveProofRejectsOversizedTextForNewEntries(t *testing.T) {
	repo := proofRepository()
	service, _ := NewService(repo)
	_, err := service.Save(context.Background(), biz.Actor{ID: 829999642}, SaveCommand{
		ProjectID: proofTestProject,
		Pages: []PageEdits{{PageID: proofTestPage, Entries: []EntryEdits{{
			ClientKey: "new-entry",
			Source:    &SourcePatch{Raw: new("new original")},
			Proof:     &ProofEdit{Content: strings.Repeat("校", MaxBodyCharacters+1)},
		}}}},
	})
	var failure *biz.Error
	if !errors.As(err, &failure) || failure.Code != biz.CodeInvalid {
		t.Fatalf("new entry accepted oversized proofreading text: %v", err)
	}
	if len(repo.proofs) != 1 || repo.source.Source.Proof.Content != "旧校对正文" || repo.source.Source.Translation.Content != "正文" {
		t.Fatal("rejected new entry changed saved proofreading or translation")
	}
}

func TestRestoreProofAppendsRecordWithoutChangingTranslation(t *testing.T) {
	repo := proofRepository()
	restoredContent := int64(61)
	repo.proofs = append(repo.proofs, Proof{ID: 1248952799, SourceID: 11, Content: "historical proof", CreatedBy: &restoredContent})
	service, err := NewService(repo)
	if err != nil {
		t.Fatal(err)
	}
	restored, err := service.RestoreProof(context.Background(), biz.Actor{ID: 1144055193}, RestoreProofCommand{SourceID: 11, RecordID: 1248952799})
	if err != nil || restored.ID == 71 || restored.ID == 1248952799 || restored.Content != "historical proof" || restored.CreatedBy == nil || *restored.CreatedBy != 1144055193 {
		t.Fatalf("proof restore did not append a newly attributed record: %+v, %v", restored, err)
	}
	if repo.source.Source.Translation.ID != 41 || repo.source.Source.Translation.Content != "正文" {
		t.Fatal("restoring proof changed the translation")
	}
	if len(repo.proofs) != 3 || repo.proofs[1].Content != "historical proof" {
		t.Fatalf("restore must append without rewriting older records: %+v", repo.proofs)
	}
	// Restoring the current text itself is still a new record with this operation's author.
	again, err := service.RestoreProof(context.Background(), biz.Actor{ID: 1144055194}, RestoreProofCommand{SourceID: 11, RecordID: 71})
	if err != nil || again.ID == 71 || again.ID == restored.ID || again.Content != "旧校对正文" || again.CreatedBy == nil || *again.CreatedBy != 1144055194 {
		t.Fatalf("same-content proof restore did not append: %+v, %v", again, err)
	}
	if len(repo.proofs) != 4 {
		t.Fatalf("same-content proof restore did not preserve history: %+v", repo.proofs)
	}
}

func TestRestoreProofRejectsMissingIdentityUnknownRecordAndUnavailableSource(t *testing.T) {
	for _, row := range []struct {
		name   string
		in     RestoreProofCommand
		change func(*memoryRepository)
		code   biz.Code
	}{
		{"missing source", RestoreProofCommand{SourceID: 0, RecordID: 1248952799}, nil, biz.CodeInvalid},
		{"missing record id", RestoreProofCommand{SourceID: 11, RecordID: 0}, nil, biz.CodeInvalid},
		{"unknown record", RestoreProofCommand{SourceID: 11, RecordID: 999}, nil, biz.CodeNotFound},
		{"another source", RestoreProofCommand{SourceID: 12, RecordID: 1248952799}, nil, biz.CodeNotFound},
		{"archived project", RestoreProofCommand{SourceID: 11, RecordID: 1248952799}, func(r *memoryRepository) { r.source.ProjectArchived = true }, biz.CodeConflict},
	} {
		t.Run(row.name, func(t *testing.T) {
			repo := proofRepository()
			repo.proofs = append(repo.proofs, Proof{ID: 1248952799, SourceID: 11, Content: "historical proof"})
			if row.change != nil {
				row.change(repo)
			}
			service, _ := NewService(repo)
			_, err := service.RestoreProof(context.Background(), biz.Actor{ID: 1144055193}, row.in)
			var failure *biz.Error
			if !errors.As(err, &failure) || failure.Code != row.code {
				t.Fatalf("want %s, got %v", row.code, err)
			}
			if repo.source.Source.Translation.Content != "正文" {
				t.Fatal("rejected proof restore changed the translation")
			}
		})
	}
}
