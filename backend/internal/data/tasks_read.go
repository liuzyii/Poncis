package data

import (
	"context"
	"errors"
	"slices"
	"sort"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"

	"poncis/backend/internal/biz"
	"poncis/backend/internal/biz/iam"
	"poncis/backend/internal/biz/tasks"
	entmembership "poncis/backend/internal/data/ent/membership"
	entprojectdetail "poncis/backend/internal/data/ent/projectdetail"
	entroledetail "poncis/backend/internal/data/ent/roledetail"
	entteam "poncis/backend/internal/data/ent/team"
	"poncis/backend/internal/data/postgres"
)

type TaskRepository struct {
	db    postgres.DBTX
	pool  *pgxpool.Pool
	queue *river.Client[pgx.Tx]
}

var _ tasks.Repository = (*TaskRepository)(nil)

func NewTaskRepository(pool *pgxpool.Pool, queue *river.Client[pgx.Tx]) (*TaskRepository, error) {
	if pool == nil {
		return nil, errors.New("task records require a database")
	}
	value := &TaskRepository{db: pool, pool: pool, queue: queue}
	return value, nil
}

// dataTable returns an aliased builder table already bound to PostgreSQL, so its
// C method yields the double-quoted qualified identifier the query nodes accept.
func dataTable(name, alias string) *entsql.SelectTable {
	table := entsql.Table(name).As(alias)
	table.SetDialect(dialect.Postgres)
	return table
}

// dataColumn returns one qualified column of an already chosen table alias. It
// never accepts caller input: every alias and column here is builder-owned.
func dataColumn(alias, column string) string {
	return dataTable(alias, alias).C(column)
}

// dataJSONBigInt projects one task target field from an expanded JSON row as the
// bigint identity type used by the concrete tables.
// capabilitiesQuery captures team inheritance and project overrides in one
// statement, including revoked overrides.
func capabilitiesQuery(actorID, teamID int64) *entsql.Selector {
	team := dataTable(entteam.Table, "t")
	project := dataTable(entprojectdetail.Table, "p")
	teamMember := dataTable(entmembership.Table, "tm")
	teamRole := dataTable(entroledetail.Table, "tr")
	projectMember := dataTable(entmembership.Table, "pm")
	projectRole := dataTable(entroledetail.Table, "pr")
	query := entsql.Dialect(dialect.Postgres).Select().From(team)
	query.LeftJoin(project).OnP(entsql.ColumnsEQ(project.C(entprojectdetail.FieldTeamID), team.C(entteam.FieldID)))
	query.LeftJoin(teamMember).OnP(entsql.And(
		entsql.ColumnsEQ(teamMember.C(entmembership.FieldTeamID), team.C(entteam.FieldID)),
		entsql.EQ(teamMember.C(entmembership.FieldUserID), actorID),
	))
	query.LeftJoin(teamRole).OnP(entsql.ColumnsEQ(teamRole.C(entroledetail.FieldID), teamMember.C(entmembership.FieldRoleID)))
	query.LeftJoin(projectMember).OnP(entsql.And(
		entsql.ColumnsEQ(projectMember.C(entmembership.FieldProjectID), project.C(entprojectdetail.FieldID)),
		entsql.EQ(projectMember.C(entmembership.FieldUserID), actorID),
	))
	query.LeftJoin(projectRole).OnP(entsql.ColumnsEQ(projectRole.C(entroledetail.FieldID), projectMember.C(entmembership.FieldRoleID)))
	query.AppendSelectExprAs(postgres.Call(postgres.Coalesce, postgres.Column(project.C(entprojectdetail.FieldID)), int64(0)), "project_id")
	query.AppendSelectExprAs(entsql.NotNull(teamMember.C(entmembership.FieldID)), "team_exists")
	query.AppendSelectExprAs(postgres.Call(postgres.Coalesce, postgres.Column(teamMember.C(entmembership.FieldActive)), false), "team_active")
	query.AppendSelectExprAs(postgres.Call(postgres.Coalesce, postgres.Column(teamRole.C(entroledetail.FieldPermissions)), []string{}), "team_permissions")
	query.AppendSelectExprAs(postgres.Call(postgres.Coalesce, postgres.Column(teamRole.C(entroledetail.FieldManagementLevel)), int64(0)), "team_level")
	query.AppendSelectExprAs(entsql.NotNull(projectMember.C(entmembership.FieldID)), "project_exists")
	query.AppendSelectExprAs(postgres.Call(postgres.Coalesce, postgres.Column(projectMember.C(entmembership.FieldActive)), false), "project_active")
	query.AppendSelectExprAs(postgres.Call(postgres.Coalesce, postgres.Column(projectRole.C(entroledetail.FieldPermissions)), []string{}), "project_permissions")
	query.AppendSelectExprAs(postgres.Call(postgres.Coalesce, postgres.Column(projectRole.C(entroledetail.FieldManagementLevel)), int64(0)), "project_level")
	query.Where(entsql.EQ(team.C(entteam.FieldID), teamID))
	return query
}

