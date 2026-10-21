package project

import (
	"context"

	"github.com/jackc/pgx/v5"

	"poncis/backend/internal/biz/iam"
	"poncis/backend/internal/biz/project"
	"poncis/backend/internal/data/postgres"
	"poncis/backend/internal/data/postgres/ent/projectdetail"
	"poncis/backend/internal/data/postgres/ent/projectset"
	iamdata "poncis/backend/internal/data/postgres/iam"
)

type creationWriter struct {
	tx      pgx.Tx
	work    project.Work
	actorID int64
}

var _ project.CreationRepository = (*ProjectRepository)(nil)
var _ project.CreationWriter = (*creationWriter)(nil)

func (w *creationWriter) Work() project.Work { return w.work }

// CreateWork writes one work and its single unnamed shared term base in the same transaction.
func (r *ProjectRepository) CreateWork(ctx context.Context, draft project.WorkDraft) (project.Work, error) {
	var created project.Work
	err := postgres.InTx(ctx, r.db, func(tx pgx.Tx) error {
		client := postgres.ORM(tx)
		row, err := client.ProjectSet.Create().
			SetTeamID(draft.TeamID).
			SetName(draft.Name).
			SetDescription(draft.Description).
			SetSourceLanguage(draft.SourceLanguage).
			SetTargetLanguage(draft.TargetLanguage).
			Save(ctx)
		if err != nil {
			return err
		}
		baseID, err := postgres.NextID(ctx, tx)
		if err != nil {
			return err
		}
		if _, err = client.TermBase.Create().SetID(baseID).SetProjectSetID(row.ID).Save(ctx); err != nil {
			return err
		}
		row, err = client.ProjectSet.Query().Where(projectset.IDEQ(row.ID)).Only(ctx)
		if err != nil {
			return err
		}
		created = workValue(row)
		return nil
	})
	if err != nil {
		return project.Work{}, postgres.StorageError(err)
	}
	return created, nil
}

// WithinCreation locks the work and binds the chapter command to one real transaction, handing the
// creating account to the command so each creation edit credits that account explicitly.
func (r *ProjectRepository) WithinCreation(ctx context.Context, workID int64, actorID int64, command func(project.CreationWriter) error) error {
	return postgres.StorageError(postgres.InTx(ctx, r.db, func(tx pgx.Tx) error {
		row, err := postgres.ORM(tx).ProjectSet.Query().Where(projectset.IDEQ(workID)).ForUpdate().Only(ctx)
		if err != nil {
			return err
		}
		return command(&creationWriter{tx: tx, work: workValue(row), actorID: actorID})
	}))
}

// Create writes one chapter of the locked work and reads the created
// chapter back. The database owns status, creation time and version.
func (w *creationWriter) Create(ctx context.Context, draft project.ChapterDraft) (project.Chapter, error) {
	created, err := postgres.ORM(w.tx).Project.Create().
		SetProjectSetID(w.work.ID).
		SetName(draft.Name).
		SetDescription(draft.Description).
		Save(ctx)
	if err != nil {
		return project.Chapter{}, err
	}
	id := created.ID
	row, err := postgres.ORM(w.tx).ProjectDetail.Query().Where(projectdetail.IDEQ(id)).Only(ctx)
	if err != nil {
		return project.Chapter{}, err
	}
	return chapterValue(row), nil
}

// InitializeCreator runs the shared scope initialization for this very chapter, using this
// transaction: the project repository never writes the IAM tables itself.
func (w *creationWriter) InitializeCreator(ctx context.Context, chapterID int64, creatorUserID int64) error {
	return iam.InitializeScope(
		ctx,
		iamdata.NewScopeInitializer(w.tx, iam.Scope{Kind: "project", ID: chapterID}),
		creatorUserID,
		iam.RoleTemplates("project"),
	)
}

// Notify publishes the creation notification of one chapter to its own project and credits the
// creating account with the edit.
func (w *creationWriter) Notify(ctx context.Context, id int64) error {
	return postgres.NotifyEdit(ctx, w.tx, w.actorID, id, id, "project")
}
