package terminology

import (
	"context"
	"errors"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"poncis/backend/internal/biz"
	"poncis/backend/internal/biz/terminology"
	"poncis/backend/internal/data/postgres"
	entmodel "poncis/backend/internal/data/postgres/ent"
	"poncis/backend/internal/data/postgres/ent/currentterm"
	"poncis/backend/internal/data/postgres/ent/membership"
	"poncis/backend/internal/data/postgres/ent/project"
	"poncis/backend/internal/data/postgres/ent/projectset"
	entterm "poncis/backend/internal/data/postgres/ent/term"
	"poncis/backend/internal/data/postgres/ent/termbase"
	"poncis/backend/internal/data/postgres/ent/termbasedetail"
)

type TermRepository struct{ db *pgxpool.Pool }
type termWriter struct {
	tx      pgx.Tx
	base    terminology.Base
	actorID int64
}

var _ terminology.Repository = (*TermRepository)(nil)
var _ terminology.Writer = (*termWriter)(nil)

func NewTermRepository(db *pgxpool.Pool) (*TermRepository, error) {
	if db == nil {
		return nil, errors.New("term repository requires a database pool")
	}
	return &TermRepository{db: db}, nil
}

// baseValue projects the shared bank view; the bank's language pair and revision are read-only.
func BaseValue(row *entmodel.TermBaseDetail) terminology.Base {
	return terminology.Base{
		ID:             row.ID,
		ProjectSetID:   row.ProjectSetID,
		SourceLanguage: row.SourceLanguage,
		TargetLanguage: row.TargetLanguage,
		Version:        row.Version,
	}
}

// termValue projects one current record from the current_term view.
func termValue(row *entmodel.CurrentTerm) terminology.Term {
	return terminology.Term{
		ID:                row.ID,
		TermBaseID:        row.TermBaseID,
		Source:            row.Source,
		Target:            row.Target,
		Tip:               row.Tip,
		Type:              row.Type,
		SourceProjectName: row.SourceProjectName,
		CreatedBy:         row.CreatedBy,
		CreatorName:       row.CreatorName,
		CreatedAt:         postgres.Time(row.CreatedAt),
	}
}

// revisionValue projects one append-only record from the term table.
func revisionValue(row *entmodel.Term) terminology.Term {
	return terminology.Term{
		ID:                row.ID,
		TermBaseID:        row.TermBaseID,
		Source:            row.Source,
		Target:            row.Target,
		Tip:               row.Tip,
		Type:              row.Type,
		SourceProjectName: row.SourceProjectName,
		CreatedBy:         row.CreatedBy,
		CreatorName:       row.CreatorName,
		CreatedAt:         postgres.Time(row.CreatedAt),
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
		return nil, postgres.StorageError(err)
	}
	values := make([]terminology.Base, 0, len(rows))
	for i := range rows {
		values = append(values, BaseValue(&rows[i]))
	}
	return values, nil
}

// BaseForSet reads the single bank of one work; the work is what names it.
func (r *TermRepository) BaseForSet(ctx context.Context, id int64) (terminology.Base, error) {
	row, err := postgres.ORM(r.db).TermBaseDetail.Query().Where(termbasedetail.ProjectSetIDEQ(id)).Only(ctx)
	if err != nil {
		return terminology.Base{}, postgres.StorageError(err)
	}
	return BaseValue(row), nil
}

// Base reads one bank by its own identifier.
func (r *TermRepository) Base(ctx context.Context, id int64) (terminology.Base, error) {
	row, err := postgres.ORM(r.db).TermBaseDetail.Query().Where(termbasedetail.IDEQ(id)).Only(ctx)
	if err != nil {
		return terminology.Base{}, postgres.StorageError(err)
	}
	return BaseValue(row), nil
}

// Term reads one current record. A record identifier is the current token of its natural group;
// an identifier that only names an older record is not found, so a stale edit cannot fork it.
func (r *TermRepository) Term(ctx context.Context, id int64) (terminology.Term, error) {
	row, err := postgres.ORM(r.db).CurrentTerm.Query().Where(currentterm.IDEQ(id)).Only(ctx)
	if err != nil {
		return terminology.Term{}, postgres.StorageError(err)
	}
	return termValue(row), nil
}

