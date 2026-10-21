package automation

import (
	"context"

	"poncis/backend/internal/biz"
	"poncis/backend/internal/biz/tasks"
)

// RetryBatch copies only identity and order into new receipts. Each retry reads its chapter's current
// text and terms when it runs, and the previous receipts stay untouched.
func (s *TermTaskService) RetryBatch(ctx context.Context, actor biz.Actor, ids []int64, record tasks.Admission) ([]int64, int64, error) {
	if len(ids) == 0 {
		return nil, 0, &biz.Error{Code: biz.CodeInvalid, Message: "Invalid retry request"}
	}
	var out []int64
	var groupID int64
	err := s.repository.Within(ctx, func(w TermTaskWriter) error {
		first, err := w.LockTermTask(ctx, ids[0])
		if err != nil {
			return err
		}
		parent, err := w.LockGroup(ctx, first.GroupID)
		if err != nil {
			return err
		}
		record.Drafts = make([]tasks.Draft, 0, len(ids))
		for _, id := range ids {
			value, err := w.LockTermTask(ctx, id)
			if err != nil {
				return err
			}
			if err = value.CheckRetry(actor); err != nil {
				return err
			}
			if value.GroupID != first.GroupID {
				return &biz.Error{Code: biz.CodeInvalid, Message: "Retry batch cannot mix groups"}
			}
			// Copy the operation's target, not the previous receipt or result.
			record.Drafts = append(record.Drafts, tasks.Draft{ProjectID: value.ProjectID})
		}
		if record.Scope == "" {
			record.Scope = "project"
			record.ProjectID = first.ProjectID
		}
		record.Kind = tasks.KindTerms
		record.ActorID = actor.ID
		record.ProjectSetID = parent.ProjectSetID
		record.RetryCount = first.RetryCount + 1
		var receipts []tasks.Metadata
		groupID, receipts, err = w.Admit(ctx, record)
		if err != nil {
			return err
		}
		out = taskIDs(receipts)
		return w.QueueTermGroup(ctx, groupID)
	})
	return out, groupID, err
}
