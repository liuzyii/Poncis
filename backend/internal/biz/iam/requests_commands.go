package iam

import (
	"context"
	"errors"
	"slices"
	"time"

	"poncis/backend/internal/biz"
)

type MembershipSubject struct {
	ID            int64
	Disabled      bool
	IsPlaceholder bool
	NeedsReset    bool
}
type RequestGrantor struct {
	Subject MembershipSubject
	Admin   bool
	Grants  GrantSnapshot
}
type SettingsCommand struct {
	Policy          string
	ExpectedVersion int64
}
type InvitationCommand struct {
	UserID int64
	RoleID int64
}
type RequestDecision struct {
	ID              int64
	Decision        string
	RoleID          *int64
	ExpectedVersion int64
}
type RequestWriter interface {
	Now() time.Time
	Settings(context.Context) (JoinSettings, error)
	StoreSettings(context.Context, JoinSettings) (JoinSettings, error)
	Role(context.Context, int64) (Role, error)
	DefaultReaderRole(context.Context) (Role, error)
	Member(context.Context, int64) (*Membership, error)
	StoreMember(context.Context, int64, int64, bool, *Membership) (Membership, error)
	ClosePendingForMember(context.Context, int64) error
	Subject(context.Context, int64) (MembershipSubject, error)
	Grantor(context.Context, int64) (RequestGrantor, error)
	Request(context.Context, int64) (MembershipRequest, error)
	Create(context.Context, string, int64, int64, *int64) (MembershipRequest, error)
	Decide(context.Context, MembershipRequest, string, *int64) (MembershipRequest, error)
}
type RequestCommands interface {
	WithinRequest(context.Context, Scope, func(RequestWriter) error) error
}
type RequestCommandService struct{ repository RequestCommands }

func NewRequestCommandService(repository RequestCommands) (*RequestCommandService, error) {
	if repository == nil {
		return nil, errors.New("membership request commands require a repository")
	}
	return &RequestCommandService{repository: repository}, nil
}

// Eligible reports whether an account can hold a membership at all.
func (s MembershipSubject) Eligible() bool {
	return s.ID > 0 && !s.Disabled && !s.IsPlaceholder && !s.NeedsReset
}

// Capabilities is the authority a stored grantor still has right now: an administrator holds the
// scope's own set, anyone else needs the member management capability in the same snapshot.
func (g RequestGrantor) Capabilities(scope Scope) (Capabilities, bool) {
	if !g.Subject.Eligible() {
		return Capabilities{}, false
	}
	if g.Admin {
		return administratorCapabilities(scope), true
	}
	return g.Grants.capability(scope, ManageMembers)
}

// DecisionNeedsManagement is the entry policy of one decision, decided from the request record:
// an applicant withdraws their own application, an invitee accepts or declines their invitation,
// and team management can withdraw outgoing invitations or approve/reject applications.
func DecisionNeedsManagement(actor biz.Actor, request MembershipRequest, decision string) (bool, error) {
	switch decision {
	case "withdraw":
		if request.Kind == "invitation" {
			return true, nil
		}
		if actor.ID == request.UserID {
			return false, nil
		}
		return false, &biz.Error{Code: biz.CodeForbidden, Message: "Permission denied"}
	case "reject":
		if request.Kind == "invitation" {
			if actor.ID != request.UserID {
				return false, &biz.Error{Code: biz.CodeForbidden, Message: "Only the recipient can decline an invitation"}
			}
			return false, nil
		}
		if actor.ID == request.UserID {
			return false, &biz.Error{Code: biz.CodeConflict, Reason: "self_request", Message: "Withdraw your own application instead of rejecting it"}
		}
		return true, nil
	case "accept":
		if request.Kind == "invitation" {
			if actor.ID != request.UserID {
				return false, &biz.Error{Code: biz.CodeForbidden, Message: "Permission denied"}
			}
			return false, nil
		}
		if actor.ID == request.UserID {
			return false, &biz.Error{Code: biz.CodeConflict, Reason: "self_request", Message: "You cannot approve your own application"}
		}
		return true, nil
	}
	return false, &biz.Error{Code: biz.CodeInvalid, Message: "Invalid decision"}
}

