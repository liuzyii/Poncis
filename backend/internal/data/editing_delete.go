package data

import (
	"context"
	"strconv"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"

	"poncis/backend/internal/biz/editing"
	"poncis/backend/internal/data/ent/analysistask"
	"poncis/backend/internal/data/ent/comment"
	"poncis/backend/internal/data/ent/exporttask"
	"poncis/backend/internal/data/ent/file"
	"poncis/backend/internal/data/ent/fileversion"
	"poncis/backend/internal/data/ent/outbox"
	"poncis/backend/internal/data/ent/prefilltask"
	"poncis/backend/internal/data/ent/source"
	"poncis/backend/internal/data/ent/sourcehistory"
	"poncis/backend/internal/data/ent/translation"
	"poncis/backend/internal/data/ent/translationhistory"
	"poncis/backend/internal/data/postgres"
)

func (w *documentWriter) HasChildren(ctx context.Context, id int64) (bool, error) {
	return postgres.ORM(w.tx).File.Query().Where(file.ParentIDEQ(id)).Exist(ctx)
}

// DeleteFile removes the complete document aggregate explicitly: existing installations have
// restrictive foreign keys. Shared terms and assets belong to wider scopes and are retained.
// The caller holds the chapter and file locks, so page writes cannot race this cleanup.
func (w *documentWriter) DeleteFile(ctx context.Context, value editing.File) error {
	client := postgres.ORM(w.tx)
	versions, err := client.FileVersion.Query().Where(fileversion.FileIDEQ(value.ID)).IDs(ctx)
	if err != nil {
		return err
	}
	sources, err := client.Source.Query().Where(source.FileVersionIDIn(versions...)).IDs(ctx)
	if err != nil {
		return err
	}
	translations, err := client.Translation.Query().Where(translation.SourceIDIn(sources...)).IDs(ctx)
	if err != nil {
		return err
	}
	comments, err := client.Comment.Query().Where(comment.SourceIDIn(sources...)).IDs(ctx)
	if err != nil {
		return err
	}
	prefills, err := client.PrefillTask.Query().Where(prefilltask.FileVersionIDIn(versions...)).IDs(ctx)
	if err != nil {
		return err
	}
	analyses, err := client.AnalysisTask.Query().Where(analysistask.FileIDEQ(value.ID)).IDs(ctx)
	if err != nil {
		return err
	}
	objects := []int64{value.ID}
	for _, ids := range [][]int64{versions, sources, translations, comments, prefills, analyses} {
		objects = append(objects, ids...)
	}
	steps := []func() error{
		func() error {
			_, err := client.TranslationHistory.Delete().Where(translationhistory.TranslationIDIn(translations...)).Exec(ctx)
			return err
		},
		// An imported history row on another page may reference a task of this page. Retain the
		// unrelated history while severing its optional task attribution before removing that task.
		func() error {
			return client.TranslationHistory.Update().Where(translationhistory.TaskIDIn(prefills...)).ClearTaskID().Exec(ctx)
		},
		func() error {
			_, err := client.Translation.Delete().Where(translation.IDIn(translations...)).Exec(ctx)
			return err
		},
		func() error { _, err := client.Comment.Delete().Where(comment.IDIn(comments...)).Exec(ctx); return err },
		func() error {
			_, err := client.SourceHistory.Delete().Where(sourcehistory.SourceIDIn(sources...)).Exec(ctx)
			return err
		},
		func() error { _, err := client.Source.Delete().Where(source.IDIn(sources...)).Exec(ctx); return err },
		func() error {
			_, err := client.PrefillTask.Delete().Where(prefilltask.IDIn(prefills...)).Exec(ctx)
			return err
		},
		func() error {
			_, err := client.AnalysisTask.Delete().Where(analysistask.IDIn(analyses...)).Exec(ctx)
			return err
		},
		func() error {
			// Accepted exports own a frozen snapshot and their project history. Removing the
			// page only severs this optional live pointer; its task, artifact and queue survive.
			return client.ExportTask.Update().Where(exporttask.ScopeFileIDEQ(value.ID)).ClearScopeFileID().Exec(ctx)
		},
		func() error { return w.deleteDocumentJobs(ctx, append(prefills, analyses...)) },
		func() error {
			_, err := client.Outbox.Delete().Where(outbox.ProjectIDEQ(value.ProjectID), outbox.ObjectIDIn(objects...)).Exec(ctx)
			return err
		},
		func() error { return client.File.UpdateOneID(value.ID).ClearActiveVersionID().Exec(ctx) },
		func() error {
			_, err := client.FileVersion.Delete().Where(fileversion.FileIDEQ(value.ID)).Exec(ctx)
			return err
		},
		func() error { return client.File.DeleteOneID(value.ID).Exec(ctx) },
	}
	for _, step := range steps {
		if err := step(); err != nil {
			return err
		}
	}
	return nil
}

// River has no generated business entity. Its JSON arguments are selected through one fixed,
// parameterized builder; no caller-provided statement or identifier enters this query.
func (w *documentWriter) deleteDocumentJobs(ctx context.Context, ids []int64) error {
	if len(ids) == 0 {
		return nil
	}
	keys := make([]string, len(ids))
	for i, id := range ids {
		keys[i] = strconv.FormatInt(id, 10)
	}
	query := entsql.Dialect(dialect.Postgres).Delete("river_job").Where(entsql.And(
		entsql.In("kind", "prefill", "analysis", "export"),
		entsql.P(func(b *entsql.Builder) {
			b.WriteString("args->>'task_id' = ANY(").Arg(keys).WriteString("::text[])")
		}),
	))
	_, err := postgres.EntExec(ctx, w.tx, query)
	return err
}
