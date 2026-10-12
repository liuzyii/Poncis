package data

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/json"
	"slices"
	"strings"
	"time"

	entsql "entgo.io/ent/dialect/sql"

	"poncis/backend/internal/biz"
	"poncis/backend/internal/biz/automation"
	"poncis/backend/internal/biz/editing"
	"poncis/backend/internal/biz/terminology"
	entmodel "poncis/backend/internal/data/ent"
	entproject "poncis/backend/internal/data/ent/project"
	"poncis/backend/internal/data/ent/projectdetail"
	"poncis/backend/internal/data/ent/source"
	"poncis/backend/internal/data/ent/term"
	"poncis/backend/internal/data/ent/termbasedetail"
	"poncis/backend/internal/data/ent/translation"
	"poncis/backend/internal/data/postgres"
)

// ReleaseExtraction clears the claim this caller still holds, and nothing else.
func (r *AutomationRepository) ReleaseExtraction(ctx context.Context, projectID int64, token string) error {
	err := postgres.ORM(r.db).Project.Update().
		Where(entproject.IDEQ(projectID), entproject.TermExtractTokenEQ(token)).
		ClearTermExtractToken().
		ClearTermExtractStartedAt().
		Exec(ctx)
	return storageError(err)
}

// Terms binds a terminology writer to this very transaction and to the work's own bank.
func (w *automationWriter) Terms(ctx context.Context, baseID int64) (terminology.Writer, error) {
	return newTermWriter(ctx, w.tx, baseID)
}

// CacheExtraction stores the result a future identical request may reuse, releases the claim and
// verifies the token in the same transaction. A claim that was superseded does not match, and the
// whole submission — including the merge that ran just before it — then rolls back as a conflict.
func (w *automationWriter) CacheExtraction(ctx context.Context, projectID int64, token string, hash string, result automation.TermExtractionResult) error {
	encoded, err := json.Marshal(result)
	if err != nil {
		return err
	}
	err = postgres.ORM(w.tx).Project.UpdateOneID(projectID).
		Where(entproject.TermExtractTokenEQ(token)).
		SetLastTermExtractHash(hash).
		SetLastTermExtractResult(encoded).
		ClearTermExtractToken().
		ClearTermExtractStartedAt().
		Exec(ctx)
	if entmodel.IsNotFound(err) {
		return &biz.Error{Code: biz.CodeConflict, Message: "Extraction was superseded"}
	}
	return err
}

// ExtractionState reads the chapter's claim and cached result under a row lock, together with the
// work's own bank and its enabled flag. Liveness is measured against the database clock.
func (w *automationWriter) ExtractionState(ctx context.Context, projectID int64, targetID int64) (automation.ExtractionState, error) {
	client := postgres.ORM(w.tx)
	state := automation.ExtractionState{}
	row, err := client.Project.Query().
		Where(entproject.IDEQ(projectID)).
		Select(entproject.FieldStatus, entproject.FieldTermExtractToken, entproject.FieldTermExtractStartedAt, entproject.FieldLastTermExtractHash, entproject.FieldLastTermExtractResult).
		ForUpdate().
		Only(ctx)
	if err != nil {
		return automation.ExtractionState{}, err
	}
	if row.Status == "archived" {
		return automation.ExtractionState{}, &biz.Error{Code: biz.CodeConflict, Message: "Project is archived"}
	}
	w.rememberProject(projectID, false)
	state.Token = row.TermExtractToken
	state.Hash = row.LastTermExtractHash
	if len(row.LastTermExtractResult) > 0 {
		result := automation.TermExtractionResult{}
		if err := json.Unmarshal(row.LastTermExtractResult, &result); err != nil {
			return automation.ExtractionState{}, err
		}
		state.Result = &result
	}
	var dbNow time.Time
	if err := w.tx.QueryRow(ctx, "SELECT now()").Scan(&dbNow); err != nil {
		return automation.ExtractionState{}, err
	}
	state.Running = state.Token != nil && row.TermExtractStartedAt != nil && row.TermExtractStartedAt.After(dbNow.Add(-3*time.Minute))
	chapter, err := client.ProjectDetail.Query().
		Where(projectdetail.IDEQ(projectID)).
		Select(projectdetail.FieldProjectSetID).
		Only(ctx)
	if err != nil {
		return automation.ExtractionState{}, err
	}
	base, err := client.TermBaseDetail.Query().
		Where(termbasedetail.ProjectSetIDEQ(chapter.ProjectSetID)).
		Only(ctx)
	if err != nil {
		return automation.ExtractionState{}, err
	}
	state.Base = baseValue(base)
	return state, nil
}

