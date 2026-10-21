package iam

import (
	"testing"
	"time"

	"poncis/backend/internal/biz/iam"
)

func TestContributorProjectionKeepsOverridesAndTeamRoleContext(t *testing.T) {
	const projectID int64 = 10
	stamp := time.Date(2026, 10, 11, 0, 0, 0, 0, time.UTC)
	active, inactive := true, false
	memberID, roleID, version := int64(20), int64(30), int64(4)
	projectRole, teamRole := "project proofreader", "team translator"
	row := contributorRow{UserID: 40, Name: "historical account", Email: "historical@example.invalid", Disabled: true, IsPlaceholder: true, LastEditedAt: stamp.UnixMilli()}
	value := contributorValue(row, projectID)
	if value.Membership != nil || value.TeamActive || value.RoleName != "" || value.Email != row.Email || !value.Disabled || !value.IsPlaceholder || !value.LastEditedAt.Equal(stamp) {
		t.Fatal("departed contributor was filtered or acquired membership", value)
	}
	row.TeamActive, row.TeamRoleName = &active, &teamRole
	value = contributorValue(row, projectID)
	if !value.TeamActive || value.RoleName != teamRole || value.Membership != nil {
		t.Fatal("inherited team role acquired an explicit override", value)
	}
	row.ProjectMemberID, row.ProjectRoleID, row.ProjectActive, row.ProjectVersion, row.ProjectRoleName = &memberID, &roleID, &active, &version, &projectRole
	value = contributorValue(row, projectID)
	if value.RoleName != projectRole || value.Membership == nil || value.Membership.Scope != (iam.Scope{Kind: "project", ID: projectID}) || value.Membership.UserID != row.UserID || value.Membership.Version != version {
		t.Fatal("active override lost role or exact membership context", value)
	}
	row.TeamActive = &inactive
	value = contributorValue(row, projectID)
	if value.RoleName != teamRole || value.TeamActive || value.Membership == nil || !value.Membership.Active {
		t.Fatal("revoked team retained an effective project role or lost its stored override", value)
	}
	row.ProjectActive, row.TeamActive = &inactive, &inactive
	value = contributorValue(row, projectID)
	if value.RoleName != teamRole || value.TeamActive || value.Membership == nil || value.Membership.Active || value.Membership.ID != memberID {
		t.Fatal("inactive override disappeared or changed historical contributor", value)
	}
	row.Email = ""
	if value := contributorValue(row, projectID); value.Email != "" {
		t.Fatal("empty placeholder email was invented", value.Email)
	}
}
