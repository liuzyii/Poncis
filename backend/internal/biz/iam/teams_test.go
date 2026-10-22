package iam

import (
	"slices"
	"strings"
	"testing"
)

func TestTeamMetadataKeepsLiteralTextAndCharacterLimits(t *testing.T) {
	for _, tc := range []struct {
		draft TeamDraft
		valid bool
	}{
		{TeamDraft{Name: "  Team  ", Description: "description"}, true},
		{TeamDraft{Name: " \n\t"}, false},
		{TeamDraft{Name: strings.Repeat("字", 200)}, true},
		{TeamDraft{Name: strings.Repeat("字", 201)}, false},
		{TeamDraft{Name: "valid", Description: strings.Repeat("x", 10001)}, false},
	} {
		original := tc.draft
		if (tc.draft.Validate() == nil) != tc.valid || original != tc.draft {
			t.Fatal("metadata changed or character limit ignored")
		}
	}
}

func TestTeamDefaultRolesCarryTheSameProjectCapabilities(t *testing.T) {
	team, project := RoleTemplates("team"), RoleTemplates("project")
	codes := []string{"reader", "picture_editor", "translator", "proofreader", "admin", "creator"}
	if len(team) != len(codes) || len(project) != len(codes) {
		t.Fatal("default roles omitted a project profession", team, project)
	}
	for i, code := range codes {
		if team[i].Code != code || project[i].Code != code {
			t.Fatal("default role template changed", i, team[i].Code, project[i].Code)
		}
		for _, permission := range team[i].Permissions {
			if !slices.Contains(DefaultPermissions("team"), permission) {
				t.Fatal("team role permission is not accepted by its scope", code, permission)
			}
		}
		if i < 4 && !slices.Equal(team[i].Permissions, project[i].Permissions) {
			t.Fatal("profession changed when inherited from a team", code)
		}
		snapshot := GrantSnapshot{Team: Grant{Exists: true, Active: true, Permissions: team[i].Permissions, Level: team[i].Level}}
		inherited, level := snapshot.Permissions(Scope{Kind: "project", ID: 10})
		if level != team[i].Level || slices.Contains(inherited, CreateProject) {
			t.Fatal("inheritance changed the team level or included team creation", code, level, inherited)
		}
		for _, permission := range DefaultPermissions("project") {
			if slices.Contains(inherited, permission) != slices.Contains(team[i].Permissions, permission) {
				t.Fatal("project did not inherit its standard team permission", code, permission)
			}
		}
	}
}
func TestRoleTemplatesAreIndependentApplicationValues(t *testing.T) {
	for _, kind := range []string{"team", "project"} {
		original := RoleTemplates(kind)
		if len(original) < 4 {
			t.Fatal("templates omitted", kind)
		}
		creator := original[len(original)-1]
		if creator.Code != "creator" || creator.Level != 500 {
			t.Fatal("creator policy changed")
		}
		firstPermission := original[0].Permissions[0]
		original[0].Permissions[0] = "injected"
		original[0].Name = "changed"
		fresh := RoleTemplates(kind)
		if fresh[0].Name == "changed" || fresh[0].Permissions[0] != firstPermission {
			t.Fatal("template shares mutable values")
		}
	}
	if RoleTemplates("unsupported") == nil || len(RoleTemplates("unsupported")) != 0 {
		t.Fatal("unknown template should be an empty set")
	}
}

func TestDisplayMetadataLimitsCountUnicodeCharacters(t *testing.T) {
	for _, character := range []string{"a", "中", "🙂"} {
		t.Run(character, func(t *testing.T) {
			team := TeamDraft{Name: strings.Repeat(character, 200), Description: strings.Repeat(character, 10000)}
			if err := team.Validate(); err != nil {
				t.Fatal("valid team metadata rejected", err)
			}
			for _, field := range []string{"name", "description"} {
				oversized := team
				if field == "name" {
					oversized.Name += character
				} else {
					oversized.Description += character
				}
				if err := oversized.Validate(); err == nil {
					t.Fatal("oversized team metadata accepted", field)
				}
			}
			name := strings.Repeat(character, 100)
			if err := ValidateAccount(name, "user@example.test"); err != nil {
				t.Fatal("valid account display name rejected", err)
			}
			if err := ValidateAccount(name+character, "user@example.test"); err == nil {
				t.Fatal("oversized account display name accepted")
			}
			role := RoleDraft{Name: name, ManagementLevel: 1}
			scope, capabilities := Scope{Kind: "team", ID: 1}, Capabilities{ManagementLevel: 2}
			if err := role.Validate(scope, capabilities); err != nil {
				t.Fatal("valid role display name rejected", err)
			}
			role.Name += character
			if err := role.Validate(scope, capabilities); err == nil {
				t.Fatal("oversized role display name accepted")
			}
		})
	}
}