// TermInput covers saved originals and optional current translations, plus the shared bank.
func (w *automationWriter) TermInput(ctx context.Context, projectID int64, targetID int64, lock bool) (automation.TermExtractionInput, error) {
	client := postgres.ORM(w.tx)
	in := automation.TermExtractionInput{ProjectID: projectID, TargetID: targetID, Pairs: []automation.TermPair{}, Existing: automation.TermBankSnapshot{Terms: []automation.TermReference{}}}
	var archived bool
	var err error
	if lock {
		// Submission also updates the chapter's extraction cache. Take that write lock before
		// page locks so an admission cannot hold the chapter while waiting for one of our pages.
		archived, err = w.documentWriter.LockChapter(ctx, projectID)
	} else {
		archived, err = w.lockProject(ctx, projectID)
	}
	if err != nil {
		return automation.TermExtractionInput{}, err
	}
	if archived {
		return automation.TermExtractionInput{}, &biz.Error{Code: biz.CodeConflict, Message: "Project is archived"}
	}
	// The visible pages use the same canonical order as the project overview.
	pages, err := w.Pages(ctx, projectID, nil)
	if err != nil {
		return automation.TermExtractionInput{}, err
	}
	visible := make([]int64, 0, len(pages))
	pageOrder := make(map[int64]int, len(pages))
	for index, page := range pages {
		if page.ActiveVersionID != nil {
			pageOrder[*page.ActiveVersionID] = index
		}
	}
	if lock {
		// Every writer acquires file, version, source, then translation locks.
		// Sorting pages makes multi-page operations follow a stable order too.
		slices.SortFunc(pages, func(a editing.File, b editing.File) int { return cmp.Compare(a.ID, b.ID) })
	}
	for _, page := range pages {
		if page.ActiveVersionID == nil {
			continue
		}
		if lock {
			state, err := w.LockPage(ctx, *page.ActiveVersionID)
			if err != nil {
				return automation.TermExtractionInput{}, err
			}
			if state.File.ActiveVersionID == nil || *state.File.ActiveVersionID != state.Version.ID {
				continue
			}
		}
		visible = append(visible, *page.ActiveVersionID)
	}
	sourceQuery := client.Source.Query().Where(source.ProjectIDEQ(projectID), source.FileVersionIDIn(visible...), source.ArchivedEQ(false), source.RequirementEQ("required")).Order(source.ByID())
	if lock {
		sourceQuery = sourceQuery.ForUpdate()
	}
	sources, err := sourceQuery.All(ctx)
	if err != nil {
		return automation.TermExtractionInput{}, err
	}
	bySource := make(map[int64]*entmodel.Source, len(sources))
	ids := make([]int64, 0, len(sources))
	for _, row := range sources {
		bySource[row.ID] = row
		ids = append(ids, row.ID)
	}
	query := client.Translation.Query().Where(translation.TargetIDEQ(targetID), translation.ProjectIDEQ(projectID), translation.SourceIDIn(ids...), translation.ContentNEQ("")).Order(translation.ByCreatedAt(), translation.ByID())
	if lock {
		query = query.ForUpdate()
	}
	rows, err := query.All(ctx)
	if err != nil {
		return automation.TermExtractionInput{}, err
	}
	byTranslation := make(map[int64]*entmodel.Translation, len(rows))
	for _, row := range rows {
		byTranslation[row.SourceID] = row
	}
	for _, original := range sources {
		if strings.TrimSpace(original.Content) == "" {
			continue
		}
		pair := automation.TermPair{SourceID: original.ID, SourceTextVersion: original.TextVersion, Source: original.Content}
		if current := byTranslation[original.ID]; current != nil && current.SourceTextVersion == original.TextVersion && strings.TrimSpace(current.Content) != "" {
			pair.Target, pair.TranslationVersion = current.Content, current.Version
		}
		in.Pairs = append(in.Pairs, pair)
	}
	// Narrative order is independent of the stable ID order used to acquire locks.
	slices.SortFunc(in.Pairs, func(a, b automation.TermPair) int {
		first, second := bySource[a.SourceID], bySource[b.SourceID]
		if order := cmp.Compare(pageOrder[first.FileVersionID], pageOrder[second.FileVersionID]); order != 0 {
			return order
		}
		if order := cmp.Compare(first.OrderKey, second.OrderKey); order != 0 {
			return order
		}
		return cmp.Compare(first.ID, second.ID)
	})
	chapter, err := client.ProjectDetail.Query().
		Where(projectdetail.IDEQ(projectID)).
		Select(projectdetail.FieldProjectSetID).
		Only(ctx)
	if err != nil {
		return automation.TermExtractionInput{}, err
	}
	base, err := client.TermBaseDetail.Query().
		Where(termbasedetail.ProjectSetIDEQ(chapter.ProjectSetID)).
		Only(ctx)
	if err != nil {
		return automation.TermExtractionInput{}, err
	}
	value := baseValue(base)
	in.Existing.BaseID, in.Existing.Version = value.ID, value.Version
	terms, err := client.Term.Query().Where(term.TermBaseIDEQ(value.ID)).Order(term.BySource()).All(ctx)
	if err != nil {
		return automation.TermExtractionInput{}, err
	}
	for _, row := range terms {
		in.Existing.Terms = append(in.Existing.Terms, automation.TermReference{ID: row.ID, Source: row.Source, Target: row.Target, Tip: row.Tip, Version: row.Version})
	}
	return in, nil
}

// ClaimExtraction stamps this call's token with the database clock and reports it to the caller.
func (w *automationWriter) ClaimExtraction(ctx context.Context, projectID int64) (string, error) {
	token := rand.Text()
	err := postgres.ORM(w.tx).Project.UpdateOneID(projectID).
		SetTermExtractToken(token).
		Modify(func(b *entsql.UpdateBuilder) {
			b.Set(entproject.FieldTermExtractStartedAt, entsql.Expr("now()"))
		}).
		Exec(ctx)
	if err != nil {
		return "", err
	}
	return token, nil
}
