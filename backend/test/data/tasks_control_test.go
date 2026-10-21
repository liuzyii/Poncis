package data_test

import (
	"context"
	"errors"
	"strconv"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"
	"github.com/riverqueue/river/rivertype"

	"poncis/backend/internal/biz"
	"poncis/backend/internal/biz/delivery"
	"poncis/backend/internal/biz/tasks"
	"poncis/backend/internal/data/postgres"
	deliverydata "poncis/backend/internal/data/postgres/delivery"
	tasksdata "poncis/backend/internal/data/postgres/tasks"
	queuedata "poncis/backend/internal/data/queue"
	storagedata "poncis/backend/internal/data/storage"
)

type taskDeleteStore struct {
	delivery.ObjectStore
	fail    bool
	deleted int
	path    string
}

func (s *taskDeleteStore) Stat(context.Context, delivery.ObjectRef) (delivery.ObjectMetadata, error) {
	if s.deleted > 0 {
		return delivery.ObjectMetadata{}, delivery.ErrObjectMissing
	}
	return delivery.ObjectMetadata{}, nil
}
func (s *taskDeleteStore) Delete(_ context.Context, ref delivery.ObjectRef) error {
	if s.fail {
		return errors.New("synthetic cleanup outage")
	}
	s.deleted++
	s.path = ref.Path
	return nil
}

