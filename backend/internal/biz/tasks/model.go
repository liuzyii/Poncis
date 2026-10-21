// Package tasks describes the common read model of user initiated background work.
// Concrete execution stays in automation and delivery; ordinary saving stays in editing.
package tasks

import (
	"context"
	"time"

	"poncis/backend/internal/biz"
	"poncis/backend/internal/biz/iam"
)

// Task kinds and lifecycle states are one shared vocabulary. Persistence, HTTP filters and
// worker transitions must not grow private copies of these strings.
const (
	KindAnalysis = "analysis"
	KindPrefill  = "prefill"
	KindExport   = "export"
	KindTerms    = "terms"

	StatusQueued    = "queued"
	StatusRunning   = "running"
	StatusSucceeded = "succeeded"
	StatusFailed    = "failed"
	StatusCancelled = "cancelled"
)

type Target struct {
	TaskID    int64  `json:"task_id,string"`
	ProjectID int64  `json:"project_id,string"`
	PageID    int64  `json:"page_id,omitempty,string"`
	Name      string `json:"name"`
}

// Admission creates a group and its ordered tasks in one transaction. Drafts have no persisted identity.
type Admission struct {
	Kind, Scope                              string
	ProjectSetID, ProjectID, PageID, ActorID int64
	RetryCount                               int
	Drafts                                   []Draft
}

type Draft struct {
	ProjectID, PageID int64
	SkipReason        string
}

type Admitter interface {
	Admit(context.Context, Admission) (int64, []Metadata, error)
}

type Counts struct {
	Total     int `json:"total"`
	Queued    int `json:"queued"`
	Running   int `json:"running"`
	Succeeded int `json:"succeeded"`
	Failed    int `json:"failed"`
	Cancelled int `json:"cancelled"`
}

type Group struct {
	ID             int64      `json:"id,string"`
	Kind           string     `json:"kind"`
	Scope          string     `json:"scope"`
	Mode           string     `json:"mode"`
	TeamID         int64      `json:"team_id,string"`
	ProjectSetID   int64      `json:"project_set_id,string"`
	ProjectSetName string     `json:"project_set_name"`
	ProjectID      int64      `json:"project_id,omitempty,string"`
	ProjectName    string     `json:"project_name"`
	PageID         int64      `json:"page_id,omitempty,string"`
	InitiatedBy    int64      `json:"initiated_by,string"`
	InitiatorName  string     `json:"initiator_name"`
	Status         string     `json:"status"`
	QueuedAt       time.Time  `json:"queued_at"`
	StartedAt      *time.Time `json:"started_at"`
	FinishedAt     *time.Time `json:"finished_at"`
	StorageBytes   int64      `json:"storage_bytes"`
	Counts         Counts     `json:"counts"`
	CanCancel      bool       `json:"can_cancel"`
	CanRetry       bool       `json:"can_retry"`
	CanDelete      bool       `json:"can_delete"`
	RetryCount     *int       `json:"retry_count,omitempty"`
	// Direct page inference must return output to the requesting frontend.
	DirectRetry bool `json:"-"`
}

type Item struct {
	Target
	RetryCount      int        `json:"retry_count"`
	StorageBytes    int64      `json:"storage_bytes"`
	QueuedAt        time.Time  `json:"queued_at"`
	StartedAt       *time.Time `json:"started_at"`
	FinishedAt      *time.Time `json:"finished_at"`
	Kind            string     `json:"kind"`
	Status          string     `json:"status"`
	CanCancel       bool       `json:"can_cancel"`
	CanRetry        bool       `json:"can_retry"`
	CanDelete       bool       `json:"can_delete"`
	Available       bool       `json:"available"`
	ArtifactAssetID *int64     `json:"artifact_asset_id,omitempty,string"`
	SkippedReason   string     `json:"skipped_reason,omitempty"`
}

// Access is a capability snapshot computed once at the HTTP entry.
type Access struct {
	Actor    biz.Actor
	TeamID   int64
	Projects map[int64]Permissions
}

// AccessFacts contains stored membership facts. Effective capabilities are derived by the service.
type AccessFacts struct {
	Team     iam.Grant
	Projects map[int64]iam.Grant
}
type Permissions struct{ Read, Source, Translation, Prefill, Manage, Export bool }
type Filter struct {
	TeamID, ProjectSetID, ProjectID, PageID, After int64
	Kind, Status                                   string
	Limit                                          int
}
type Page struct {
	Items       []Group `json:"items"`
	NextCursor  string  `json:"next_cursor,omitempty"`
	Total       int     `json:"total"`
	ActiveCount int     `json:"active_count"`
}
type Detail struct {
	Group      Group  `json:"group"`
	Items      []Item `json:"items"`
	NextCursor string `json:"next_cursor,omitempty"`
}

// RetrySelection freezes command candidates without using the detail page or cursor.
// The concrete retry command still locks and validates every selected receipt.
type RetrySelection struct {
	Group   Group
	TaskIDs []int64
	Skipped int
}

type Repository interface {
	AccessFacts(context.Context, int64, int64) (AccessFacts, error)
	List(context.Context, Access, Filter) (Page, error)
	Detail(context.Context, Access, int64, Filter) (Detail, error)
	RetryCandidates(context.Context, Access, int64) (RetrySelection, error)
	Scope(context.Context, int64) (GroupScope, error)
	CancelGroup(context.Context, Access, int64) error
	DeleteGroup(context.Context, Access, int64) error
	GroupIDForTask(context.Context, string, int64) (int64, error)
}

type GroupScope struct {
	TeamID, ProjectSetID, ProjectID, PageID, InitiatedBy int64
	Kind                                                 string
	ProjectIDs                                           []int64
}

func State(c Counts) string {
	switch {
	case c.Running > 0:
		return StatusRunning
	case c.Queued > 0:
		return StatusQueued
	case c.Failed > 0:
		return StatusFailed
	case c.Cancelled > 0:
		return StatusCancelled
	default:
		return StatusSucceeded
	}
}

// Base is the common lifecycle value embedded by each concrete task. Derived
// actions are request-specific and are never persisted with this value.
type Base struct {
	ID                     int64
	Kind                   string
	ProjectID, InitiatedBy int64
	RetryCount             int
	Status                 string
	StorageBytes           int64
	QueuedAt               time.Time
	StartedAt, FinishedAt  *time.Time
}

// Metadata names the lifecycle projection at persistence and delivery boundaries.
type Metadata = Base
