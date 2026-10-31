package editing

import (
	"context"
	"slices"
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
	Delete      bool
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
	SourceWriter
	TextWriter
}

func (s *Service) Save(ctx context.Context, actor biz.Actor, in SaveCommand) (SaveResult, error) {
	if in.ProjectID <= 0 || len(in.Pages) == 0 || len(in.Pages) > 256 {
		return SaveResult{}, &biz.Error{Code: biz.CodeInvalid, Message: "Invalid editing request"}
	}
	// A consistent lock order also covers callers that send pages in display order.
	in.Pages = append([]PageEdits{}, in.Pages...)
	sort.Slice(in.Pages, func(i, j int) bool { return in.Pages[i].PageID < in.Pages[j].PageID })
	return s.repository.WithinSave(ctx, actor.ID, in, func(w SaveWriter) (SaveResult, error) {
		seenPages, seenKeys := map[int64]bool{}, map[string]bool{}
		states := make(map[int64]PageState, len(in.Pages))
		pages := make(map[int64][]Source, len(in.Pages))
		sources := make(map[int64]SourcePage)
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
			current, err := w.PageSources(ctx, page.PageID)
			if err != nil {
				return SaveResult{}, err
			}
			pages[page.PageID] = current
			for _, entry := range page.Entries {
				if entry.Delete {
					if entry.SourceID <= 0 || entry.ClientKey != "" || entry.Source != nil || entry.Translation != nil || entry.Proof != nil {
						return SaveResult{}, invalidSave()
					}
				} else if entry.Source == nil && entry.Translation == nil && entry.Proof == nil {
					return SaveResult{}, invalidSave()
				}
				if entry.SourceID == 0 {
					if entry.ClientKey == "" || len(entry.ClientKey) > 200 || seenKeys[entry.ClientKey] || entry.Source == nil {
						return SaveResult{}, invalidSave()
					}
					seenKeys[entry.ClientKey] = true
					continue
				}
				if _, seen := sources[entry.SourceID]; entry.SourceID < 0 || seen {
					return SaveResult{}, invalidSave()
				}
				index := slices.IndexFunc(current, func(source Source) bool { return source.ID == entry.SourceID })
				if index < 0 || current[index].ProjectID != in.ProjectID || current[index].PageID != page.PageID {
					return SaveResult{}, invalidSave()
				}
				sources[entry.SourceID] = SourcePage{Source: current[index], Kind: state.Page.Kind, ProjectArchived: state.ProjectArchived}
			}
		}
		out := SaveResult{Pages: []SavedPage{}}
		for _, page := range in.Pages {
			var err error
			stored := SavedPage{PageID: page.PageID, SourceIDs: map[string]int64{}, Translations: []Translation{}, Proofs: []Proof{}}
			current := pages[page.PageID]
			removed := false
			for _, entry := range page.Entries {
				if !entry.Delete {
					continue
				}
				if err = w.DeleteSource(ctx, sources[entry.SourceID].Source); err != nil {
					return SaveResult{}, err
				}
				current = slices.DeleteFunc(current, func(source Source) bool { return source.ID == entry.SourceID })
				removed = true
			}
			if removed {
				// New entries append to the surviving layout regardless of request entry order.
				current, err = ArrangeSources(current, nil)
				if err != nil {
					return SaveResult{}, err
				}
			}
			positions := make(map[int64]int64)
			for _, entry := range page.Entries {
				if entry.Delete {
					continue
				}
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
					sources[id] = SourcePage{Source: created, Kind: state.Page.Kind, ProjectArchived: state.ProjectArchived}
					stored.SourceIDs[entry.ClientKey] = id
					if err = w.Notify(ctx, in.ProjectID, page.PageID, "page"); err != nil {
						return SaveResult{}, err
					}
				} else if entry.Source != nil {
					loaded := sources[id]
					patch := *entry.Source
					patch.Order = nil
					patch, changed := changedSourcePatch(loaded.Source, patch)
					if changed {
						next, err := loaded.Apply(patch)
						if err != nil {
							return SaveResult{}, err
						}
						if _, err = w.StoreSource(ctx, next); err != nil {
							return SaveResult{}, err
						}
					}
				}
				if entry.Source != nil && entry.Source.Order != nil {
					positions[id] = *entry.Source.Order
				}
				if edit := entry.Translation; edit != nil {
					source := sources[id]
					var value Translation
					if current := source.Source.Translation; current != nil && current.Content == edit.Content {
						value = *current
					} else {
						next, err := source.SaveTranslation(actor, edit.Content)
						if err != nil {
							return SaveResult{}, err
						}
						value, err = w.Store(ctx, next)
						if err != nil {
							return SaveResult{}, err
						}
					}
					stored.Translations = append(stored.Translations, value)
				}
				if edit := entry.Proof; edit != nil {
					source := sources[id]
					var value Proof
					if current := source.Source.Proof; current != nil && current.Content == edit.Content {
						value = *current
					} else {
						next, err := source.SaveProof(actor, edit.Content)
						if err != nil {
							return SaveResult{}, err
						}
						value, err = w.StoreProof(ctx, next)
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
			if removed {
				if err = w.Notify(ctx, in.ProjectID, page.PageID, "page"); err != nil {
					return SaveResult{}, err
				}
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
	return patch, patch.Raw != nil || patch.X != nil || patch.Y != nil || patch.ClearPosition || patch.PositionType != nil
}

func sameSavePointer[T comparable](first, second *T) bool {
	return first != nil && second != nil && *first == *second
}
