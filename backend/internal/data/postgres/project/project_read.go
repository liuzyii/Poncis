package project

import (
	"context"
	"errors"

	entsql "entgo.io/ent/dialect/sql"
	"github.com/jackc/pgx/v5/pgxpool"

	"poncis/backend/internal/biz/iam"
	"poncis/backend/internal/biz/project"
	"poncis/backend/internal/data/postgres"
	entmodel "poncis/backend/internal/data/postgres/ent"
	"poncis/backend/internal/data/postgres/ent/membership"
	"poncis/backend/internal/data/postgres/ent/projectdetail"
	"poncis/backend/internal/data/postgres/ent/projectset"
	"poncis/backend/internal/data/postgres/ent/projectuseredit"
	"poncis/backend/internal/data/postgres/ent/rolepermission"
)

type ProjectRepository struct{ db *pgxpool.Pool }

var _ project.Reader = (*ProjectRepository)(nil)

// recentChapterRow is a query projection, never a business entity or schema.
type recentChapterRow struct {
	entmodel.ProjectDetail
	LastEditedAt int64 `db:"last_edited_at"`
}

func NewProjectRepository(db *pgxpool.Pool) (*ProjectRepository, error) {
	if db == nil {
		return nil, errors.New("project repository requires a database pool")
	}
	return &ProjectRepository{db: db}, nil
}

// workValue projects one work; the language pair and the team are required values.
func workValue(row *entmodel.ProjectSet) project.Work {
	return project.Work{
		ID:             row.ID,
		TeamID:         row.TeamID,
		Name:           row.Name,
		Description:    row.Description,
		SourceLanguage: row.SourceLanguage,
		TargetLanguage: row.TargetLanguage,
		Version:        row.Version,
	}
}

// chapterValue projects one chapter; the language pair is inherited from its work.
func chapterValue(row *entmodel.ProjectDetail) project.Chapter {
	return project.Chapter{
		ID:              row.ID,
		TeamID:          row.TeamID,
		ProjectSetID:    row.ProjectSetID,
		Name:            row.Name,
		Description:     row.Description,
		SourceLanguage:  row.SourceLanguage,
		TargetLanguage:  row.TargetLanguage,
		CollectionLabel: row.CollectionLabel,
		Status:          row.Status,
		CreatedAt:       postgres.Time(row.CreatedAt),
		Version:         row.Version,
	}
}

// recentChapterValue projects the joined ledger row. The same label answers as the work's name.
func recentChapterValue(row recentChapterRow) project.RecentChapter {
	return project.RecentChapter{Chapter: chapterValue(&row.ProjectDetail), ProjectSetName: row.CollectionLabel, LastEditedAt: postgres.Time(row.LastEditedAt)}
}

// chapterVisible applies the same ReadProject decision as IAM to a chapter selector. The parent
// team relation must be active, and an explicit project relation blocks inheritance even when
// revoked. This is a row visibility filter, not repeated authorization.
func chapterVisible(s *entsql.Selector, viewer int64) {
	projectID := s.C(projectdetail.FieldID)
	teamID := s.C(projectdetail.FieldTeamID)

	directMember := activePermissionMember(viewer, membership.FieldProjectID, projectID, iam.ReadProject)
	activeTeam := postgres.EntSelect(membership.Table, membership.FieldID)
	activeTeam.Where(entsql.And(
		entsql.EQ(activeTeam.C(membership.FieldUserID), viewer),
		entsql.ColumnsEQ(activeTeam.C(membership.FieldTeamID), teamID),
		entsql.EQ(activeTeam.C(membership.FieldActive), true),
	))

	// Any direct project relation at all, revoked included: it disables team inheritance.
	anyDirect := postgres.EntSelect(membership.Table, membership.FieldID)
	anyDirect.Where(entsql.And(
		entsql.EQ(anyDirect.C(membership.FieldUserID), viewer),
		entsql.ColumnsEQ(anyDirect.C(membership.FieldProjectID), projectID),
	))

	teamReader := activePermissionMember(viewer, membership.FieldTeamID, teamID, iam.ReadProject)

	s.Where(entsql.And(
		entsql.Exists(activeTeam),
		entsql.Or(
			entsql.Exists(directMember),
			entsql.And(entsql.Not(entsql.Exists(anyDirect)), entsql.Exists(teamReader)),
		),
	))
}

// activePermissionMember builds the common correlated membership/role grant query.
// scopeField is an Ent membership column, and scopeColumn belongs to the outer selector.
func activePermissionMember(viewer int64, scopeField, scopeColumn, permission string) *entsql.Selector {
	member := postgres.EntSelect(membership.Table, membership.FieldID)
	grant := postgres.EntSelect(rolepermission.Table, rolepermission.FieldRoleID)
	grant.Where(entsql.And(
		entsql.ColumnsEQ(grant.C(rolepermission.FieldRoleID), member.C(membership.FieldRoleID)),
		entsql.EQ(grant.C(rolepermission.FieldPermission), permission),
	))
	member.Where(entsql.And(
		entsql.EQ(member.C(membership.FieldUserID), viewer),
		entsql.ColumnsEQ(member.C(scopeField), scopeColumn),
		entsql.EQ(member.C(membership.FieldActive), true),
		entsql.Exists(grant),
	))
	return member
}

