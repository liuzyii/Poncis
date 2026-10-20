package importer

import (
	"slices"
	"testing"
)

func TestImportedSeniorMembersShareAdministratorRole(t *testing.T) {
	ctx, db := importTestDatabase(t)
	dir, manifest := fixture(t)
	data, m, err := Load(dir, manifest)
	if err != nil {
		t.Fatal(err)
	}
	data["User"][0]["email"] = m.SourceInstance + "@migration.test"
	data["User"] = append(data["User"], Document{"_id": "account2", "email": m.SourceInstance + "-2@migration.test", "name": "senior", "password_hash": "pbkdf2:sha256:260000$salt$hash"})
	data["TeamRole"] = []Document{
		{"_id": "admin1", "_name": "管理员", "system": true, "system_code": "admin", "level": float64(400), "permissions": []any{float64(1010)}},
		{"_id": "senior1", "group": "team1", "_name": "资深成员", "system": true, "system_code": "senior", "level": float64(300), "permissions": []any{float64(1)}},
	}
	data["TeamUserRelation"] = []Document{
		{"_id": "admin-member", "group": "team1", "user": "account1", "role": "admin1"},
		{"_id": "senior-member", "group": "team1", "user": "account2", "role": "senior1"},
	}
	m.PermissionMap = map[string][]string{"team:1010": knownTeamCapabilities}
	plan, err := Build(ctx, db, data, m)
	if err != nil {
		t.Fatal(err)
	}
	if plan.Blocked() {
		t.Fatal(plan.Report.Issues)
	}
	if err = plan.Apply(ctx); err != nil {
		t.Fatal(err)
	}
	teamID := plan.id("Team", "team1", "team")
	var members, distinctRoles, level, ordinaryPresets, seniors int
	if err = db.QueryRow(ctx, `SELECT count(*),count(DISTINCT m.role_id),min(r.management_level)
 FROM app.membership m JOIN app.role r ON r.id=m.role_id WHERE m.team_id=$1`, teamID).Scan(&members, &distinctRoles, &level); err != nil || members != 2 || distinctRoles != 1 || level != 400 {
		t.Fatalf("administrator mapping: members=%d roles=%d level=%d err=%v", members, distinctRoles, level, err)
	}
	if err = db.QueryRow(ctx, `SELECT count(*) FILTER(WHERE template_code IN ('admin','translator','proofreader','picture_editor','reader')),
 count(*) FILTER(WHERE template_code='senior') FROM app.role WHERE team_id=$1`, teamID).Scan(&ordinaryPresets, &seniors); err != nil || ordinaryPresets != 5 || seniors != 0 {
		t.Fatalf("presets=%d seniors=%d err=%v", ordinaryPresets, seniors, err)
	}
}

func TestCompleteTeamRolesStoresStandardPermissions(t *testing.T) {
	ctx, db := importTestDatabase(t)
	tx, err := db.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	var teamID int64
	if err = tx.QueryRow(ctx, `INSERT INTO app.team(name) VALUES('角色契约测试') RETURNING id`).Scan(&teamID); err != nil {
		t.Fatal(err)
	}
	if err = completeTeamRoles(ctx, tx, []int64{teamID}); err != nil {
		t.Fatal(err)
	}
	// Repeating completion must not duplicate presets or rewrite their permissions.
	if err = completeTeamRoles(ctx, tx, []int64{teamID}); err != nil {
		t.Fatal(err)
	}
	rows, err := tx.Query(ctx, `SELECT r.template_code, array_agg(rp.permission ORDER BY rp.permission)
 FROM app.role r JOIN app.role_permission rp ON rp.role_id=r.id WHERE r.team_id=$1 GROUP BY r.id`, teamID)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	codes := []string{}
	for rows.Next() {
		var code string
		var permissions []string
		if err = rows.Scan(&code, &permissions); err != nil {
			t.Fatal(err)
		}
		codes = append(codes, code)
		for _, permission := range permissions {
			if !slices.Contains(knownTeamCapabilities, permission) {
				t.Fatalf("%s has nonstandard permission %s", code, permission)
			}
		}
		if code == "translator" && (!slices.Contains(permissions, "translation.edit") || slices.Contains(permissions, "members.manage")) {
			t.Fatalf("translator permissions: %v", permissions)
		}
		if code == "admin" && len(permissions) != len(knownTeamCapabilities) {
			t.Fatalf("admin permissions: %v", permissions)
		}
		if code == "reader" && !slices.Equal(permissions, []string{"file.read", "project.read"}) {
			t.Fatalf("reader must stay read-only: %v", permissions)
		}
	}
	if err = rows.Err(); err != nil {
		t.Fatal(err)
	}
	slices.Sort(codes)
	if !slices.Equal(codes, []string{"admin", "picture_editor", "proofreader", "reader", "translator"}) {
		t.Fatalf("presets: %v", codes)
	}
}
