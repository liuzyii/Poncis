package data

import (
	"context"
	"errors"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"poncis/backend/internal/biz/iam"
	entmodel "poncis/backend/internal/data/ent"
	"poncis/backend/internal/data/ent/membership"
	"poncis/backend/internal/data/ent/rolepermission"
	"poncis/backend/internal/data/ent/team"
	"poncis/backend/internal/data/postgres"
)

type TeamRepository struct{ db *pgxpool.Pool }
type teamWriter struct {
	tx    pgx.Tx
	value iam.Team
}

var _ iam.TeamRepository = (*TeamRepository)(nil)
var _ iam.TeamWriter = (*teamWriter)(nil)

func NewTeamRepository(db *pgxpool.Pool) (*TeamRepository, error) {
	if db == nil {
		return nil, errors.New("team repository requires a database pool")
	}
	return &TeamRepository{db: db}, nil
}

// teamValue projects the stored team.
func teamValue(row *entmodel.Team) iam.Team {
	return iam.Team{ID: row.ID, Name: row.Name, Description: row.Description, JoinPolicy: row.JoinPolicy, Version: row.Version}
}

// Teams lists teams by ascending identifier. A viewer who is not an administrator only sees teams
// where an active membership carries project reading, which is the existing visibility rule.
func (r *TeamRepository) Teams(ctx context.Context, q iam.TeamQuery) ([]iam.Team, error) {
	query := postgres.EntSelect(team.Table, team.Columns...).OrderBy(team.FieldID).Limit(q.Page.Limit)
	if q.Page.After != 0 {
		team.IDGT(q.Page.After)(query)
	}
	if !q.AllTeams {
		members := entsql.Table(membership.Table)
		grants := entsql.Table(rolepermission.Table)
		visible := entsql.Dialect(dialect.Postgres).Select(members.C(membership.FieldID)).From(members)
		visible.Join(grants)
		visible.OnP(entsql.ColumnsEQ(grants.C(rolepermission.FieldRoleID), members.C(membership.FieldRoleID)))
		visible.Where(entsql.And(
			entsql.EQ(members.C(membership.FieldUserID), q.ViewerID),
			entsql.EQ(members.C(membership.FieldActive), true),
			entsql.EQ(grants.C(rolepermission.FieldPermission), iam.ReadProject),
			entsql.ColumnsEQ(members.C(membership.FieldTeamID), query.C(team.FieldID)),
		))
		query.Where(entsql.Exists(visible))
	}
	rows, err := postgres.EntMany[entmodel.Team](ctx, r.db, query)
	if err != nil {
		return nil, storageError(err)
	}
	values := make([]iam.Team, 0, len(rows))
	for i := range rows {
		values = append(values, teamValue(&rows[i]))
	}
	return values, nil
}

// CurrentTeam resolves the working team. An administrator is not limited to their own memberships;
// anyone else chooses among their own active memberships, so an explicit selection filters the
// membership row rather than being ANDed onto the chosen team.
func (r *TeamRepository) CurrentTeam(ctx context.Context, viewer int64, selected int64, all bool) (iam.Team, error) {
	client := postgres.ORM(r.db)
	query := client.Team.Query().Order(team.ByID()).Limit(1)
	if selected != 0 {
		query = query.Where(team.IDEQ(selected))
	}
	if all {
		// An administrator is not limited to their own memberships. The lowest identifier wins,
		// which is what First expresses; Only would demand that exactly one team exists.
		row, err := query.First(ctx)
		if err != nil {
			return iam.Team{}, storageError(err)
		}
		return teamValue(row), nil
	}
	held := client.Membership.Query().
		Where(membership.UserIDEQ(viewer), membership.ActiveEQ(true), membership.TeamIDNotNil()).
		Order(membership.ByTeamID())
	if selected != 0 {
		held = held.Where(membership.TeamIDEQ(selected))
	}
	member, err := held.First(ctx)
	if err != nil {
		return iam.Team{}, storageError(err)
	}
	row, err := client.Team.Query().Where(team.IDEQ(*member.TeamID)).Only(ctx)
	if err != nil {
		return iam.Team{}, storageError(err)
	}
	return teamValue(row), nil
}

// Team reads one team; a missing row is not found.
func (r *TeamRepository) Team(ctx context.Context, id int64) (iam.Team, error) {
	row, err := postgres.ORM(r.db).Team.Query().Where(team.IDEQ(id)).Only(ctx)
	if err != nil {
		return iam.Team{}, storageError(err)
	}
	return teamValue(row), nil
}

// CreateTeam creates the team, its template roles with their permissions, and the creator's own
// membership in one real transaction. The templates are supplied by the application; a set without
// a creator role would leave the team without an owner, so it rolls the whole thing back.
func (r *TeamRepository) CreateTeam(ctx context.Context, creator int64, draft iam.TeamDraft, templates []iam.RoleTemplate) (iam.Team, error) {
	var created iam.Team
	err := postgres.InTx(ctx, r.db, func(tx pgx.Tx) error {
		client := postgres.ORM(tx)
		// The database owns defaults and triggers; only the mapped columns are written.
		row, err := client.Team.Create().
			SetName(draft.Name).
			SetDescription(draft.Description).
			Save(ctx)
		if err != nil {
			return err
		}
		row, err = client.Team.Query().Where(team.IDEQ(row.ID)).Only(ctx)
		if err != nil {
			return err
		}
		teamID := row.ID
		// The default roles and the creator's own membership come from the same scope
		// initialization the project scope uses, inside this very transaction.
		if err := iam.InitializeScope(ctx, &scopeInitializer{tx: tx, scope: iam.Scope{Kind: "team", ID: teamID}}, creator, templates); err != nil {
			return err
		}
		created = teamValue(row)
		return nil
	})
	if err != nil {
		return iam.Team{}, storageError(err)
	}
	return created, nil
}

// WithinTeam locks one team inside a real transaction and binds its writer to that transaction, so
// every write of one command happens on a single connection.
func (r *TeamRepository) WithinTeam(ctx context.Context, id int64, command func(iam.TeamWriter) error) error {
	return storageError(postgres.InTx(ctx, r.db, func(tx pgx.Tx) error {
		row, err := postgres.ORM(tx).Team.Query().Where(team.IDEQ(id)).ForUpdate().Only(ctx)
		if err != nil {
			return err
		}
		return command(&teamWriter{tx: tx, value: teamValue(row)})
	}))
}

func (w *teamWriter) Team() iam.Team { return w.value }

// Store writes the merged metadata once; the database increments the version and returns the row.
func (w *teamWriter) Store(ctx context.Context, value iam.Team) (iam.Team, error) {
	row, err := postgres.ORM(w.tx).Team.UpdateOneID(value.ID).
		SetName(value.Name).
		SetDescription(value.Description).
		AddVersion(1).
		Save(ctx)
	if err != nil {
		return iam.Team{}, err
	}
	return teamValue(row), nil
}