// Capabilities captures team inheritance and project overrides in one statement,
// including revoked overrides. No project-by-project permission reads follow it.
func (r *TaskRepository) Capabilities(ctx context.Context, actor biz.Actor, teamID int64) (tasks.Access, error) {
	type row struct {
		ProjectID          int64    `db:"project_id"`
		TeamExists         bool     `db:"team_exists"`
		TeamActive         bool     `db:"team_active"`
		TeamPermissions    []string `db:"team_permissions"`
		TeamLevel          int      `db:"team_level"`
		ProjectExists      bool     `db:"project_exists"`
		ProjectActive      bool     `db:"project_active"`
		ProjectPermissions []string `db:"project_permissions"`
		ProjectLevel       int      `db:"project_level"`
	}
	rows, err := postgres.EntMany[row](ctx, r.db, capabilitiesQuery(actor.ID, teamID))
	if err != nil {
		return tasks.Access{}, storageError(err)
	}
	if len(rows) == 0 {
		return tasks.Access{}, &biz.Error{Code: biz.CodeNotFound, Message: "Team not found"}
	}
	if !actor.Admin && (!rows[0].TeamExists || !rows[0].TeamActive) {
		return tasks.Access{}, &biz.Error{Code: biz.CodeForbidden, Message: "Permission denied"}
	}
	access := tasks.Access{Actor: actor, TeamID: teamID, Projects: map[int64]tasks.Permissions{}}
	for _, value := range rows {
		if value.ProjectID == 0 {
			continue
		}
		permissions := iam.DefaultPermissions("project")
		if !actor.Admin {
			grants := iam.GrantSnapshot{
				Team:   iam.Grant{Exists: value.TeamExists, Active: value.TeamActive, Permissions: value.TeamPermissions, Level: value.TeamLevel},
				Direct: iam.Grant{Exists: value.ProjectExists, Active: value.ProjectActive, Permissions: value.ProjectPermissions, Level: value.ProjectLevel},
			}
			permissions, _ = grants.Permissions(iam.Scope{Kind: "project", ID: value.ProjectID})
		}
		access.Projects[value.ProjectID] = tasks.Permissions{Read: slices.Contains(permissions, iam.ReadProject) && slices.Contains(permissions, iam.ReadPage), Source: slices.Contains(permissions, iam.EditSource),
			Translation: slices.Contains(permissions, iam.EditTranslation), Prefill: slices.Contains(permissions, iam.Prefill),
			Manage: slices.Contains(permissions, iam.ManageProject), Export: slices.Contains(permissions, iam.Export)}
	}
	return access, nil
}

