package data

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5/pgxpool"

	"poncis/backend/internal/biz"
	"poncis/backend/internal/biz/iam"
	entmodel "poncis/backend/internal/data/ent"
	"poncis/backend/internal/data/ent/commentdetail"
	"poncis/backend/internal/data/ent/membership"
	"poncis/backend/internal/data/ent/page"
	"poncis/backend/internal/data/ent/projectdetail"
	"poncis/backend/internal/data/ent/projectset"
	"poncis/backend/internal/data/ent/role"
	"poncis/backend/internal/data/ent/roledetail"
	"poncis/backend/internal/data/ent/sourcedetail"
	"poncis/backend/internal/data/ent/team"
	"poncis/backend/internal/data/ent/term"
	"poncis/backend/internal/data/ent/termbase"
	"poncis/backend/internal/data/ent/translation"
	"poncis/backend/internal/data/postgres"
)

type AccessRepository struct{ db postgres.DBTX }

func NewAccessRepository(db *pgxpool.Pool) (*AccessRepository, error) {
	if db == nil {
		return nil, errors.New("access repository requires a database pool")
	}
	return &AccessRepository{db: db}, nil
}

// Resolve reports the scope that really owns a resource; a missing row is not found, and a purely
// personal asset is refused rather than attached to an invented project.
func (r *AccessRepository) Resolve(ctx context.Context, resource iam.Resource) (iam.Scope, error) {
	scope, err := r.resolve(ctx, resource)
	if err != nil {
		return iam.Scope{}, storageError(err)
	}
	return scope, nil
}

// resolve reads the ownership of one resource. Every branch names the resource it reads; no table
// name ever comes from the request.
func (r *AccessRepository) resolve(ctx context.Context, resource iam.Resource) (iam.Scope, error) {
	client := postgres.ORM(r.db)
	switch resource.Kind {
	case iam.ResourceSource:
		// A line has no stored project column; its project is the page's project, which the
		// detail view derives.
		row, err := client.SourceDetail.Query().Where(sourcedetail.IDEQ(resource.ID)).Select(sourcedetail.FieldProjectID).Only(ctx)
		if err != nil {
			return iam.Scope{}, err
		}
		return iam.Scope{Kind: "project", ID: row.ProjectID}, nil
	case iam.ResourceComment:
		// A note belongs to the project of the page its source belongs to; the detail view
		// derives that ownership through the source and its page.
		row, err := client.CommentDetail.Query().Where(commentdetail.IDEQ(resource.ID)).Select(commentdetail.FieldProjectID).Only(ctx)
		if err != nil {
			return iam.Scope{}, err
		}
		return iam.Scope{Kind: "project", ID: row.ProjectID}, nil
	case iam.ResourceTranslation:
		// A saved translation is one append-only record; its project comes from the source it
		// belongs to, never from a copied project column.
		row, err := client.Translation.Query().Where(translation.IDEQ(resource.ID)).Select(translation.FieldSourceID).Only(ctx)
		if err != nil {
			return iam.Scope{}, err
		}
		original, err := client.SourceDetail.Query().Where(sourcedetail.IDEQ(row.SourceID)).Select(sourcedetail.FieldProjectID).Only(ctx)
		if err != nil {
			return iam.Scope{}, err
		}
		return iam.Scope{Kind: "project", ID: original.ProjectID}, nil
	case iam.ResourcePage:
		row, err := client.Page.Query().Where(page.IDEQ(resource.ID)).Select(page.FieldProjectID).Only(ctx)
		if err != nil {
			return iam.Scope{}, err
		}
		return iam.Scope{Kind: "project", ID: row.ProjectID}, nil
	case iam.ResourceProjectSet:
		row, err := client.ProjectSet.Query().Where(projectset.IDEQ(resource.ID)).Select(projectset.FieldTeamID).Only(ctx)
		if err != nil {
			return iam.Scope{}, err
		}
		return iam.Scope{Kind: "team", ID: row.TeamID}, nil
	case iam.ResourceTeam:
		// A team names itself; the row must really exist.
		row, err := client.Team.Query().Where(team.IDEQ(resource.ID)).Select(team.FieldID).Only(ctx)
		if err != nil {
			return iam.Scope{}, err
		}
		return iam.Scope{Kind: "team", ID: row.ID}, nil
	case iam.ResourceRole:
		// A role carries exactly one parent column, and that parent is the scope that owns it.
		row, err := client.Role.Query().
			Where(role.IDEQ(resource.ID)).
			Select(role.FieldTeamID, role.FieldProjectID).
			Only(ctx)
		if err != nil {
			return iam.Scope{}, err
		}
		switch {
		case row.TeamID != nil:
			return iam.Scope{Kind: "team", ID: *row.TeamID}, nil
		case row.ProjectID != nil:
			return iam.Scope{Kind: "project", ID: *row.ProjectID}, nil
		}
		return iam.Scope{}, &biz.Error{Code: biz.CodeInvalid, Message: "Role has no scope"}
	case iam.ResourceProject:
		// A project names itself; the row must really exist.
		row, err := client.ProjectDetail.Query().Where(projectdetail.IDEQ(resource.ID)).Select(projectdetail.FieldID).Only(ctx)
		if err != nil {
			return iam.Scope{}, err
		}
		return iam.Scope{Kind: "project", ID: row.ID}, nil
	case iam.ResourceTermBase:
		row, err := client.TermBase.Query().Where(termbase.IDEQ(resource.ID)).Select(termbase.FieldProjectSetID).Only(ctx)
		if err != nil {
			return iam.Scope{}, err
		}
		return r.workScope(ctx, row.ProjectSetID)
	case iam.ResourceTerm:
		row, err := client.Term.Query().Where(term.IDEQ(resource.ID)).Select(term.FieldTermBaseID).Only(ctx)
		if err != nil {
			return iam.Scope{}, err
		}
		base, err := client.TermBase.Query().Where(termbase.IDEQ(row.TermBaseID)).Select(termbase.FieldProjectSetID).Only(ctx)
		if err != nil {
			return iam.Scope{}, err
		}
		return r.workScope(ctx, base.ProjectSetID)
	default:
		return iam.Scope{}, &biz.Error{Code: biz.CodeInvalid, Message: "Unsupported resource kind"}
	}
}

