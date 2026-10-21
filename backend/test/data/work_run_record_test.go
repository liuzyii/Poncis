package data_test

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"

	"poncis/backend/internal/biz"
	"poncis/backend/internal/biz/automation"
	"poncis/backend/internal/biz/delivery"
	"poncis/backend/internal/biz/editing"
	"poncis/backend/internal/biz/tasks"
	"poncis/backend/internal/data/postgres"
	automationdata "poncis/backend/internal/data/postgres/automation"
	deliverydata "poncis/backend/internal/data/postgres/delivery"
	editingdata "poncis/backend/internal/data/postgres/editing"
	tasksdata "poncis/backend/internal/data/postgres/tasks"
	queuedata "poncis/backend/internal/data/queue"
)

func verifyWorkRunRecords(t *testing.T, ctx context.Context, pool *pgxpool.Pool, actorID, setID int64) {
	t.Helper()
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
	projectID, otherProject := fixtureID(), fixtureID()
	exec(`INSERT INTO app.project(id,project_set_id,name) VALUES($1,$3,'group snapshots'),($2,$3,'other group project')`, projectID, otherProject, setID)
	files := []int64{fixtureID(), fixtureID()}
	for i, name := range []string{"left", "right"} {
		exec(`INSERT INTO app.page(id,project_id,name,display_name,kind) VALUES($1,$2,$3,$3,'image')`, files[i], projectID, name)
	}
	workers := river.NewWorkers()
	river.AddWorker(workers, &queuedata.TaskWorker{})
	queue, err := river.NewClient(riverpgxv5.New(pool), &river.Config{Schema: "app", Workers: workers})
	if err != nil {
		t.Fatal(err)
	}
	repository, err := automationdata.NewAutomationRepository(pool, queue)
	if err != nil {
		t.Fatal(err)
	}
	forced := errors.New("fail after recording the group")
	captures := 0
	admit := func(groupProject int64, fail bool) ([]int64, error) {
		var ids []int64
		err := repository.Within(ctx, func(w automation.Writer) error {
			captures++
			for _, fileID := range files {
				task, err := w.CreateAnalysis(ctx, projectID, fileID, actorID, 0)
				if err != nil {
					return err
				}
				ids = append(ids, task.ID)
			}
			// The frozen batch retains caller order independently of primary-key order.
			ids[0], ids[1] = ids[1], ids[0]
			if err := w.EnqueueTaskBatch(ctx, ids); err != nil {
				return err
			}
			if _, err := w.RecordWorkRun(ctx, tasks.Record{Kind: "analysis", Scope: "project", ProjectID: groupProject,
				ActorID: actorID, Targets: []tasks.Target{{TaskID: ids[0], ProjectID: projectID, PageID: files[1]}, {TaskID: ids[1], ProjectID: projectID, PageID: files[0]}}}); err != nil {
				return err
			}
			if fail {
				return forced
			}
			return nil
		})
		return ids, err
	}

	queueBefore := count(`SELECT count(*) FROM app.river_job`)
	if _, err := admit(projectID, true); !errors.Is(err, forced) {
		t.Fatal(err)
	}
	if count(`SELECT count(*) FROM app.work_run WHERE project_id=$1`, projectID) != 0 ||
		count(`SELECT count(*) FROM app.work_run WHERE project_id=$1 AND kind='analysis'`, projectID) != 0 ||
		count(`SELECT count(*) FROM app.river_job`) != queueBefore {
		t.Fatal("parent, children and executable queue did not roll back together")
	}
	if _, err := admit(otherProject, false); err == nil {
		t.Fatal("cross-project receipt was admitted")
	}
	if count(`SELECT count(*) FROM app.work_run WHERE project_id=$1 AND kind='analysis'`, projectID) != 0 || count(`SELECT count(*) FROM app.river_job`) != queueBefore {
		t.Fatal("scope rejection leaked child or queue rows")
	}
	ids, err := admit(projectID, false)
	if err != nil {
		t.Fatal(err)
	}
	read := func() (int64, []tasks.Target) {
		t.Helper()
		var id int64
		if err := pool.QueryRow(ctx, `SELECT id FROM app.work_run WHERE project_id=$1 AND kind='analysis' ORDER BY id LIMIT 1`, projectID).Scan(&id); err != nil {
			t.Fatal(err)
		}
		rows, err := pool.Query(ctx, `SELECT id,project_id,page_id,display_name FROM app.task WHERE run_id=$1 ORDER BY ordinal`, id)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		var targets []tasks.Target
		for rows.Next() {
			var target tasks.Target
			var page *int64
			if err := rows.Scan(&target.TaskID, &target.ProjectID, &page, &target.Name); err != nil {
				t.Fatal(err)
			}
			if page != nil {
				target.PageID = *page
			}
			targets = append(targets, target)
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		return id, targets
	}
	_, frozen := read()
	want := []tasks.Target{{TaskID: ids[0], ProjectID: projectID, PageID: files[1], Name: "right"}, {TaskID: ids[1], ProjectID: projectID, PageID: files[0], Name: "left"}}
	if !reflect.DeepEqual(frozen, want) || count(`SELECT count(*) FROM app.river_job`) != queueBefore+2 {
		t.Fatal("wrong frozen order or queue count", frozen)
	}
	capturesBefore := captures
	replay, err := admit(projectID, false)
	if err != nil || reflect.DeepEqual(replay, ids) || captures != capturesBefore+1 ||
		count(`SELECT count(*) FROM app.work_run WHERE project_id=$1`, projectID) != 2 || count(`SELECT count(*) FROM app.river_job`) != queueBefore+4 {
		t.Fatal("independent submission reused prior task identities", replay, err)
	}
	exec(`UPDATE app.page SET display_name='renamed' WHERE id=$1`, files[1])
	if err := repository.Within(ctx, func(w automation.Writer) error {
		_, err := w.RecordWorkRun(ctx, tasks.Record{Kind: "analysis", Scope: "project", ProjectID: projectID,
			ActorID: actorID, Targets: []tasks.Target{{TaskID: ids[0], ProjectID: projectID, PageID: files[1]}, {TaskID: ids[1], ProjectID: projectID, PageID: files[0]}}})
		return err
	}); err == nil {
		t.Fatal("the same concrete task was assigned another group")
	}

	_, afterRename := read()
	if !reflect.DeepEqual(afterRename, frozen) {
		t.Fatal("replay overwrote frozen target names", afterRename)
	}
	err = repository.Within(ctx, func(w automation.Writer) error {
		_, err := w.RecordWorkRun(ctx, tasks.Record{Kind: "prefill", Scope: "project", ProjectID: projectID,
			ActorID: actorID, Targets: []tasks.Target{{TaskID: ids[0]}}})
		return err
	})
	if err == nil {
		t.Fatal("analysis receipt was accepted as prefill")
	}
	if err := repository.Within(ctx, func(w automation.Writer) error {
		task, err := w.CreateTask(ctx, projectID, files[0], actorID, 0)
		if err != nil {
			return err
		}
		if err := w.EnqueueTask(ctx, task.ID); err != nil {
			return err
		}
		_, err = w.RecordWorkRun(ctx, tasks.Record{Kind: "prefill", Scope: "page", ProjectID: projectID, PageID: files[0], ActorID: actorID,
			Targets: []tasks.Target{{TaskID: task.ID, ProjectID: projectID, PageID: files[0]}}})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	exports, err := deliverydata.NewDeliveryRepository(pool, queue)
	if err != nil {
		t.Fatal(err)
	}
	if err := exports.WithinExport(ctx, actorID, func(w delivery.ExportWriter) error {
		task, err := w.CreateExport(ctx, projectID, actorID, delivery.ExportInput{Mode: "draft", Format: "zip"}, delivery.ObjectRef{Path: "outputs/task-group-record-test.zip"}, 0)
		if err != nil {
			return err
		}
		return w.EnqueueExport(ctx, task.ID)
	}); err != nil {
		t.Fatal(err)
	}
	if count(`SELECT count(*) FROM app.work_run WHERE project_id=$1`, projectID) != 4 {
		t.Fatal("typed writers did not each record their action")
	}
	var teamID int64
	if err := pool.QueryRow(ctx, `SELECT team_id FROM app.project_set WHERE id=$1`, setID).Scan(&teamID); err != nil {
		t.Fatal(err)
	}
	taskRepository, err := tasksdata.NewTaskRepository(pool, queue)
	if err != nil {
		t.Fatal(err)
	}
	ownerGroup, _ := read()
	for _, id := range ids {
		owner, err := taskRepository.GroupIDForTask(ctx, tasks.KindAnalysis, id)
		if err != nil || owner != ownerGroup {
			t.Fatal("typed task did not resolve its owning work run", owner, ownerGroup, err)
		}
	}
	access := tasks.Access{Actor: biz.Actor{ID: actorID, Admin: true}, TeamID: teamID,
		Projects: map[int64]tasks.Permissions{projectID: {Read: true, Source: true, Translation: true, Prefill: true, Manage: true, Export: true}}}
	pageResult, err := taskRepository.List(ctx, access, tasks.Filter{TeamID: teamID, ProjectSetID: setID, Limit: 20})
	if err != nil {
		t.Fatal(err)
	}
	if len(pageResult.Items) != 4 || pageResult.Total != 4 {
		t.Fatalf("work-run list did not expose admitted runs: %+v", pageResult)
	}
	detail, err := taskRepository.Detail(ctx, access, pageResult.Items[0].ID, tasks.Filter{Limit: 20})
	if err != nil {
		t.Fatal(err)
	}
	if detail.Group.ID != pageResult.Items[0].ID || len(detail.Items) != detail.Group.Counts.Total {
		t.Fatalf("work-run detail did not project frozen items: %+v", detail)
	}
	documents, err := editingdata.NewEditingRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	service, err := editing.NewDocumentService(documents)
	if err != nil {
		t.Fatal(err)
	}
	if err := postgres.InTx(ctx, pool, func(tx postgres.Tx) error {
		if _, _, err := tasksdata.ClaimMetadata(ctx, tx, replay[1]); err != nil {
			return err
		}
		_, err := tasksdata.FinishMetadata(ctx, tx, replay[1], tasks.StatusSucceeded, 0)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	var finishedAt int64
	if err := pool.QueryRow(ctx, `SELECT finished_at FROM app.task WHERE id=$1`, replay[1]).Scan(&finishedAt); err != nil {
		t.Fatal(err)
	}
	file, err := documents.Page(ctx, files[0])
	if err != nil {
		t.Fatal(err)
	}
	if err := service.DeleteFile(ctx, biz.Actor{ID: actorID}, editing.PageDelete{ID: file.ID}); err != nil {
		t.Fatal(err)
	}
	_, afterDelete := read()
	if !reflect.DeepEqual(afterDelete, frozen) || count(`SELECT count(*) FROM app.task WHERE id=$1`, ids[1]) != 1 ||
		count(`SELECT count(*) FROM app.work_run WHERE project_id=$1`, projectID) != 4 {
		t.Fatal("deleting a page removed a historical task or changed its target", afterDelete)
	}
	if count(`SELECT count(*) FROM app.task WHERE id=$1 AND status='succeeded' AND finished_at=$2`, replay[1], finishedAt) != 1 {
		t.Fatal("deleting a page rewrote a completed task")
	}
	var historicalGroup int64
	for _, candidate := range pageResult.Items {
		detail, detailErr := taskRepository.Detail(ctx, access, candidate.ID, tasks.Filter{Limit: 20})
		if detailErr != nil {
			t.Fatal(detailErr)
		}
		for _, item := range detail.Items {
			if item.TaskID == ids[1] {
				historicalGroup = candidate.ID
			}
		}
	}
	if historicalGroup == 0 {
		t.Fatal("historical work-run item disappeared with its page task")
	}
	history, err := taskRepository.Detail(ctx, access, historicalGroup, tasks.Filter{Limit: 20})
	if err != nil {
		t.Fatal(err)
	}
	if history.Group.Counts.Total != 2 || len(history.Items) != 2 {
		t.Fatalf("deleted-page history shrank: %+v", history)
	}
	deleted := false
	for _, item := range history.Items {
		if item.TaskID == ids[1] && item.Status == tasks.StatusCancelled && item.SkippedReason == "page_deleted" {
			deleted = true
		}
	}
	if !deleted {
		t.Fatalf("deleted page did not retain a cancelled frozen slot: %+v", history.Items)
	}

}
