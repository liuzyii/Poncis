package iam

// JoinResult distinguishes an immediate membership from an application awaiting review.
type JoinResult struct {
	Joined  bool
	Request *MembershipRequest
}