// Terms lists the current records of one bank newest first, using the same total order as its
// cursor. Historical records of a natural group are not current values and are never listed.
func (r *TermRepository) Terms(ctx context.Context, id int64, q terminology.Query) ([]terminology.Term, error) {
	query := postgres.ORM(r.db).CurrentTerm.Query().
		Where(currentterm.TermBaseIDEQ(id)).
		Order(currentterm.ByCreatedAt(entsql.OrderDesc()), currentterm.ByID(entsql.OrderDesc())).
		Limit(q.Limit)
	if q.After != nil {
		stamp := q.After.CreatedAt.UnixMilli()
		query = query.Where(currentterm.Or(
			currentterm.CreatedAtLT(stamp),
			currentterm.And(currentterm.CreatedAtEQ(stamp), currentterm.IDLT(q.After.ID)),
		))
	}
	rows, err := query.All(ctx)
	if err != nil {
		return nil, postgres.StorageError(err)
	}
	values := make([]terminology.Term, 0, len(rows))
	for _, row := range rows {
		values = append(values, termValue(row))
	}
	return values, nil
}

// Context reads the single shared bank of one project with all current terms. The visible-original
// matching happens in the client, so no page identity narrows this read.
func (r *TermRepository) Context(ctx context.Context, projectID int64) (terminology.TermContext, error) {
	snapshot, err := r.contextSnapshot(ctx, projectID)
	if err != nil {
		return terminology.TermContext{}, postgres.StorageError(err)
	}
	return snapshot, nil
}

func (r *TermRepository) contextSnapshot(ctx context.Context, projectID int64) (terminology.TermContext, error) {
	client := postgres.ORM(r.db)
	work, err := client.Project.Query().Where(project.IDEQ(projectID)).Select(project.FieldProjectSetID).Only(ctx)
	if err != nil {
		return terminology.TermContext{}, err
	}
	base, err := client.TermBaseDetail.Query().Where(termbasedetail.ProjectSetIDEQ(work.ProjectSetID)).Only(ctx)
	if err != nil {
		return terminology.TermContext{}, err
	}
	// One work owns exactly one shared bank; every project of it reads the same current rows.
	rows, err := client.CurrentTerm.Query().
		Where(currentterm.TermBaseIDEQ(base.ID)).
		Order(currentterm.ByCreatedAt(entsql.OrderDesc()), currentterm.ByID(entsql.OrderDesc())).
		All(ctx)
	if err != nil {
		return terminology.TermContext{}, err
	}
	terms := make([]terminology.Term, 0, len(rows))
	for _, row := range rows {
		terms = append(terms, termValue(row))
	}
	return terminology.TermContext{Base: BaseValue(base), Terms: terms}, nil
}

// Within locks the owning work and bank, reads the view through the same transaction and hands
// the bound writer to the command. No pool access and no second transaction happen inside.
func (r *TermRepository) Within(ctx context.Context, id int64, actorID int64, command func(terminology.Writer) error) error {
	return postgres.StorageError(postgres.InTx(ctx, r.db, func(tx pgx.Tx) error {
		writer, err := NewWriter(ctx, tx, id, actorID)
		if err != nil {
			return err
		}
		return command(writer)
	}))
}

// Every term writer protects the work's language pair before taking the bank's edit lock.
// In particular, the first term and an empty work's language change cannot both pass an
// empty-content check. The host is immutable, so reading its ID does not require a bank lock.
func NewWriter(ctx context.Context, tx pgx.Tx, id int64, actorID int64) (*termWriter, error) {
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
	return &termWriter{tx: tx, base: BaseValue(base), actorID: actorID}, nil
}

// Term loads one current record of this bank. The bank row is already locked, so every writer of
// the bank is serialized without locking term records themselves.
func (w *termWriter) Term(ctx context.Context, id int64) (terminology.Term, error) {
	row, err := postgres.ORM(w.tx).CurrentTerm.Query().
		Where(currentterm.IDEQ(id), currentterm.TermBaseIDEQ(w.base.ID)).
		Only(ctx)
	if err != nil {
		return terminology.Term{}, err
	}
	return termValue(row), nil
}

// All reads every current term of this bank inside the transaction the bank lock already
// serializes. Sources therefore describe exactly the values a new save may not overwrite.
func (w *termWriter) All(ctx context.Context) ([]terminology.Term, error) {
	return readAllTerms(ctx, w.tx, w.base.ID)
}

// SourceProjectName captures the chapter's name from this bank's own work. It is
// creation provenance, so later chapter renames or removal do not rewrite it.
func (w *termWriter) SourceProjectName(ctx context.Context, id int64) (string, error) {
	row, err := postgres.ORM(w.tx).Project.Query().
		Where(project.IDEQ(id), project.ProjectSetIDEQ(w.base.ProjectSetID)).
		Select(project.FieldName).
		Only(ctx)
	if entmodel.IsNotFound(err) {
		return "", &biz.Error{Code: biz.CodeInvalid, Message: "Source project does not belong to this term bank"}
	}
	if err != nil {
		return "", err
	}
	return row.Name, nil
}

