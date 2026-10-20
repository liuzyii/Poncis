package editing

import (
	"context"
	"sort"

	"poncis/backend/internal/biz"
)

// SaveCommand freezes the complete write scope of one click, from one entry to
// every dirty page in a chapter. Automated input uses this same command.
type SaveCommand struct {
	ProjectID int64
	Pages     []PageEdits
}
type PageEdits struct {
	PageID  int64
	Entries []EntryEdits
}
type EntryEdits struct {
	Proof       *ProofEdit
	SourceID    int64
	ClientKey   string
	Source      *SourcePatch
	Translation *TranslationEdit
}
type ProofEdit struct {
	Content string
}
type TranslationEdit struct {
	Content string
}
type SavedPage struct {
	Proofs       []Proof
	PageID       int64
	Sources      []Source
	Translations []Translation
	SourceIDs    map[string]int64
}
type SaveResult struct{ Pages []SavedPage }
type SaveWriter interface {
	ProofWriter
	SourceWriter
	SourceCreator
	CurrentWriter
	PageSources(context.Context, int64) ([]Source, error)
}
type SaveRepository interface {
	// Every affected page and entry commits in the same transaction.
	WithinSave(context.Context, int64, SaveCommand, func(SaveWriter) (SaveResult, error)) (SaveResult, error)
}