// workRunStatusPredicate matches the aggregate execution state of tasks.State
// after the whole-group counts are known. It is applied before pagination and total.
func workRunStatusPredicate(status string, records *entsql.SelectTable) *entsql.Predicate {
	running := entsql.GT(records.C(tasks.StatusRunning), 0)
	queued := entsql.GT(records.C(tasks.StatusQueued), 0)
	failed := entsql.GT(records.C(tasks.StatusFailed), 0)
	cancelled := entsql.GT(records.C(tasks.StatusCancelled), 0)
	stopped := entsql.IsTrue(records.C("stopped"))
	idle := entsql.And(entsql.EQ(records.C(tasks.StatusQueued), 0), entsql.EQ(records.C(tasks.StatusRunning), 0))
	switch status {
	case tasks.StatusRunning:
		return running
	case tasks.StatusQueued:
		return entsql.And(queued, entsql.EQ(records.C(tasks.StatusRunning), 0))
	case tasks.StatusFailed:
		return entsql.And(failed, idle, entsql.IsFalse(records.C("stopped")))
	case tasks.StatusSucceeded:
		return entsql.And(
			entsql.EQ(records.C(tasks.StatusQueued), 0),
			entsql.EQ(records.C(tasks.StatusRunning), 0),
			entsql.EQ(records.C(tasks.StatusFailed), 0),
			entsql.EQ(records.C(tasks.StatusCancelled), 0),
			entsql.IsFalse(records.C("stopped")),
		)
	case tasks.StatusCancelled:
		return entsql.And(idle, entsql.Or(stopped, entsql.And(cancelled, entsql.EQ(records.C(tasks.StatusFailed), 0))))
	default:
		return entsql.False()
	}
}

type groupRead struct {
	Group            tasks.Group `json:"group"`
	ProjectIDs       []jsonID    `json:"project_ids"`
	Stopped          bool        `json:"stopped"`
	RetryableFailure bool        `json:"retryable_failure"`
}

// taskGroupRow is one row of a group page joined to the always-present count probe.
// Every group column stays nullable because an empty page still reports totals.
func taskLimit(limit int) int {
	switch {
	case limit <= 0:
		return 50
	case limit > 500:
		return 500
	default:
		return limit
	}
}

// taskVisibleProjects validates the request and reports the readable projects as
// one database scope argument; no per-group permission read follows it.
func taskVisibleProjects(access tasks.Access, filter tasks.Filter) ([]int64, error) {
	if filter.TeamID != 0 && filter.TeamID != access.TeamID {
		return nil, &biz.Error{Code: biz.CodeForbidden, Message: "Permission denied"}
	}
	if filter.After < 0 {
		return nil, postgres.ErrInvalid("Invalid task cursor")
	}
	visible := make([]int64, 0, len(access.Projects))
	for id, permission := range access.Projects {
		if permission.Read {
			visible = append(visible, id)
		}
	}
	sort.Slice(visible, func(i, j int) bool { return visible[i] < visible[j] })
	return visible, nil
}

func (g groupRead) facts() tasks.GroupFacts {
	ids := make([]int64, len(g.ProjectIDs))
	for i, id := range g.ProjectIDs {
		ids[i] = int64(id)
	}
	return tasks.GroupFacts{ProjectIDs: ids, Stopped: g.Stopped, RetryableFailure: g.RetryableFailure}
}

func rowInt64(value *int64) int64 {
	if value == nil {
		return 0
	}
	return *value
}

func rowInt(value *int) int {
	if value == nil {
		return 0
	}
	return *value
}

func rowString(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}

func rowBool(value *bool) bool {
	if value == nil {
		return false
	}
	return *value
}

func (r *TaskRepository) List(ctx context.Context, access tasks.Access, filter tasks.Filter) (tasks.Page, error) {
	return r.listWork(ctx, access, filter)
}

func (r *TaskRepository) Detail(ctx context.Context, access tasks.Access, id int64, filter tasks.Filter) (tasks.Detail, error) {
	return r.detailWork(ctx, access, id, filter)
}

func (r *TaskRepository) Scope(ctx context.Context, id int64) (tasks.GroupScope, error) {
	return r.scopeWork(ctx, id)
}
