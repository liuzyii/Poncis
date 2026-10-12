package iam

import (
	"context"
	"errors"
)

// Initializer is bound to the owner's creation transaction. It cannot open a second transaction.
type Initializer interface {
	Scope() Scope
	CreateTemplate(context.Context, RoleTemplate) (int64, error)
	AssignCreator(context.Context, int64, int64) error
}

// InitializeScope creates the default roles of one scope and gives the creating account the creator
// role, all inside the transaction the caller already bound. It reads no identity and no
// authorization, and it offers no way to grant an arbitrary role.
func InitializeScope(ctx context.Context, initializer Initializer, creatorUserID int64, templates []RoleTemplate) error {
	scope := initializer.Scope()
	if err := scope.Validate(); err != nil {
		return err
	}
	var creatorRoleID int64
	for _, template := range templates {
		roleID, err := initializer.CreateTemplate(ctx, template)
		if err != nil {
			return err
		}
		if template.Code == "creator" {
			creatorRoleID = roleID
		}
	}
	if creatorRoleID == 0 {
		// A configuration fault: no empty role is invented and the whole creation rolls back.
		return errors.New("scope templates contain no creator role")
	}
	return initializer.AssignCreator(ctx, creatorUserID, creatorRoleID)
}