func verifyWorkRunControls(t *testing.T, ctx context.Context, pool *pgxpool.Pool, access tasks.Access, projectID, fileID int64) {
	t.Helper()
	config := pool.Config().Copy()
	config.MaxConns = 3
	scoped, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		t.Fatal(err)
	}
	defer scoped.Close()
	pool = scoped
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, query, args...); err != nil {
			t.Fatal(err)
		}
	}
	count := func(query string, args ...any) int {
		t.Helper()
		var n int
		if err := pool.QueryRow(ctx, query, args...).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	workers := river.NewWorkers()
	river.AddWorker(workers, &queuedata.TaskWorker{})
	river.AddWorker(workers, &queuedata.ExportCleanupWorker{})
	queue, err := river.NewClient(riverpgxv5.New(pool), &river.Config{Schema: "app", Workers: workers})
	if err != nil {
		t.Fatal(err)
	}
	repo, _ := tasksdata.NewTaskRepository(pool, queue)
	ids := []int64{fixtureID(), fixtureID(), fixtureID()}
	var groupID int64
	err = postgres.InTx(ctx, pool, func(tx postgres.Tx) error {
		for _, id := range ids {
			if _, err := tx.Exec(ctx, `INSERT INTO app.task(id,status)
 VALUES($1,'queued')`, id); err != nil {
				return err
			}
			if _, err := queue.InsertTx(ctx, tx, queuedata.TaskArgs{TaskID: id}, nil); err != nil {
				return err
			}
		}
		var e error
		groupID, e = tasksdata.Record(ctx, tx, tasks.Record{Kind: "analysis", Scope: "project", Mode: "both", ProjectID: projectID, ActorID: access.Actor.ID, Targets: []tasks.Target{{TaskID: ids[0], ProjectID: projectID, PageID: fileID}, {TaskID: ids[1], ProjectID: projectID, PageID: fileID}, {TaskID: ids[2], ProjectID: projectID, PageID: fileID}}})
		return e
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range ids {
		owner, err := repo.GroupIDForTask(ctx, tasks.KindAnalysis, id)
		if err != nil || owner != groupID {
			t.Fatal("typed task did not resolve its owning work run", owner, groupID, err)
		}
	}
	if err = repo.CancelGroup(ctx, access, groupID); err == nil {
		t.Fatal("fully queued group accepted cancellation")
	}
	exec(`UPDATE app.task SET status='running',started_at=app.now_ms() WHERE id=$1 AND status='queued'`, ids[0])
	exec(`UPDATE app.task SET status='succeeded',finished_at=app.now_ms() WHERE id=$1 AND status='queued'`, ids[2])
	if err = repo.DeleteGroup(ctx, access, groupID); err == nil || count(`SELECT count(*) FROM app.task WHERE id=ANY($1::bigint[])`, ids) != 3 {
		t.Fatal("running delete was not atomic", err)
	}
	if err = repo.CancelGroup(ctx, access, groupID); err != nil {
		t.Fatal(err)
	}
	stopped, err := repo.Detail(ctx, access, groupID, tasks.Filter{})
	if err != nil || stopped.Group.Status != "cancelled" || stopped.Group.Counts.Succeeded != 1 {
		t.Fatal("partial success disguised an explicit cancellation", stopped, err)
	}
	for _, status := range []string{"succeeded", "cancelled"} {
		page, err := repo.List(ctx, access, tasks.Filter{Kind: "analysis", Status: status})
		if err != nil {
			t.Fatal(err)
		}
		found := false
		for _, value := range page.Items {
			if value.ID == groupID {
				found = true
			}
		}
		if found != (status == "cancelled") {
			t.Fatal("cancelled scope disagreed with its status filter", status, page)
		}
	}
	if count(`SELECT count(*) FROM app.task WHERE id=ANY($1::bigint[]) AND status='cancelled'`, ids) != 2 || count(`SELECT count(*) FROM app.task WHERE id=$1 AND status='succeeded'`, ids[2]) != 1 {
		t.Fatal("scope cancellation lost success or left queued work")
	}
	if err = repo.DeleteGroup(ctx, access, groupID); err != nil {
		t.Fatal(err)
	}
	if count(`SELECT count(*) FROM app.work_run WHERE id=$1`, groupID) != 0 || count(`SELECT count(*) FROM app.task WHERE id=ANY($1::bigint[])`, ids) != 0 || count(`SELECT count(*) FROM app.river_job WHERE kind='task' AND (args->>'task_id')::bigint=ANY($1::bigint[])`, ids) != 0 {
		t.Fatal("delete retained receipts or executable queue jobs")
	}
	t.Run("retry candidates keep the complete frozen scope", func(t *testing.T) {
		verifyRetryCandidates(t, ctx, pool, repo, access, projectID, fileID)
	})

	assetID, taskID := fixtureID(), fixtureID()
	path := "synthetic/task-delete.zip"
	exec(`INSERT INTO app.asset(id,project_id,purpose,name,path,status,size_bytes) VALUES($1,$2,'export','task-delete.zip',$3,'ready',1234)`, assetID, projectID, path)
	if err := postgres.InTx(ctx, pool, func(tx postgres.Tx) error {
		if err := tx.QueryRow(ctx, `INSERT INTO app.work_run(kind,scope,project_set_id,project_id,initiated_by)
 SELECT 'export','project',p.project_set_id,p.id,$2 FROM app.project p WHERE p.id=$1 RETURNING id`, projectID, access.Actor.ID).Scan(&groupID); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO app.task(id,status,storage_bytes,finished_at,run_id)
 VALUES($1,'succeeded',1234,app.now_ms(),$2)`, taskID, groupID); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO app.export_run(run_id,mode,format,output_path,artifact_asset_id) VALUES($1,'draft','zip',$2,$3)`, groupID, path, assetID); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `INSERT INTO app.task_item(run_id,task_id,ordinal,project_id,display_name) VALUES($1,$2,0,$3,'task-delete')`, groupID, taskID, projectID)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	detail, err := repo.Detail(ctx, access, groupID, tasks.Filter{})
	if err != nil || detail.Group.StorageBytes != 1234 || detail.Items[0].StorageBytes != 1234 {
		t.Fatal("stored artifact size lost", detail, err)
	}
	exec(`UPDATE app.asset SET status='archived' WHERE id=$1`, assetID)
	detail, err = repo.Detail(ctx, access, groupID, tasks.Filter{})
	if err != nil || detail.Group.StorageBytes != 0 || detail.Items[0].StorageBytes != 1234 {
		t.Fatal("retired file was advertised as occupied storage", detail, err)
	}
	exec(`UPDATE app.asset SET status='ready' WHERE id=$1`, assetID)
	foreign := access
	foreign.Actor = biz.Actor{ID: access.Actor.ID + 1000000}
	if err = repo.DeleteGroup(ctx, foreign, groupID); err == nil {
		t.Fatal("another member deleted task")
	}
	// A cancelled worker may still hold storage I/O. Deletion refuses to lose
	// its execution fence, even though its receipt is no longer running.
	connection, err := pool.Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	key := "export-execution:" + strconv.FormatInt(projectID, 10) + ":zip"
	if _, err = connection.Exec(ctx, `SELECT pg_advisory_lock(hashtextextended($1,0))`, key); err != nil {
		connection.Release()
		t.Fatal(err)
	}
	if err = repo.DeleteGroup(ctx, access, groupID); err == nil {
		t.Fatal("deletion raced a still-publishing worker")
	}
	if _, err = connection.Exec(ctx, `SELECT pg_advisory_unlock(hashtextextended($1,0))`, key); err != nil {
		connection.Release()
		t.Fatal(err)
	}
	connection.Release()
	if err = repo.DeleteGroup(ctx, access, groupID); err != nil {
		t.Fatal(err)
	}
	if count(`SELECT count(*) FROM app.export_run WHERE run_id=$1`, groupID) != 0 || count(`SELECT count(*) FROM app.task_item WHERE run_id=$1`, groupID) != 0 || count(`SELECT count(*) FROM app.asset WHERE id=$1 AND status='archived'`, assetID) != 1 || count(`SELECT count(*) FROM app.river_job WHERE kind='export_cleanup' AND args->>'task_id'=$1 AND args->'location'->>'path'=$2`, strconv.FormatInt(taskID, 10), path) != 1 {
		t.Fatal("export deletion lost durable object cleanup")
	}
	exports, err := deliverydata.NewDeliveryRepository(pool, queue)
	if err != nil {
		t.Fatal(err)
	}
	store := &taskDeleteStore{fail: true}
	service, err := delivery.NewExportService(exports, store, storagedata.NewExportBuffer, delivery.AssetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	worker := &queuedata.ExportCleanupWorker{Service: service}
	job := &river.Job[queuedata.ExportCleanupArgs]{Args: queuedata.ExportCleanupArgs{TaskID: taskID, Location: delivery.ObjectRef{Path: path}}, JobRow: &rivertype.JobRow{Attempt: 1, MaxAttempts: 10}}
	if err = worker.Work(ctx, job); err == nil || store.deleted != 0 || count(`SELECT count(*) FROM app.river_job WHERE kind='export_cleanup' AND args->>'task_id'=$1`, strconv.FormatInt(taskID, 10)) != 1 {
		t.Fatal("cleanup failure lost its durable retry", err)
	}
	store.fail = false
	if err = worker.Work(ctx, job); err != nil || store.deleted != 1 || store.path != path {
		t.Fatal("cleanup did not remove the deleted task's exact output", store, err)
	}
	if err = exports.WithinExport(ctx, access.Actor.ID, func(w delivery.ExportWriter) error {
		_, e := w.CompleteExport(ctx, delivery.ExportTask{Base: tasks.Base{ID: taskID, ProjectID: projectID}}, delivery.Artifact{Name: "late.zip", Location: delivery.ObjectRef{Path: "synthetic/late.zip"}, Size: 10})
		return e
	}); err == nil {
		t.Fatal("late publication resurrected a deleted receipt")
	}
	if count(`SELECT count(*) FROM app.asset WHERE project_id=$1 AND path='synthetic/late.zip'`, projectID) != 0 {
		t.Fatal("failed late publication left a half artifact")
	}
}

func verifyRetryCandidates(t *testing.T, ctx context.Context, pool *pgxpool.Pool, repo *tasksdata.TaskRepository, access tasks.Access, projectID, pageID int64) {
	t.Helper()
	ids := make([]int64, 503)
	targets := make([]tasks.Target, len(ids))
	for i := range ids {
		ids[i] = fixtureID()
		targets[i] = tasks.Target{TaskID: ids[i], ProjectID: projectID, PageID: pageID}
	}
	var groupID int64
	if err := postgres.InTx(ctx, pool, func(tx postgres.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO app.task(id) SELECT unnest($1::bigint[])`, ids); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE app.task SET status='running',started_at=app.now_ms() WHERE id=ANY($1::bigint[])`, ids); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE app.task SET status=CASE WHEN id=$2 THEN 'succeeded' ELSE 'failed' END,finished_at=app.now_ms() WHERE id=ANY($1::bigint[])`, ids, ids[1]); err != nil {
			return err
		}
		var err error
		groupID, err = tasksdata.Record(ctx, tx, tasks.Record{Kind: tasks.KindAnalysis, Scope: "project",
			Mode: "text", ProjectID: projectID, ActorID: access.Actor.ID, Targets: targets})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `DELETE FROM app.task WHERE id=$1`, ids[2]); err != nil {
		t.Fatal(err)
	}
	selection, err := repo.RetryCandidates(ctx, access, groupID)
	if err != nil || len(selection.TaskIDs) != 501 || selection.Skipped != 2 || !selection.Group.CanRetry || selection.TaskIDs[0] != ids[0] || selection.TaskIDs[1] != ids[3] || selection.TaskIDs[500] != ids[502] {
		t.Fatal("retry candidates lost order, terminal gates or members beyond the display page", selection, err)
	}
	denied := access
	denied.Actor.Admin = false
	denied.Projects = map[int64]tasks.Permissions{projectID: {Read: true}}
	selection, err = repo.RetryCandidates(ctx, denied, groupID)
	if err != nil || selection.Group.CanRetry || len(selection.TaskIDs) != 0 {
		t.Fatal("read permission admitted a retry command", selection, err)
	}
	denied.Projects = map[int64]tasks.Permissions{}
	if _, err = repo.RetryCandidates(ctx, denied, groupID); err == nil {
		t.Fatal("retry candidate query exposed an unreadable frozen scope")
	}
	if err = repo.DeleteGroup(ctx, access, groupID); err != nil {
		t.Fatal(err)
	}
}