// Add appends the first record of a natural group. The database owns creation time; the creator
// account is the real actor bound to the transaction, while the display name is supplied by the
// command and is never looked up again.
func (w *termWriter) Add(ctx context.Context, draft terminology.Draft, creatorName, sourceProjectName string) (terminology.Term, error) {
	return w.insert(ctx, terminology.Term{
		Source:            draft.Source,
		Target:            draft.Target,
		Tip:               draft.Tip,
		Type:              draft.Type,
		SourceProjectName: sourceProjectName,
		CreatorName:       creatorName,
	})
}

// Store appends another record to the same natural group. The previous record is left untouched,
// so the latest record stays current and every earlier value remains readable history.
func (w *termWriter) Store(ctx context.Context, term terminology.Term) (terminology.Term, error) {
	return w.insert(ctx, term)
}

// insert writes one append-only row, keeps the group's five newest records and reads the new row
// back so database-generated identity and creation time are returned without passing a bigint
// through the business layer. A missing actor leaves created_by NULL; it is never guessed.
func (w *termWriter) insert(ctx context.Context, value terminology.Term) (terminology.Term, error) {
	client := postgres.ORM(w.tx)
	if w.actorID > 0 {
		createdBy := w.actorID
		value.CreatedBy = &createdBy
	} else {
		value.CreatedBy = nil
	}
	row, err := client.Term.Create().
		SetTermBaseID(w.base.ID).
		SetSource(value.Source).
		SetTarget(value.Target).
		SetTip(value.Tip).
		SetType(value.Type).
		SetSourceProjectName(value.SourceProjectName).
		SetNillableCreatedBy(value.CreatedBy).
		SetCreatorName(value.CreatorName).
		Save(ctx)
	if err != nil {
		return terminology.Term{}, err
	}
	// Keep the newest five saved values of this exact natural key, matching the shared save
	// contract; nothing older is rewritten, only no longer retained.
	termTable := entsql.Table(entterm.Table)
	termTable.SetDialect(dialect.Postgres)
	keep := postgres.EntSelect(entterm.Table, termTable.C(entterm.FieldID))
	keep.Where(entsql.EQ(termTable.C(entterm.FieldTermBaseID), w.base.ID))
	keep.Where(entsql.EQ(termTable.C(entterm.FieldSource), value.Source))
	keep.OrderExpr(entsql.DescExpr(postgres.Column(termTable.C(entterm.FieldID))))
	keep.Limit(5)
	if _, err = client.Term.Delete().Where(
		entterm.TermBaseIDEQ(w.base.ID),
		entterm.SourceEQ(value.Source),
		func(selector *entsql.Selector) { selector.Where(entsql.NotIn(entterm.FieldID, keep)) },
	).Exec(ctx); err != nil {
		return terminology.Term{}, err
	}
	row, err = client.Term.Query().Where(entterm.IDEQ(row.ID)).Only(ctx)
	if err != nil {
		return terminology.Term{}, err
	}
	return revisionValue(row), nil
}

// Remove deletes the whole natural group of the term. Deleting only the latest record would let an
// older value become current again, so every record of the exact source is removed together.
func (w *termWriter) Remove(ctx context.Context, term terminology.Term) error {
	_, err := postgres.ORM(w.tx).Term.Delete().
		Where(entterm.TermBaseIDEQ(w.base.ID), entterm.SourceEQ(term.Source)).
		Exec(ctx)
	return err
}

// Touch advances the bank once and publishes one notification per project of the work in this
// same transaction. Notifications are delivered through the transaction's own pg_notify call; no
// outbox row, queue or cache is involved.
func (w *termWriter) Touch(ctx context.Context) error {
	client := postgres.ORM(w.tx)
	if err := client.TermBase.UpdateOneID(w.base.ID).
		AddVersion(1).
		Exec(ctx); err != nil {
		return err
	}
	projects, err := client.Project.Query().Where(project.ProjectSetIDEQ(w.base.ProjectSetID)).IDs(ctx)
	if err != nil {
		return err
	}
	for _, id := range projects {
		if err = postgres.Notify(ctx, w.tx, id, w.base.ID, "glossary"); err != nil {
			return err
		}
	}
	return nil
}

func readAllTerms(ctx context.Context, db postgres.DBTX, baseID int64) ([]terminology.Term, error) {
	rows, err := postgres.ORM(db).CurrentTerm.Query().Where(currentterm.TermBaseIDEQ(baseID)).Order(currentterm.ByID()).All(ctx)
	if err != nil {
		return nil, err
	}
	values := make([]terminology.Term, 0, len(rows))
	for _, row := range rows {
		values = append(values, termValue(row))
	}
	return values, nil
}
