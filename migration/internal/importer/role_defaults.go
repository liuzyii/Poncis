package importer

import (
	"context"
	"encoding/json"

	"github.com/jackc/pgx/v5"
)

// CompleteProjectRoles fills presets the legacy snapshot did not instantiate because nobody used
// them. Existing roles, their permissions and every membership are kept exactly as imported.
// These are the five working roles of Poncis; creation-owner roles remain legacy identities.
func CompleteProjectRoles(ctx context.Context, tx pgx.Tx, projectIDs []int64) error {
	if len(projectIDs) == 0 {
		return nil
	}
	_, err := tx.Exec(ctx, completeRolesSQL, "project", projectIDs, roleDefaults("project"))
	return err
}

func completeTeamRoles(ctx context.Context, tx pgx.Tx, teamIDs []int64) error {
	if len(teamIDs) == 0 {
		return nil
	}
	_, err := tx.Exec(ctx, completeRolesSQL, "team", teamIDs, roleDefaults("team"))
	return err
}

// Team roles use the same explicit project capabilities; administrator also creates projects.
func roleDefaults(scope string) string {
	type preset struct {
		Code        string   `json:"code"`
		Name        string   `json:"name"`
		Level       int      `json:"level"`
		Permissions []string `json:"permissions"`
	}
	roles := []preset{
		{"admin", "管理员", 400, append([]string{}, knownProjectCapabilities...)},
		{"translator", "翻译", 200, []string{"project.read", "file.read", "source.edit", "translation.edit", "comment.edit_own", "translation.prefill", "file.export"}},
		{"proofreader", "校对", 200, []string{"project.read", "file.read", "source.edit", "translation.edit", "translation.select", "translation.prefill", "file.export", "comment.edit_own", "comment.edit_others"}},
		{"picture_editor", "嵌字", 200, []string{"project.read", "file.read", "source.edit", "file.export"}},
		{"reader", "读者", 100, []string{"project.read", "file.read"}},
	}
	if scope == "team" {
		roles[0].Permissions = append(roles[0].Permissions, "project.create")
	}
	// This fixed projection contains only strings, integers and slices; JSON encoding cannot fail.
	raw, _ := json.Marshal(roles)
	return string(raw)
}

const completeRolesSQL = `WITH templates AS (
    SELECT * FROM jsonb_to_recordset($3::jsonb) AS t(code text, name text, level integer, permissions jsonb)
), inserted AS (
    INSERT INTO app.roles(scope, team_id, project_id, template_code, name, management_level)
    SELECT $1, CASE WHEN $1 = 'team' THEN p.id END, CASE WHEN $1 = 'project' THEN p.id END, t.code, t.name, t.level
    FROM unnest($2::bigint[]) AS p(id) CROSS JOIN templates t
    ON CONFLICT DO NOTHING
    RETURNING id, template_code
)
INSERT INTO app.role_permissions(role_id, permission)
SELECT r.id, permission
FROM inserted r JOIN templates t ON t.code = r.template_code
CROSS JOIN LATERAL jsonb_array_elements_text(t.permissions) AS permission`