// requestRecipient checks the account that would receive the membership. An inactive relation of
// this scope is returned so the decision can revive it instead of inserting a second row.
func requestRecipient(ctx context.Context, w RequestWriter, userID int64) (*Membership, error) {
	subject, err := w.Subject(ctx, userID)
	if err != nil {
		return nil, err
	}
	if !subject.Eligible() {
		return nil, &biz.Error{Code: biz.CodeConflict, Reason: "account_ineligible", Message: "This account cannot join"}
	}
	current, err := w.Member(ctx, userID)
	if err != nil {
		return nil, err
	}
	if current != nil && current.Active {
		return nil, &biz.Error{Code: biz.CodeConflict, Reason: "already_member", Message: "This account is already a member"}
	}
	return current, nil
}

// Settings writes the join policy of one scope. A missing row is the documented first write, which
// starts at version zero; afterwards the stored version decides.
func (s *RequestCommandService) Settings(ctx context.Context, scope Scope, in SettingsCommand) (JoinSettings, error) {
	if err := ValidateJoinScope(scope); err != nil {
		return JoinSettings{}, err
	}
	if in.Policy != "closed" && in.Policy != "approval" && in.Policy != "open" {
		return JoinSettings{}, &biz.Error{Code: biz.CodeInvalid, Message: "Invalid join policy"}
	}
	if in.ExpectedVersion < 0 {
		return JoinSettings{}, &biz.Error{Code: biz.CodeInvalid, Message: "expected_version is required"}
	}
	var stored JoinSettings
	err := s.repository.WithinRequest(ctx, scope, func(w RequestWriter) error {
		current, err := w.Settings(ctx)
		if err != nil {
			return err
		}
		if current.Version != in.ExpectedVersion {
			return &biz.Error{Code: biz.CodeConflict, Message: "Join settings version changed"}
		}
		next := current
		next.Scope = scope
		next.Policy = in.Policy
		stored, err = w.StoreSettings(ctx, next)
		return err
	})
	if err != nil {
		return JoinSettings{}, err
	}
	return stored, nil
}

// Invite stores an invitation for another account. The entry already decided the caller's
// capabilities, so the role is only checked against that trusted snapshot.
func (s *RequestCommandService) Invite(ctx context.Context, actor biz.Actor, scope Scope, capabilities Capabilities, in InvitationCommand) (MembershipRequest, error) {
	if err := ValidateJoinScope(scope); err != nil {
		return MembershipRequest{}, err
	}
	if in.UserID == actor.ID {
		return MembershipRequest{}, &biz.Error{Code: biz.CodeConflict, Reason: "self_request", Message: "You cannot invite yourself"}
	}
	var created MembershipRequest
	err := s.repository.WithinRequest(ctx, scope, func(w RequestWriter) error {
		role, err := w.Role(ctx, in.RoleID)
		if err != nil {
			return err
		}
		if err = capabilities.ValidateGrant(role, true); err != nil {
			return err
		}
		if _, err = requestRecipient(ctx, w, in.UserID); err != nil {
			return err
		}
		created, err = w.Create(ctx, "invitation", in.UserID, actor.ID, &in.RoleID)
		return err
	})
	if err != nil {
		return MembershipRequest{}, err
	}
	return created, nil
}

// Apply admits the caller by the host's current join policy. Closed refuses; approval creates a
// pending application; open grants the default reader role immediately in the same transaction and
// withdraws this account's other pending requests so no stale application survives the join.
func (s *RequestCommandService) Apply(ctx context.Context, actor biz.Actor, scope Scope) (JoinResult, error) {
	if err := ValidateJoinScope(scope); err != nil {
		return JoinResult{}, err
	}
	var result JoinResult
	err := s.repository.WithinRequest(ctx, scope, func(w RequestWriter) error {
		settings, err := w.Settings(ctx)
		if err != nil {
			return err
		}
		switch settings.Policy {
		case "closed":
			return &biz.Error{Code: biz.CodeConflict, Reason: "join_closed", Message: "This scope is not accepting members"}
		case "approval":
			if _, err = requestRecipient(ctx, w, actor.ID); err != nil {
				return err
			}
			created, err := w.Create(ctx, "application", actor.ID, actor.ID, nil)
			if err != nil {
				return err
			}
			result = JoinResult{Request: &created}
			return nil
		case "open":
			current, err := requestRecipient(ctx, w, actor.ID)
			if err != nil {
				return err
			}
			role, err := w.DefaultReaderRole(ctx)
			if err != nil {
				return err
			}
			if _, err = w.StoreMember(ctx, actor.ID, role.ID, true, current); err != nil {
				return err
			}
			if err = w.ClosePendingForMember(ctx, actor.ID); err != nil {
				return err
			}
			result = JoinResult{Joined: true}
			return nil
		default:
			return &biz.Error{Code: biz.CodeConflict, Reason: "join_closed", Message: "This scope is not accepting members"}
		}
	})
	if err != nil {
		return JoinResult{}, err
	}
	return result, nil
}

