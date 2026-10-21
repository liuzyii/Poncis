package tasks

import "poncis/backend/internal/biz"

// Task keeps workflow-specific permissions and result delivery rules with the
// concrete task. Queue execution and storage remain separate application ports.
type Task interface {
	Metadata() Metadata
	Actions(ActionContext) Actions
}

type Actions struct {
	CanRetry, CanCancel, CanDelete bool
	RequiresDirectRetry            bool
}

// ActionContext contains current facts, not cached permissions from admission.
// Counts is only set when evaluating a whole group's frozen membership.
type ActionContext struct {
	Access       Access
	TargetExists bool
	GroupActive  bool
	GroupStopped bool
	GroupAction  bool
	Scope        string
	Counts       *Counts
}

// Evaluate supplies common ownership and lifecycle rules; the concrete task
// supplies its execution and cancellation permission requirements.
func (b Base) Evaluate(ctx ActionContext, execute, cancel bool) Actions {
	owner := b.OwnedBy(ctx.Access.Actor)
	failed, running := b.Status == StatusFailed, b.Status == StatusRunning
	if ctx.Counts != nil {
		failed, running = ctx.Counts.Failed > 0, ctx.Counts.Running > 0
	}
	return Actions{
		CanRetry:  owner && failed && ctx.TargetExists && (ctx.Access.Actor.Admin || execute),
		CanCancel: owner && running && (ctx.Access.Actor.Admin || cancel),
		CanDelete: owner && !running,
	}
}

// SameIdentity binds a disposable result to its current durable task. IDs can
// be reused after a rebuild; queued_at distinguishes those execution generations.
func (b Base) SameIdentity(other Metadata) bool {
	return b.ID > 0 && b.ProjectID > 0 && b.InitiatedBy > 0 && b.Kind != "" && !b.QueuedAt.IsZero() &&
		b.ID == other.ID && b.Kind == other.Kind && b.ProjectID == other.ProjectID &&
		b.InitiatedBy == other.InitiatedBy && b.QueuedAt.Equal(other.QueuedAt)
}

func (b Base) OwnedBy(actor biz.Actor) bool {
	return actor.Admin || actor.ID == b.InitiatedBy
}

// Commands use the freshly locked task, rather than trusting a previous view.
// Resource permissions are checked by the authorized command entry.
func (b Base) CheckRetry(actor biz.Actor) error {
	if !b.OwnedBy(actor) {
		return &biz.Error{Code: biz.CodeForbidden, Message: "Permission denied"}
	}
	if b.Status != StatusFailed {
		return &biz.Error{Code: biz.CodeConflict, Message: "Only failed tasks can be retried"}
	}
	return nil
}

func (b Base) CheckCancel(actor biz.Actor) error {
	if !b.OwnedBy(actor) {
		return &biz.Error{Code: biz.CodeForbidden, Message: "Permission denied"}
	}
	if b.Status != StatusRunning {
		return &biz.Error{Code: biz.CodeConflict, Message: "Only running tasks can be cancelled"}
	}
	return nil
}

// Factory restores the concrete business task from a persisted lifecycle record.
// The composition root supplies the finite workflow mapping, avoiding a package
// dependency from tasks back to automation or delivery.
type Factory func(Metadata, string) (Task, error)

type GroupFacts struct {
	ProjectIDs       []int64
	Stopped          bool
	RetryableFailure bool
}

// GroupActions always evaluates the complete admitted scope, independent of the
// current detail page or filter. A child's delete action still deletes its group.
func GroupActions(factory Factory, access Access, group Group, facts GroupFacts) (Actions, error) {
	return groupActions(factory, access, group, facts, true)
}

// MemberActions shares full-scope authorization, but allows inline page retries
// through their typed endpoint. It does not turn a group action into a page call.
func MemberActions(factory Factory, access Access, group Group, facts GroupFacts) (Actions, error) {
	return groupActions(factory, access, group, facts, false)
}

func groupActions(factory Factory, access Access, group Group, facts GroupFacts, wholeGroup bool) (Actions, error) {
	actions := Actions{CanRetry: len(facts.ProjectIDs) > 0, CanCancel: len(facts.ProjectIDs) > 0,
		CanDelete: (Base{InitiatedBy: group.InitiatedBy}).OwnedBy(access.Actor) && group.Counts.Running == 0}
	for _, projectID := range facts.ProjectIDs {
		task, err := factory(Metadata{Kind: group.Kind, ProjectID: projectID, InitiatedBy: group.InitiatedBy,
			Status: group.Status}, group.Scope)
		if err != nil {
			return Actions{}, err
		}
		value := task.Actions(ActionContext{Access: access, TargetExists: facts.RetryableFailure,
			GroupActive: group.Counts.Queued+group.Counts.Running > 0, GroupStopped: facts.Stopped,
			GroupAction: wholeGroup, Scope: group.Scope, Counts: &group.Counts})
		actions.CanRetry = actions.CanRetry && value.CanRetry
		actions.CanCancel = actions.CanCancel && value.CanCancel
		actions.RequiresDirectRetry = actions.RequiresDirectRetry || value.RequiresDirectRetry
	}
	return actions, nil
}