// workScope turns a work into the team that owns it.
func (r *AccessRepository) workScope(ctx context.Context, projectSetID int64) (iam.Scope, error) {
	row, err := postgres.ORM(r.db).ProjectSet.Query().
		Where(projectset.IDEQ(projectSetID)).
		Select(projectset.FieldTeamID).
		Only(ctx)
	if err != nil {
		return iam.Scope{}, err
	}
	return iam.Scope{Kind: "team", ID: row.TeamID}, nil
}

// Grants reads the actor's direct and parent-team facts for one entry decision. Project snapshots
// always include the actual owning team's relation, even when a stored project override exists.
func (r *AccessRepository) Grants(ctx context.Context, actorID int64, scope iam.Scope) (iam.GrantSnapshot, error) {
	snapshot, err := r.grants(ctx, actorID, scope)
	if err != nil {
		return iam.GrantSnapshot{}, storageError(err)
	}
	return snapshot, nil
}

func (r *AccessRepository) grants(ctx context.Context, actorID int64, scope iam.Scope) (iam.GrantSnapshot, error) {
	direct, err := r.grant(ctx, actorID, scope)
	if err != nil {
		return iam.GrantSnapshot{}, err
	}
	snapshot := iam.GrantSnapshot{Direct: direct}
	if scope.Kind != "project" {
		return snapshot, nil
	}
	project, err := postgres.ORM(r.db).ProjectDetail.Query().
		Where(projectdetail.IDEQ(scope.ID)).
		Select(projectdetail.FieldTeamID).
		Only(ctx)
	if err != nil {
		return iam.GrantSnapshot{}, err
	}
	team, err := r.grant(ctx, actorID, iam.Scope{Kind: "team", ID: project.TeamID})
	if err != nil {
		return iam.GrantSnapshot{}, err
	}
	snapshot.Team = team
	return snapshot, nil
}

// grant reads one membership and the role it points at. No relation to the scope is an ordinary
// answer; a membership whose role row is gone is a storage inconsistency, not a permission answer.
func (r *AccessRepository) grant(ctx context.Context, actorID int64, scope iam.Scope) (iam.Grant, error) {
	client := postgres.ORM(r.db)
	query := client.Membership.Query().Where(membership.UserIDEQ(actorID))
	if scope.Kind == "team" {
		query = query.Where(membership.TeamIDEQ(scope.ID))
	} else {
		query = query.Where(membership.ProjectIDEQ(scope.ID))
	}
	member, err := query.Only(ctx)
	if err != nil {
		if entmodel.IsNotFound(err) {
			return iam.Grant{}, nil
		}
		return iam.Grant{}, err
	}
	role, err := client.RoleDetail.Query().Where(roledetail.IDEQ(member.RoleID)).Only(ctx)
	if err != nil {
		return iam.Grant{}, fmt.Errorf("membership %d references role %d: %w", member.ID, member.RoleID, err)
	}
	return iam.Grant{
		Exists:      true,
		Active:      member.Active,
		Permissions: []string(role.Permissions),
		Level:       role.ManagementLevel,
	}, nil
}