func (s *Service) Save(ctx context.Context, actor biz.Actor, in SaveCommand) (SaveResult, error) {
	if in.ProjectID <= 0 || len(in.Pages) == 0 || len(in.Pages) > 256 {
		return SaveResult{}, &biz.Error{Code: biz.CodeInvalid, Message: "Invalid editing request"}
	}
	// A consistent lock order also covers callers that send pages in display order.
	in.Pages = append([]PageEdits{}, in.Pages...)
	sort.Slice(in.Pages, func(i, j int) bool { return in.Pages[i].PageID < in.Pages[j].PageID })
	return s.repository.WithinSave(ctx, actor.ID, in, func(w SaveWriter) (SaveResult, error) {
		seenPages, seenSources, seenKeys := map[int64]bool{}, map[int64]bool{}, map[string]bool{}
		states := make(map[int64]PageState, len(in.Pages))
		// Validate identities and writability for the complete click before writing.
		for _, page := range in.Pages {
			if page.PageID <= 0 || seenPages[page.PageID] || len(page.Entries) == 0 {
				return SaveResult{}, invalidSave()
			}
			seenPages[page.PageID] = true
			state, err := w.LockPage(ctx, page.PageID)
			if err != nil {
				return SaveResult{}, err
			}
			if state.Page.ProjectID != in.ProjectID {
				return SaveResult{}, invalidSave()
			}
			if err = state.Writable(); err != nil {
				return SaveResult{}, err
			}
			states[page.PageID] = state
			for _, entry := range page.Entries {
				if entry.Source == nil && entry.Translation == nil && entry.Proof == nil {
					return SaveResult{}, invalidSave()
				}
				if entry.SourceID == 0 {
					if entry.ClientKey == "" || len(entry.ClientKey) > 200 || seenKeys[entry.ClientKey] || entry.Source == nil {
						return SaveResult{}, invalidSave()
					}
					seenKeys[entry.ClientKey] = true
					continue
				}
				if entry.SourceID < 0 || seenSources[entry.SourceID] {
					return SaveResult{}, invalidSave()
				}
				seenSources[entry.SourceID] = true
				current, err := w.LoadSource(ctx, entry.SourceID)
				if err != nil {
					return SaveResult{}, err
				}
				if current.Source.ProjectID != in.ProjectID || current.Source.PageID != page.PageID {
					return SaveResult{}, invalidSave()
				}
				if err = current.Writable(); err != nil {
					return SaveResult{}, err
				}
				if edit := entry.Proof; edit != nil && len([]rune(edit.Content)) > MaxBodyCharacters {
					return SaveResult{}, invalidSave()
				}
			}
		}
		out := SaveResult{Pages: []SavedPage{}}
		for _, page := range in.Pages {
			stored := SavedPage{PageID: page.PageID, SourceIDs: map[string]int64{}, Translations: []Translation{}, Proofs: []Proof{}}
			current, err := w.PageSources(ctx, page.PageID)
			if err != nil {
				return SaveResult{}, err
			}
			positions := make(map[int64]int64)
			for _, entry := range page.Entries {
				id := entry.SourceID
				if id == 0 {
					patch := entry.Source
					state := states[page.PageID]
					if state.Page.Kind != "image" && state.Page.Kind != "text" {
						return SaveResult{}, invalidSave()
					}
					value := Source{ProjectID: in.ProjectID, PageID: page.PageID, Order: int64(len(current) + 1), X: patch.X, Y: patch.Y, PositionType: patch.PositionType}
					if patch.Raw != nil {
						value.Raw = *patch.Raw
					}
					value.Requirement = DerivedRequirement(state.Page.Kind, value.Raw)
					if err = value.Validate(); err != nil {
						return SaveResult{}, err
					}
					value = value.withRoundedPosition()
					created, err := w.CreateSource(ctx, state, value)
					if err != nil {
						return SaveResult{}, err
					}
					id = created.ID
					current = append(current, created)
					stored.SourceIDs[entry.ClientKey] = id
					if err = w.Notify(ctx, in.ProjectID, id, "source"); err != nil {
						return SaveResult{}, err
					}
				} else if entry.Source != nil {
					loaded, err := w.LoadSource(ctx, id)
					if err != nil {
						return SaveResult{}, err
					}
					patch := *entry.Source
					patch.Order = nil
					patch, changed := changedSourcePatch(loaded.Source, patch)
					if changed {
						if _, err = EditSource(ctx, w, EditSourceCommand{ID: id, Patch: patch}); err != nil {
							return SaveResult{}, err
						}
					}
				}
				if entry.Source != nil && entry.Source.Order != nil {
					positions[id] = *entry.Source.Order
				}
				if edit := entry.Translation; edit != nil {
					pair, err := w.LoadForSource(ctx, id)
					if err != nil {
						return SaveResult{}, err
					}
					if err = pair.Source.Writable(); err != nil {
						return SaveResult{}, err
					}
					value := pair.Current
					if !pair.Exists || pair.Current.Content != edit.Content {
						value, err = SaveCurrent(ctx, w, actor, pair, edit.Content)
						if err != nil {
							return SaveResult{}, err
						}
					}
					stored.Translations = append(stored.Translations, value)
				}
				if edit := entry.Proof; edit != nil {
					pair, err := w.LoadProofForSource(ctx, id)
					if err != nil {
						return SaveResult{}, err
					}
					if err = pair.Source.Writable(); err != nil {
						return SaveResult{}, err
					}
					value := pair.Current
					// An unchanged proofreading text keeps its existing record; a real change
					// appends a new record rather than reusing the current identity.
					if !pair.Exists || pair.Current.Content != edit.Content {
						byline := actor.ID
						value, err = w.StoreProof(ctx, Proof{
							ProjectID: pair.Source.ProjectID,
							SourceID:  pair.Source.ID,
							Content:   edit.Content,
							CreatedBy: &byline,
						})
						if err != nil {
							return SaveResult{}, err
						}
					}
					stored.Proofs = append(stored.Proofs, value)
				}
			}
			layout, err := ArrangeSources(current, positions)
			if err != nil {
				return SaveResult{}, err
			}
			if err = w.SetSourceOrder(ctx, page.PageID, sourceIDs(layout)); err != nil {
				return SaveResult{}, err
			}
			stored.Sources, err = w.PageSources(ctx, page.PageID)
			if err != nil {
				return SaveResult{}, err
			}
			out.Pages = append(out.Pages, stored)
		}
		return out, nil
	})
}
func invalidSave() error {
	return &biz.Error{Code: biz.CodeInvalid, Message: "Invalid entry or page in editing request"}
}

// An entry save may include unchanged fields alongside one edited property; unchanged fields
// do not append a new saved-record history row.
func changedSourcePatch(current Source, patch SourcePatch) (SourcePatch, bool) {
	if patch.Raw != nil && *patch.Raw == current.Raw {
		patch.Raw = nil
	}
	if patch.ClearPosition {
		patch.X, patch.Y = nil, nil
		patch.ClearPosition = current.X != nil || current.Y != nil
	} else {
		if sameSavePointer(patch.X, current.X) {
			patch.X = nil
		}
		if sameSavePointer(patch.Y, current.Y) {
			patch.Y = nil
		}
	}
	if sameSavePointer(patch.PositionType, current.PositionType) {
		patch.PositionType = nil
	}
	if patch.Order != nil && *patch.Order == current.Order {
		patch.Order = nil
	}
	return patch, patch.Raw != nil || patch.X != nil || patch.Y != nil || patch.ClearPosition || patch.PositionType != nil || patch.Order != nil
}

func sameSavePointer[T comparable](first, second *T) bool {
	return first != nil && second != nil && *first == *second
}
