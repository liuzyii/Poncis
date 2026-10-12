package data

import (
	"context"
	"errors"
	"strings"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"poncis/backend/internal/biz"
	"poncis/backend/internal/biz/terminology"
	entmodel "poncis/backend/internal/data/ent"
	"poncis/backend/internal/data/ent/file"
	"poncis/backend/internal/data/ent/membership"
	"poncis/backend/internal/data/ent/project"
	"poncis/backend/internal/data/ent/projectset"
	"poncis/backend/internal/data/ent/source"
	"poncis/backend/internal/data/ent/target"
	entterm "poncis/backend/internal/data/ent/term"
	"poncis/backend/internal/data/ent/termbase"
	"poncis/backend/internal/data/ent/termbasedetail"
	"poncis/backend/internal/data/postgres"
)

type TermRepository struct{ db *pgxpool.Pool }
type termWriter struct {
	tx   pgx.Tx
	base terminology.Base
}

var _ terminology.Repository = (*TermRepository)(nil)
var _ terminology.Writer = (*termWriter)(nil)

func NewTermRepository(db *pgxpool.Pool) (*TermRepository, error) {
	if db == nil {
		return nil, errors.New("term repository requires a database pool")
	}
	return &TermRepository{db: db}, nil
}

// baseValue projects the shared bank view.
func baseValue(row *entmodel.TermBaseDetail) terminology.Base {
	return terminology.Base{
		ID:             row.ID,
		ProjectSetID:   row.ProjectSetID,
		SourceLanguage: row.SourceLanguage,
		TargetLanguage: row.TargetLanguage,
		EditTime:       row.EditTime,
		Version:        row.Version,
	}
}

// termValue projects one stored term.
func termValue(row *entmodel.Term) terminology.Term {
	return terminology.Term{
		ID:             row.ID,
		TermBaseID:     row.TermBaseID,
		Source:         row.Source,
		Target:         row.Target,
		Tip:            row.Tip,
		Origin:         row.Origin,
		LastEditorName: row.LastEditorName,
		EditTime:       row.EditTime,
		CreatedAt:      row.CreatedAt,
		Version:        row.Version,
	}
}

// Bases lists shared banks by ascending identifier. The bank is reachable through the work that
// owns it, so the visibility rule is a correlated subquery on project_sets: the viewer must be an
// active member of that team unless the caller is an administrator, and narrowing to one team does
// not bypass the same relation.
func (r *TermRepository) Bases(ctx context.Context, q terminology.BaseQuery) ([]terminology.Base, error) {
	query := postgres.EntSelect(termbasedetail.Table, termbasedetail.Columns...).
		OrderBy(termbasedetail.FieldID).
		Limit(q.Page.Limit)
	if q.Page.After != 0 {
		termbasedetail.IDGT(q.Page.After)(query)
	}
	sets := entsql.Table(projectset.Table)
	owned := entsql.Dialect(dialect.Postgres).Select(sets.C(projectset.FieldID)).From(sets)
	owned.Where(entsql.ColumnsEQ(sets.C(projectset.FieldID), query.C(termbasedetail.FieldProjectSetID)))
	restrictToMember := func() {
		members := entsql.Table(membership.Table)
		owned.Join(members)
		owned.OnP(entsql.ColumnsEQ(members.C(membership.FieldTeamID), sets.C(projectset.FieldTeamID)))
		owned.Where(entsql.And(
			entsql.EQ(members.C(membership.FieldUserID), q.ViewerID),
			entsql.EQ(members.C(membership.FieldActive), true),
		))
	}
	scoped := false
	switch {
	case q.TeamID != 0:
		owned.Where(entsql.EQ(sets.C(projectset.FieldTeamID), q.TeamID))
		scoped = true
		if !q.AllTeams {
			restrictToMember()
		}
	case !q.AllTeams:
		restrictToMember()
		scoped = true
	}
	if scoped {
		query.Where(entsql.Exists(owned))
	}
	rows, err := postgres.EntMany[entmodel.TermBaseDetail](ctx, r.db, query)
	if err != nil {
		return nil, storageError(err)
	}
	values := make([]terminology.Base, 0, len(rows))
	for i := range rows {
		values = append(values, baseValue(&rows[i]))
	}
	return values, nil
}