// Decide accepts, rejects or withdraws one request. The record is locked first, the decision policy
// is re-checked against that locked record, and only an acceptance writes a membership — in the same
// transaction as the request receipt.
func (s *RequestCommandService) Decide(ctx context.Context, actor biz.Actor, scope Scope, capabilities Capabilities, in RequestDecision) (MembershipRequest, error) {
	if err := ValidateJoinScope(scope); err != nil {
		return MembershipRequest{}, err
	}
	if in.ExpectedVersion < 1 {
		return MembershipRequest{}, &biz.Error{Code: biz.CodeInvalid, Message: "expected_version required"}
	}
	var decided MembershipRequest
	err := s.repository.WithinRequest(ctx, scope, func(w RequestWriter) error {
		current, err := w.Request(ctx, in.ID)
		if err != nil {
			return err
		}
		if current.Status != "pending" {
			return &biz.Error{Code: biz.CodeConflict, Reason: "request_decided", Message: "This request has already been decided"}
		}
		if current.Version != in.ExpectedVersion {
			return &biz.Error{Code: biz.CodeConflict, Reason: "request_version_changed", Message: "Request version changed"}
		}
		needsManagement, err := DecisionNeedsManagement(actor, current, in.Decision)
		if err != nil {
			return err
		}
		if needsManagement && !slices.Contains(capabilities.Permissions, ManageMembers) {
			return &biz.Error{Code: biz.CodeForbidden, Message: "Permission denied"}
		}
		status := "rejected"
		roleID := current.RoleID
		switch in.Decision {
		case "withdraw":
			// Applications belong to their subject; outgoing invitations are withdrawn by management.
			status = "withdrawn"
		case "reject":
			// The policy above already refused the combinations that are not allowed.
		case "accept":
			// Only acceptance is time bound: an expired request can still free its pending slot.
			if !current.ExpiresAt.After(w.Now()) {
				return &biz.Error{Code: biz.CodeConflict, Reason: "request_expired", Message: "This request has expired"}
			}
			if current.Kind == "invitation" {
				if roleID == nil {
					return &biz.Error{Code: biz.CodeConflict, Message: "This invitation no longer has a role"}
				}
				// A stored role is not a permanent grant: the original inviter is re-read inside
				// this very transaction and must still be able to grant it.
				grantor, err := w.Grantor(ctx, current.CreatedBy)
				if err != nil {
					return err
				}
				grantorCapabilities, allowed := grantor.Capabilities(scope)
				if !allowed {
					return &biz.Error{Code: biz.CodeConflict, Reason: "inviter_revoked", Message: "The original inviter can no longer grant this role"}
				}
				role, err := w.Role(ctx, *roleID)
				if err != nil {
					return err
				}
				if err = grantorCapabilities.ValidateGrant(role, true); err != nil {
					return &biz.Error{Code: biz.CodeConflict, Reason: "inviter_revoked", Message: "The original inviter can no longer grant this role"}
				}
			} else {
				if in.RoleID != nil {
					return &biz.Error{Code: biz.CodeInvalid, Message: "Applications join as readers; do not supply role_id"}
				}
				role, err := w.DefaultReaderRole(ctx)
				if err != nil {
					return err
				}
				if err = capabilities.ValidateGrant(role, true); err != nil {
					return err
				}
				roleID = &role.ID
			}
			// The recipient is checked again on the locked host before anything is written.
			membership, err := requestRecipient(ctx, w, current.UserID)
			if err != nil {
				return err
			}
			if _, err = w.StoreMember(ctx, current.UserID, *roleID, true, membership); err != nil {
				return err
			}
			status = "accepted"
		default:
			return &biz.Error{Code: biz.CodeInvalid, Message: "Invalid decision"}
		}
		decided, err = w.Decide(ctx, current, status, roleID)
		if err != nil {
			return err
		}
		return nil
	})
	if err != nil {
		return MembershipRequest{}, err
	}
	return decided, nil
}
