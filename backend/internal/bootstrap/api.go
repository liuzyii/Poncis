package bootstrap

import (
	"net/http"

	"poncis/backend/internal/api"
	"poncis/backend/internal/biz/editing"
	biziam "poncis/backend/internal/biz/iam"
	bizproject "poncis/backend/internal/biz/project"
	"poncis/backend/internal/biz/terminology"
	editingdata "poncis/backend/internal/data/postgres/editing"
	iamdata "poncis/backend/internal/data/postgres/iam"
	projectdata "poncis/backend/internal/data/postgres/project"
	terminologydata "poncis/backend/internal/data/postgres/terminology"
)

func (r *Runtime) API() (*api.API, error) {
	// The editing use case is assembled from its repository once, here at the composition root.
	edits, err := editingdata.NewEditingRepository(r.db)
	if err != nil {
		return nil, err
	}
	editingService, err := editing.NewService(edits)
	if err != nil {
		return nil, err
	}
	documentService, err := editing.NewDocumentService(edits)
	if err != nil {
		return nil, err
	}
	// Resource scopes and capabilities are read through the same repository.
	access, err := iamdata.NewAccessRepository(r.db)
	if err != nil {
		return nil, err
	}
	accessService, err := biziam.NewAccessService(access)
	if err != nil {
		return nil, err
	}
	identity, err := NewIdentity(r.db, []byte(r.config.SessionSecret), r.memory)
	if err != nil {
		return nil, err
	}
	// The terminology use case is assembled from its repository once, here.
	terms, err := terminologydata.NewTermRepository(r.db)
	if err != nil {
		return nil, err
	}
	termService, err := terminology.NewService(terms)
	if err != nil {
		return nil, err
	}
	// The team use case is assembled from its repository once, here.
	teamRecords, err := iamdata.NewTeamRepository(r.db)
	if err != nil {
		return nil, err
	}
	teamService, err := biziam.NewTeamService(teamRecords)
	if err != nil {
		return nil, err
	}
	// The management reads are assembled from their repository once, here.
	management, err := iamdata.NewManagementRepository(r.db)
	if err != nil {
		return nil, err
	}
	managementService, err := biziam.NewManagementService(management)
	if err != nil {
		return nil, err
	}
	// The write commands reuse that same repository instance for their transactions.
	managementCommands, err := biziam.NewCommandService(management)
	if err != nil {
		return nil, err
	}
	// The project reads are assembled from their repository once, here.
	projectRecords, err := projectdata.NewProjectRepository(r.db)
	if err != nil {
		return nil, err
	}
	projectService, err := bizproject.NewService(projectRecords)
	if err != nil {
		return nil, err
	}
	projectConfig, err := bizproject.NewConfigService(projectRecords)
	if err != nil {
		return nil, err
	}
	projectCreation, err := bizproject.NewCreationService(projectRecords)
	if err != nil {
		return nil, err
	}
	// The membership request reads are assembled from their repository once, here.
	requestRecords, err := iamdata.NewRequestRepository(r.db)
	if err != nil {
		return nil, err
	}
	requestService, err := biziam.NewRequestService(requestRecords)
	if err != nil {
		return nil, err
	}
	// The request writes reuse that same repository instance for their transactions.
	requestCommands, err := biziam.NewRequestCommandService(requestRecords)
	if err != nil {
		return nil, err
	}
	localReader := http.NotFoundHandler()
	if handler, ok := r.store.(http.Handler); ok {
		localReader = handler
	}
	return api.New(api.Config{PublicURL: r.config.PublicURL, UploadLimit: r.config.UploadLimit}, api.Dependencies{
		Automation: r.automation, TermExtraction: r.termExtraction, TermTasks: r.termTasks, Tasks: r.tasks, TextChecks: r.textChecks, DeliveryAssets: r.assets, DeliveryExports: r.exports, Events: r.events, PrefillResults: r.prefillResults, AnalysisResults: r.analysisResults,
		Ready: r.Ready, LocalRead: localReader,
		Editing: editingService, Documents: documentService, Access: accessService, Identity: identity, Terms: termService, Teams: teamService, Management: managementService, ManagementCommands: managementCommands, Projects: projectService, ProjectConfig: projectConfig, ProjectCreation: projectCreation, Requests: requestService, RequestCommands: requestCommands,
	})
}