// Works lists works by ascending identifier. The explicit team always narrows the query, and an
// ordinary account only reaches teams it is currently an active member of.
func (r *ProjectRepository) Works(ctx context.Context, q project.ListQuery) ([]project.Work, error) {
	query := postgres.ORM(r.db).ProjectSet.Query().Order(projectset.ByID()).Limit(q.Page.Limit)
	if q.Page.After != 0 {
		query = query.Where(projectset.IDGT(q.Page.After))
	}
	if q.TeamID != 0 {
		query = query.Where(projectset.TeamIDEQ(q.TeamID))
	}
	if !q.Admin {
		query = query.Where(func(s *entsql.Selector) {
			member := postgres.EntSelect(membership.Table, membership.FieldID)
			member.Where(entsql.And(
				entsql.EQ(member.C(membership.FieldUserID), q.ViewerID),
				entsql.EQ(member.C(membership.FieldActive), true),
				entsql.ColumnsEQ(member.C(membership.FieldTeamID), s.C(projectset.FieldTeamID)),
			))
			s.Where(entsql.Exists(member))
		})
	}
	rows, err := query.All(ctx)
	if err != nil {
		return nil, postgres.StorageError(err)
	}
	values := make([]project.Work, 0, len(rows))
	for _, row := range rows {
		values = append(values, workValue(row))
	}
	return values, nil
}

// Work reads one work; a missing row is not found.
func (r *ProjectRepository) Work(ctx context.Context, id int64) (project.Work, error) {
	row, err := postgres.ORM(r.db).ProjectSet.Query().Where(projectset.IDEQ(id)).Only(ctx)
	if err != nil {
		return project.Work{}, postgres.StorageError(err)
	}
	return workValue(row), nil
}

// Chapters lists the readable chapters by ascending identifier. Readability is part of the query,
// so the page boundary only ever moves over rows the viewer may actually read.
func (r *ProjectRepository) Chapters(ctx context.Context, q project.ListQuery) ([]project.Chapter, error) {
	query := postgres.ORM(r.db).ProjectDetail.Query().Order(projectdetail.ByID()).Limit(q.Page.Limit)
	if q.Page.After != 0 {
		query = query.Where(projectdetail.IDGT(q.Page.After))
	}
	if q.TeamID != 0 {
		query = query.Where(projectdetail.TeamIDEQ(q.TeamID))
	}
	if !q.Admin {
		query = query.Where(func(s *entsql.Selector) { chapterVisible(s, q.ViewerID) })
	}
	rows, err := query.All(ctx)
	if err != nil {
		return nil, postgres.StorageError(err)
	}
	values := make([]project.Chapter, 0, len(rows))
	for _, row := range rows {
		values = append(values, chapterValue(row))
	}
	return values, nil
}

// Chapter reads one chapter; a missing row is not found.
func (r *ProjectRepository) Chapter(ctx context.Context, id int64) (project.Chapter, error) {
	row, err := postgres.ORM(r.db).ProjectDetail.Query().Where(projectdetail.IDEQ(id)).Only(ctx)
	if err != nil {
		return project.Chapter{}, postgres.StorageError(err)
	}
	return chapterValue(row), nil
}

// Recent reads the caller's own most recently edited chapters of one team in a single projection
// query: the ledger names the viewer, and readability is part of that same query.
func (r *ProjectRepository) Recent(ctx context.Context, q project.RecentQuery) ([]project.RecentChapter, error) {
	ledger := entsql.Table(projectuseredit.Table)
	query := postgres.EntSelect(projectdetail.Table)
	query.Join(ledger)
	query.On(ledger.C(projectuseredit.FieldProjectID), query.C(projectdetail.FieldID))
	editedAt := ledger.C(projectuseredit.FieldLastEditedAt)
	columns := query.Columns(
		projectdetail.FieldID,
		projectdetail.FieldTeamID,
		projectdetail.FieldProjectSetID,
		projectdetail.FieldName,
		projectdetail.FieldDescription,
		projectdetail.FieldSourceLanguage,
		projectdetail.FieldTargetLanguage,
		projectdetail.FieldCollectionLabel,
		projectdetail.FieldStatus,
		projectdetail.FieldCreatedAt,
		projectdetail.FieldVersion,
	)
	columns = append(columns, editedAt)
	query.Select(columns...)
	query.OrderBy(entsql.Desc(editedAt), entsql.Desc(ledger.C(projectuseredit.FieldProjectID))).Limit(10)
	projectdetail.And(
		projectdetail.TeamIDEQ(q.TeamID),
		projectdetail.StatusNEQ("archived"),
	)(query)
	// The ledger is the joined table, so it is filtered through its own alias.
	query.Where(entsql.EQ(ledger.C(projectuseredit.FieldUserID), q.ViewerID))
	if !q.Admin {
		// The very same predicate the lists use, applied to this query's own selector.
		chapterVisible(query, q.ViewerID)
	}
	rows, err := postgres.EntMany[recentChapterRow](ctx, r.db, query)
	if err != nil {
		return nil, postgres.StorageError(err)
	}
	values := make([]project.RecentChapter, 0, len(rows))
	for _, row := range rows {
		values = append(values, recentChapterValue(row))
	}
	return values, nil
}