// BaseForSet reads the single bank of one work; the work is what names it.
func (r *TermRepository) BaseForSet(ctx context.Context, id int64) (terminology.Base, error) {
	row, err := postgres.ORM(r.db).TermBaseDetail.Query().Where(termbasedetail.ProjectSetIDEQ(id)).Only(ctx)
	if err != nil {
		return terminology.Base{}, storageError(err)
	}
	return baseValue(row), nil
}

// Base reads one bank by its own identifier.
func (r *TermRepository) Base(ctx context.Context, id int64) (terminology.Base, error) {
	row, err := postgres.ORM(r.db).TermBaseDetail.Query().Where(termbasedetail.IDEQ(id)).Only(ctx)
	if err != nil {
		return terminology.Base{}, storageError(err)
	}
	return baseValue(row), nil
}

// Term reads one term, which is what names the bank an edit belongs to.
func (r *TermRepository) Term(ctx context.Context, id int64) (terminology.Term, error) {
	row, err := postgres.ORM(r.db).Term.Query().Where(entterm.IDEQ(id)).Only(ctx)
	if err != nil {
		return terminology.Term{}, storageError(err)
	}
	return termValue(row), nil
}

// Terms lists one bank newest first, using the same total order as its cursor.
func (r *TermRepository) Terms(ctx context.Context, id int64, q terminology.Query) ([]terminology.Term, error) {
	query := postgres.ORM(r.db).Term.Query().
		Where(entterm.TermBaseIDEQ(id)).
		Order(entterm.ByCreatedAt(entsql.OrderDesc()), entterm.ByID(entsql.OrderDesc())).
		Limit(q.Limit)
	if q.After != nil {
		query = query.Where(entterm.Or(
			entterm.CreatedAtLT(q.After.CreatedAt),
			entterm.And(entterm.CreatedAtEQ(q.After.CreatedAt), entterm.IDLT(q.After.ID)),
		))
	}
	rows, err := query.All(ctx)
	if err != nil {
		return nil, storageError(err)
	}
	values := make([]terminology.Term, 0, len(rows))
	for _, row := range rows {
		values = append(values, termValue(row))
	}
	return values, nil
}

// All reads every term of one bank, which a merge compares its proposals against.
func (r *TermRepository) All(ctx context.Context, id int64) ([]terminology.Term, error) {
	values, err := readAllTerms(ctx, r.db, id)
	return values, storageError(err)
}

// Context reads the bank of one project together with the terms of one page's live text. The
// target must belong to the project, and a requested file must belong to it too.
func (r *TermRepository) Context(ctx context.Context, projectID int64, targetID int64, fileID int64) (terminology.ContextSnapshot, error) {
	snapshot, err := r.contextSnapshot(ctx, projectID, targetID, fileID)
	if err != nil {
		return terminology.ContextSnapshot{}, storageError(err)
	}
	return snapshot, nil
}

