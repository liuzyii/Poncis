package iam

import (
	"strings"
	"testing"
)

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
