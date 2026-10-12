package delivery

import (
	"poncis/backend/internal/biz"
	"time"
)

// ExportListQuery selects one project after the HTTP entry authorizes its ReadFile capability.
type ExportListQuery struct {
	ProjectID int64
	Page      biz.Page
}

type ExportListItem struct {
	Task           ExportTask
	ProjectName    string
	ProjectSetName string
	CreatedByName  string
	ArtifactName   *string
	SizeBytes      *int64
	Available      bool
}

// ExportArtifactLimit counts retained successful files per project, across both formats.
const ExportArtifactLimit = 5

// ExportCleanupDelay lets an interrupted HTTP upload settle before a durable cleanup probes it.
const ExportCleanupDelay = time.Minute