func (r *TermRepository) contextSnapshot(ctx context.Context, projectID int64, targetID int64, fileID int64) (terminology.ContextSnapshot, error) {
	client := postgres.ORM(r.db)
	// The target must belong to this project: a target of another project has no bank here.
	belongs, err := client.Target.Query().Where(target.IDEQ(targetID), target.ProjectIDEQ(projectID)).Exist(ctx)
	if err != nil {
		return terminology.ContextSnapshot{}, err
	}
	if !belongs {
		return terminology.ContextSnapshot{}, &biz.Error{Code: biz.CodeNotFound, Message: "Resource not found"}
	}
	work, err := client.Project.Query().Where(project.IDEQ(projectID)).Select(project.FieldProjectSetID).Only(ctx)
	if err != nil {
		return terminology.ContextSnapshot{}, err
	}
	base, err := client.TermBaseDetail.Query().Where(termbasedetail.ProjectSetIDEQ(work.ProjectSetID)).Only(ctx)
	if err != nil {
		return terminology.ContextSnapshot{}, err
	}
	// One work owns exactly one shared bank; every project of it reads the same rows.
	rows, err := client.Term.Query().
		Where(entterm.TermBaseIDEQ(base.ID)).
		Order(entterm.ByCreatedAt(entsql.OrderDesc()), entterm.ByID(entsql.OrderDesc())).
		All(ctx)
	if err != nil {
		return terminology.ContextSnapshot{}, err
	}
	terms := make([]terminology.Term, 0, len(rows))
	for _, row := range rows {
		terms = append(terms, termValue(row))
	}
	snapshot := terminology.ContextSnapshot{Base: baseValue(base), Terms: terms}
	if fileID == 0 {
		return snapshot, nil
	}
	page, err := client.File.Query().
		Where(file.IDEQ(fileID)).
		Select(file.FieldProjectID, file.FieldActiveVersionID).
		Only(ctx)
	if err != nil {
		return terminology.ContextSnapshot{}, err
	}
	if page.ProjectID != projectID {
		return terminology.ContextSnapshot{}, &biz.Error{Code: biz.CodeInvalid, Message: "File is outside the project"}
	}
	// The reference is the live text of that page in reading order; a page without an active
	// version simply has no text yet.
	reference := ""
	if page.ActiveVersionID != nil {
		lines, err := client.Source.Query().
			Where(source.FileVersionIDEQ(*page.ActiveVersionID), source.ArchivedEQ(false)).
			Order(source.ByOrderKey(), source.ByID()).
			All(ctx)
		if err != nil {
			return terminology.ContextSnapshot{}, err
		}
		parts := make([]string, 0, len(lines))
		for _, line := range lines {
			parts = append(parts, line.Content)
		}
		reference = strings.Join(parts, "\n")
	}
	snapshot.Reference = reference
	snapshot.FilterPage = true
	return snapshot, nil
}

// Within locks the owning work and bank, reads the view through the same transaction and hands
// the bound writer to the command. No pool access and no second transaction happen inside.
func (r *TermRepository) Within(ctx context.Context, id int64, command func(terminology.Writer) error) error {
	return storageError(postgres.InTx(ctx, r.db, func(tx pgx.Tx) error {
		writer, err := newTermWriter(ctx, tx, id)
		if err != nil {
			return err
		}
		return command(writer)
	}))
}

// Every term writer protects the work's language pair before taking the bank's edit lock.
// In particular, the first term and an empty work's language change cannot both pass an
// empty-content check. The host is immutable, so reading its ID does not require a bank lock.
func newTermWriter(ctx context.Context, tx pgx.Tx, id int64) (*termWriter, error) {
	client := postgres.ORM(tx)
	host, err := client.TermBase.Query().Where(termbase.IDEQ(id)).Select(termbase.FieldProjectSetID).Only(ctx)
	if err != nil {
		return nil, err
	}
	if _, err := client.ProjectSet.Query().Where(projectset.IDEQ(host.ProjectSetID)).Select(projectset.FieldID).ForShare().Only(ctx); err != nil {
		return nil, err
	}
	if _, err := client.TermBase.Query().Where(termbase.IDEQ(id)).ForUpdate().Only(ctx); err != nil {
		return nil, err
	}
	base, err := client.TermBaseDetail.Query().Where(termbasedetail.IDEQ(id)).Only(ctx)
	if err != nil {
		return nil, err
	}
	return &termWriter{tx: tx, base: baseValue(base)}, nil
}

func (w *termWriter) Base() terminology.Base { return w.base }

// Term loads and locks one term of this bank; a term of another bank is not found here.
func (w *termWriter) Term(ctx context.Context, id int64) (terminology.Term, error) {
	row, err := postgres.ORM(w.tx).Term.Query().
		Where(entterm.IDEQ(id), entterm.TermBaseIDEQ(w.base.ID)).
		ForUpdate().
		Only(ctx)
	if err != nil {
		return terminology.Term{}, err
	}
	return termValue(row), nil
}

// All reads every term of this bank inside the transaction the bank lock already serializes.
func (w *termWriter) All(ctx context.Context) ([]terminology.Term, error) {
	return readAllTerms(ctx, w.tx, w.base.ID)
}

// Add stores one term; the database owns version, edit time and creation time.
func (w *termWriter) Add(ctx context.Context, draft terminology.Draft, origin int, editor string) (terminology.Term, error) {
	client := postgres.ORM(w.tx)
	row, err := client.Term.Create().
		SetTermBaseID(w.base.ID).
		SetSource(draft.Source).
		SetTarget(draft.Target).
		SetTip(draft.Tip).
		SetOrigin(origin).
		SetLastEditorName(editor).
		Save(ctx)
	if err != nil {
		return terminology.Term{}, err
	}
	row, err = client.Term.Query().Where(entterm.IDEQ(row.ID)).Only(ctx)
	if err != nil {
		return terminology.Term{}, err
	}
	stored := termValue(row)
	if err := w.recordHistory(ctx, stored); err != nil {
		return terminology.Term{}, err
	}
	return stored, nil
}

// Store rewrites the text, the tip and the byline, advances the version once and lets the database
// stamp the edit time. Origin, creation time and the bank are not part of this write.
func (w *termWriter) Store(ctx context.Context, term terminology.Term) (terminology.Term, error) {
	row, err := postgres.ORM(w.tx).Term.UpdateOneID(term.ID).
		SetSource(term.Source).
		SetTarget(term.Target).
		SetTip(term.Tip).
		SetLastEditorName(term.LastEditorName).
		AddVersion(1).
		Modify(func(b *entsql.UpdateBuilder) { b.Set(entterm.FieldEditTime, entsql.Expr("now()")) }).
		Save(ctx)
	if err != nil {
		return terminology.Term{}, err
	}
	stored := termValue(row)
	if err := w.recordHistory(ctx, stored); err != nil {
		return terminology.Term{}, err
	}
	return stored, nil
}

// Remove deletes one term; the expected version was already checked against the locked row.
func (w *termWriter) Remove(ctx context.Context, term terminology.Term) error {
	return postgres.ORM(w.tx).Term.DeleteOneID(term.ID).Exec(ctx)
}

// Touch advances the bank once and notifies every project of the work with a single bulk insert.
func (w *termWriter) Touch(ctx context.Context) error {
	client := postgres.ORM(w.tx)
	if err := client.TermBase.UpdateOneID(w.base.ID).
		AddVersion(1).
		Modify(func(b *entsql.UpdateBuilder) { b.Set(termbase.FieldEditTime, entsql.Expr("now()")) }).
		Exec(ctx); err != nil {
		return err
	}
	projects, err := client.Project.Query().Where(project.ProjectSetIDEQ(w.base.ProjectSetID)).IDs(ctx)
	if err != nil {
		return err
	}
	if len(projects) == 0 {
		return nil
	}
	notices := make([]*entmodel.OutboxCreate, 0, len(projects))
	for _, id := range projects {
		notices = append(notices, client.Outbox.Create().
			SetProjectID(id).
			SetObjectID(w.base.ID).
			SetKind("glossary"))
	}
	return client.Outbox.CreateBulk(notices...).Exec(ctx)
}

func readAllTerms(ctx context.Context, db postgres.DBTX, baseID int64) ([]terminology.Term, error) {
	rows, err := postgres.ORM(db).Term.Query().Where(entterm.TermBaseIDEQ(baseID)).Order(entterm.ByID()).All(ctx)
	if err != nil {
		return nil, err
	}
	values := make([]terminology.Term, 0, len(rows))
	for _, row := range rows {
		values = append(values, termValue(row))
	}
	return values, nil
}
