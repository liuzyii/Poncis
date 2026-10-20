package data

import (
	"context"
	"errors"
	"io"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"
	"github.com/riverqueue/river/rivertype"

	"poncis/backend/internal/biz"
	"poncis/backend/internal/biz/delivery"
	"poncis/backend/internal/biz/editing"
	"poncis/backend/internal/biz/tasks"
	"poncis/backend/internal/data/postgres"
)

func TestExportCleanupAcceptsOnlyRelativeStoragePaths(t *testing.T) {
	for _, test := range []struct {
		path  string
		valid bool
	}{
		{"outputs/123.zip", true},
		{"outputs/中文.txt", true},
		{"", false},
		{".", false},
		{"..", false},
		{"../123.zip", false},
		{"/outputs/123.zip", false},
		{"outputs/../123.zip", false},
		{"outputs//123.zip", false},
		{"outputs\\123.zip", false},
		{"outputs/123\x00.zip", false},
	} {
		if got := validExportCleanupLocation(delivery.ObjectRef{Path: test.path}); got != test.valid {
			t.Errorf("cleanup path %q: got %t, want %t", test.path, got, test.valid)
		}
	}
}

// uncertainExportRepository loses the final response after a real PostgreSQL commit.
type uncertainExportRepository struct {
	delivery.ExportRepository
	loseCommit bool
}

func (r *uncertainExportRepository) WithinExportExecution(ctx context.Context, id int64, run func(delivery.ExportRepository) error) error {
	return r.ExportRepository.WithinExportExecution(ctx, id, func(scoped delivery.ExportRepository) error {
		return run(&uncertainExportRepository{ExportRepository: scoped, loseCommit: r.loseCommit})
	})
}

func (r *uncertainExportRepository) WithinExport(ctx context.Context, actorID int64, run func(delivery.ExportWriter) error) error {
	completed := false
	err := r.ExportRepository.WithinExport(ctx, actorID, func(writer delivery.ExportWriter) error {
		return run(&completedExportWriter{ExportWriter: writer, completed: &completed})
	})
	if err == nil && completed && r.loseCommit {
		r.loseCommit = false
		return errors.New("synthetic commit response lost")
	}
	return err
}

type completedExportWriter struct {
	delivery.ExportWriter
	completed *bool
}

func (w *completedExportWriter) CompleteExport(ctx context.Context, task delivery.ExportTask, artifact delivery.Artifact) (delivery.ExportTask, error) {
	value, err := w.ExportWriter.CompleteExport(ctx, task, artifact)
	*w.completed = err == nil
	return value, err
}

type completionOrderedExportStore struct {
	delivery.ExportStore
	blockedPath string
	completed   <-chan struct{}
}

func (s completionOrderedExportStore) Put(ctx context.Context, ref delivery.ObjectRef, body io.Reader, meta delivery.PutMetadata) (delivery.ObjectMetadata, error) {
	if ref.Path == s.blockedPath {
		select {
		case <-s.completed:
		case <-ctx.Done():
			return delivery.ObjectMetadata{}, ctx.Err()
		}
	}
	return s.ExportStore.Put(ctx, ref, body, meta)
}

// Export lifecycle now lives in the shared execution table. The generic task
// helper still reads each concrete task table until every workflow migrates.
func requireExportTaskClock(t *testing.T, ctx context.Context, pool *pgxpool.Pool, id int64) taskClockReceipt {
	t.Helper()
	var state string
	var clock taskClockReceipt
	var queuedAt int64
	var startedAt, finishedAt *int64
	if err := pool.QueryRow(ctx, `SELECT status,queued_at,started_at,finished_at FROM app.task WHERE id=$1`, id).
		Scan(&state, &queuedAt, &startedAt, &finishedAt); err != nil {
		t.Fatal(err)
	}
	clock.QueuedAt = postgres.Time(queuedAt)
	clock.StartedAt = postgres.TimePointer(startedAt)
	clock.FinishedAt = postgres.TimePointer(finishedAt)
	if clock.QueuedAt.IsZero() {
		t.Fatal("export task has no database admission time", id)
	}
	switch state {
	case "queued":
		if clock.StartedAt != nil || clock.FinishedAt != nil {
			t.Fatal("queued export inherited execution times", id, clock)
		}
	case "running":
		if clock.StartedAt == nil || clock.FinishedAt != nil {
			t.Fatal("running export has no start or already has an end", id, clock)
		}
	case "succeeded", "failed", "cancelled":
		if clock.FinishedAt == nil {
			t.Fatal("terminal export has no finish time", id, clock)
		}
	default:
		t.Fatal("unknown export status", state)
	}
	if clock.StartedAt != nil && (clock.StartedAt.IsZero() || clock.StartedAt.Before(clock.QueuedAt)) {
		t.Fatal("export start predates admission", id, clock)
	}
	if clock.FinishedAt != nil && (clock.FinishedAt.IsZero() || clock.FinishedAt.Before(clock.QueuedAt) ||
		(clock.StartedAt != nil && clock.FinishedAt.Before(*clock.StartedAt))) {
		t.Fatal("export end predates admission or start", id, clock)
	}
	return clock
}

func verifyExportManagement(t *testing.T, ctx context.Context, pool *pgxpool.Pool, repository *DeliveryRepository, exports *delivery.ExportService, store *transactionProbeStore, options delivery.AssetOptions, actor biz.Actor, otherActor, projectID int64) {
	t.Helper()
	create := func(input delivery.ExportInput) int64 {
		t.Helper()
		id, err := exports.Create(ctx, actor, projectID, input)
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	get := func(id int64) delivery.ExportRecord {
		t.Helper()
		value, err := exports.Get(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		return value
	}
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, query, args...); err != nil {
			t.Fatal(err)
		}
	}
	query := delivery.ExportListQuery{ProjectID: projectID, Page: biz.Page{Limit: 500}}
	list := func() biz.PageResult[delivery.ExportListItem] {
		t.Helper()
		values, err := exports.List(ctx, query)
		if err != nil {
			t.Fatal(err)
		}
		return values
	}
	available := func() int {
		n := 0
		for _, value := range list().Items {
			if value.Available {
				n++
			}
		}
		return n
	}

	// The output reference is frozen even when the retrying process has changed configuration.
	stable := create(delivery.ExportInput{})
	frozen := get(stable)
	queuedClock := requireExportTaskClock(t, ctx, pool, stable)
	if !frozen.Task.QueuedAt.Equal(queuedClock.QueuedAt) {
		t.Fatal("export admission time differs from stored receipt", frozen.Task, queuedClock)
	}
	if frozen.Snapshot.Output == nil || !strings.HasPrefix(frozen.Snapshot.Output.Path, options.OutputPrefix) || !strings.HasSuffix(frozen.Snapshot.Output.Path, ".txt") || frozen.Snapshot.Output.Path == options.OutputPrefix+strconv.FormatInt(stable, 10)+".txt" {
		t.Fatal("output or automatic target was not frozen", frozen)
	}
	changed := options
	changed.OutputPrefix = "changed-output/"
	otherProcess, _ := delivery.NewExportService(repository, store, NewExportBuffer, changed)
	store.putError = errors.New("synthetic upload response lost")
	puts := store.putCount.Load()
	if err := otherProcess.Run(ctx, stable); err != nil {
		t.Fatal("lost PUT response was not reconciled", err)
	}
	store.putError = nil
	if store.putCount.Load() != puts+1 || get(stable).Task.Status != "succeeded" {
		t.Fatal("uncertain PUT duplicated upload or failed")
	}
	finishedClock := requireExportTaskClock(t, ctx, pool, stable)
	if finishedClock.StartedAt == nil || !finishedClock.QueuedAt.Equal(queuedClock.QueuedAt) {
		t.Fatal("export did not retain admission and actual execution times", queuedClock, finishedClock)
	}
	if err := exports.Run(ctx, stable); err != nil {
		t.Fatal(err)
	}
	if current := requireExportTaskClock(t, ctx, pool, stable); !reflect.DeepEqual(finishedClock, current) {
		t.Fatal("repeated delivery changed completed export times", finishedClock, current)
	}
	if _, err := store.ObjectStore.Stat(ctx, *frozen.Snapshot.Output); err != nil {
		t.Fatal("retry used runtime output instead of frozen reference", err)
	}
	// Explicit retry creates B with the same operation and scope, rereads current saved data,
	// and never reuses A's output.
	failedID := create(delivery.ExportInput{})
	failedSnapshot := get(failedID)
	if err := repository.FailExport(ctx, failedID, "synthetic_failure", *failedSnapshot.Snapshot.Output); err != nil {
		t.Fatal(err)
	}
	failedClock := requireExportTaskClock(t, ctx, pool, failedID)
	if failedClock.StartedAt != nil {
		t.Fatal("failure before execution invented a start time", failedClock)
	}
	if _, err := exports.Retry(ctx, biz.Actor{ID: otherActor}, failedID); err == nil {
		t.Fatal("another member retried export")
	}
	successor, err := otherProcess.Retry(ctx, actor, failedID)
	if err != nil || successor.ID == failedID || successor.RetryCount != 1 {
		t.Fatal("retry did not create successor", successor, err)
	}
	retried := get(successor.ID)
	if retryClock := requireExportTaskClock(t, ctx, pool, successor.ID); retryClock.QueuedAt.Before(*failedClock.FinishedAt) {
		t.Fatal("export retry inherited predecessor's admission time", failedClock, retryClock)
	}
	if get(failedID).Task.Status != "failed" || retried.Task.Status != "queued" || retried.Task.Format != failedSnapshot.Task.Format || retried.Task.Mode != failedSnapshot.Task.Mode || retried.Task.ProjectID != failedSnapshot.Task.ProjectID || len(retried.Snapshot.Pages) != 0 || retried.Snapshot.Project.ID != 0 || !retried.Snapshot.CreatedAt.IsZero() || retried.Snapshot.Output == nil || retried.Snapshot.Output.Path == failedSnapshot.Snapshot.Output.Path || !strings.HasPrefix(retried.Snapshot.Output.Path, changed.OutputPrefix) {
		t.Fatal("retry modified history, persisted content, or reused an output", retried)
	}
	if _, err := exports.Retry(ctx, actor, failedID); err == nil {
		t.Fatal("retry bypassed the active export format slot")
	}
	if current := requireExportTaskClock(t, ctx, pool, failedID); !reflect.DeepEqual(failedClock, current) {
		t.Fatal("retry changed failed export times", failedClock, current)
	}
	var pageID, sourceID int64
	if err := pool.QueryRow(ctx, `SELECT p.id,s.id FROM app.page p JOIN app.source s ON s.page_id=p.id WHERE p.project_id=$1 ORDER BY p.id,s.id LIMIT 1`, projectID).Scan(&pageID, &sourceID); err != nil {
		t.Fatal(err)
	}
	edits, err := NewEditingRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	text, err := editing.NewService(edits)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := saveTestTranslation(t, ctx, text, actor, projectID, pageID, sourceID, "retry execution content"); err != nil {
		t.Fatal(err)
	}
	if err := exports.Run(ctx, successor.ID); err != nil {
		t.Fatal(err)
	}
	body, err := store.ObjectStore.Open(ctx, *retried.Snapshot.Output)
	if err != nil {
		t.Fatal(err)
	}
	content, err := io.ReadAll(body)
	_ = body.Close()
	if err != nil || !strings.Contains(string(content), "retry execution content") {
		t.Fatal("retry did not read content saved after it was queued", err)
	}
	nextRetry, err := exports.Retry(ctx, actor, failedID)
	if err != nil || nextRetry.ID == successor.ID {
		t.Fatal("finished slot did not admit an independent retry", nextRetry, err)
	}
	if err := exports.Run(ctx, nextRetry.ID); err != nil {
		t.Fatal(err)
	}
	if err := exports.Cleanup(ctx, failedID, *failedSnapshot.Snapshot.Output); err != nil {
		t.Fatal(err)
	}
	if _, err := store.ObjectStore.Stat(ctx, *retried.Snapshot.Output); err != nil {
		t.Fatal("old cleanup removed successor artifact", err)
	}
	// A lost SQL receipt must not turn the committed artifact into a failed, cleaned object.
	uncertain := create(delivery.ExportInput{})
	uncertainProcess, _ := delivery.NewExportService(&uncertainExportRepository{ExportRepository: repository, loseCommit: true}, store, NewExportBuffer, options)
	if err := uncertainProcess.Run(ctx, uncertain); err != nil || get(uncertain).Task.Status != "succeeded" {
		t.Fatal("lost commit response was not reconciled", err)
	}
	if err := exports.Cleanup(ctx, uncertain, *get(uncertain).Snapshot.Output); err != nil {
		t.Fatal(err)
	}
	if _, err := store.ObjectStore.Stat(ctx, *get(uncertain).Snapshot.Output); err != nil {
		t.Fatal("cleanup removed successful artifact", err)
	}

	// Concurrent duplicate executions serialize, so only one builds and publishes the file.
	duplicate := create(delivery.ExportInput{})
	puts = store.putCount.Load()
	errorsCh := make(chan error, 2)
	var running sync.WaitGroup
	for i := 0; i < 2; i++ {
		running.Add(1)
		go func() { defer running.Done(); errorsCh <- exports.Run(ctx, duplicate) }()
	}
	running.Wait()
	close(errorsCh)
	for err := range errorsCh {
		if err != nil && !errors.Is(err, delivery.ErrExportYield) {
			t.Fatal(err)
		}
	}
	if store.putCount.Load() != puts+1 {
		t.Fatal("repeated execution uploaded a duplicate object")
	}

	// A waiting ZIP occupies its format slot while newer TXT tasks complete. Its late
	// completion must not displace a newer accepted artifact, even during concurrent execution.
	ids := make([]int64, 7)
	for index := range ids {
		input := delivery.ExportInput{Format: "labelplus", Mode: "draft"}
		if index == 0 {
			input.Format, input.Mode = "zip", "proofread_only"
		} else if index%2 == 0 {
			input.Mode = "proofread_only"
		}
		ids[index] = create(input)
		if index > 0 && index < len(ids)-1 {
			if err := exports.Run(ctx, ids[index]); err != nil {
				t.Fatal(err)
			}
		}
	}
	newestCompleted := make(chan struct{})
	ordered, err := delivery.NewExportService(repository, completionOrderedExportStore{ExportStore: store, blockedPath: get(ids[0]).Snapshot.Output.Path, completed: newestCompleted}, NewExportBuffer, options)
	if err != nil {
		t.Fatal(err)
	}
	errorsCh = make(chan error, 2)
	running.Add(2)
	go func() {
		defer running.Done()
		errorsCh <- ordered.Run(ctx, ids[0])
	}()
	go func() {
		defer running.Done()
		defer close(newestCompleted)
		errorsCh <- exports.Run(ctx, ids[len(ids)-1])
	}()
	running.Wait()
	close(errorsCh)
	for err := range errorsCh {
		if err != nil {
			t.Fatal(err)
		}
	}
	if available() != delivery.ExportArtifactLimit {
		t.Fatal("concurrent success did not retain exactly five", available())
	}
	for index, id := range ids {
		record := get(id)
		artifact, err := repository.Asset(ctx, *record.Task.ArtifactAssetID)
		if err != nil || (artifact.Status == "ready") != (index >= 2) {
			t.Fatal("retention used completion order or format buckets", index, artifact.Status, err)
		}
	}
	// A failed file does not evict a successfully committed file and cannot be cancelled or restarted.
	failed := create(delivery.ExportInput{})
	store.afterPut = func() {
		exec(`UPDATE asset SET access_state='blocked' WHERE project_id=$1 AND purpose='source_image'`, projectID)
	}
	// ZIP uses original access on the final receipt, producing a failure after the object exists.
	failedZIP := create(delivery.ExportInput{Format: "zip"})
	if err := exports.Run(ctx, failedZIP); err == nil || get(failedZIP).Task.Status != "failed" {
		t.Fatal("late access block did not fail export", err)
	}
	store.afterPut = nil
	exec(`UPDATE asset SET access_state='open' WHERE project_id=$1 AND purpose='source_image'`, projectID)
	if available() != delivery.ExportArtifactLimit {
		t.Fatal("failed export evicted a successful file")
	}
	if _, err := exports.Cancel(ctx, actor, failedZIP); err == nil {
		t.Fatal("failed export was turned into cancellation")
	}
	puts = store.putCount.Load()
	if err := exports.Run(ctx, failedZIP); err != nil || store.putCount.Load() != puts {
		t.Fatal("failed task automatically restarted", err)
	}
	if err := exports.Cleanup(ctx, failedZIP, *get(failedZIP).Snapshot.Output); err != nil {
		t.Fatal(err)
	}
	if _, err := store.ObjectStore.Stat(ctx, *get(failedZIP).Snapshot.Output); !errors.Is(err, delivery.ErrObjectMissing) {
		t.Fatal("failed artifact not cleaned", err)
	}
	if _, err := exports.Cancel(ctx, actor, failed); err == nil {
		t.Fatal("queued export accepted cancellation")
	}
	if _, _, err := repository.ClaimExport(ctx, failed); err != nil {
		t.Fatal(err)
	}
	if _, err := exports.Cancel(ctx, actor, failed); err != nil {
		t.Fatal(err)
	}
	cancelledClock := requireExportTaskClock(t, ctx, pool, failed)
	var jobs int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM river_job WHERE kind='export_cleanup' AND (args->>'task_id')::bigint=$1`, failed).Scan(&jobs); err != nil || jobs != 1 {
		t.Fatal("cancellation did not persist one cleanup job", jobs, err)
	}
	if _, err := exports.Cancel(ctx, actor, failed); err == nil {
		t.Fatal("terminal export accepted cancellation")
	}
	if current := requireExportTaskClock(t, ctx, pool, failed); !reflect.DeepEqual(cancelledClock, current) {
		t.Fatal("repeated cancellation changed export lifecycle times", cancelledClock, current)
	}
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM river_job WHERE kind='export_cleanup' AND (args->>'task_id')::bigint=$1`, failed).Scan(&jobs); err != nil || jobs != 1 {
		t.Fatal("repeated cancellation duplicated cleanup", jobs, err)
	}
	if err := exports.SettleFailure(ctx, failed); err != nil {
		t.Fatal(err)
	}
	if current := requireExportTaskClock(t, ctx, pool, failed); !reflect.DeepEqual(cancelledClock, current) || get(failed).Task.Status != "cancelled" {
		t.Fatal("failure settlement changed cancellation", cancelledClock, current)
	}
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM river_job WHERE kind='export_cleanup' AND (args->>'task_id')::bigint=$1`, failed).Scan(&jobs); err != nil || jobs < 1 {
		t.Fatal("failure settlement lost cancelled artifact cleanup", jobs, err)
	}
	removed := fixtureID()
	if err := exports.SettleFailure(ctx, removed); err != nil {
		t.Fatal(err)
	}
	var revived int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM app.task WHERE id=$1`, removed).Scan(&revived); err != nil || revived != 0 {
		t.Fatal("failure settlement recreated removed task", revived, err)
	}

	// The project boundary is part of the read query; project authorization belongs to HTTP once.
	foreignProject := fixtureID()
	exec(`INSERT INTO project(id,project_set_id,name) SELECT $1,project_set_id,'foreign export project' FROM project WHERE id=$2`, foreignProject, projectID)
	foreignExport, err := exports.Create(ctx, actor, foreignProject, delivery.ExportInput{})
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range list().Items {
		if row.Task.ProjectID != projectID || row.Task.ID == foreignExport {
			t.Fatal("project export list leaked another project", row)
		}
	}
	query.Page.Limit = 2
	first := list()
	if len(first.Items) != 2 || first.NextCursor == 0 {
		t.Fatal("shared export pagination missing", first)
	}
	query.Page.After = first.NextCursor
	second := list()
	if len(second.Items) != 2 || second.Items[0].Task.ID >= first.Items[1].Task.ID {
		t.Fatal("pagination overlapped or ran backwards", second)
	}
	query.ProjectID, query.Page.After = foreignProject, 0
	foreign := list()
	if len(foreign.Items) != 1 || foreign.Items[0].Task.ID != foreignExport {
		t.Fatal("project filter did not isolate history", foreign)
	}
}

func verifyExportExecutionCapacity(t *testing.T, ctx context.Context, pool *pgxpool.Pool) {
	t.Helper()
	config := pool.Config()
	config.MaxConns = 12
	parallel, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		t.Fatal(err)
	}
	defer parallel.Close()
	queue, err := river.NewClient(riverpgxv5.New(parallel), &river.Config{Schema: "app"})
	if err != nil {
		t.Fatal(err)
	}
	repo, err := NewDeliveryRepository(parallel, queue)
	if err != nil {
		t.Fatal(err)
	}
	entered := make(chan int64, 8)
	release := make(chan struct{})
	done := make(chan error, 8)
	defer func() {
		select {
		case <-release:
		default:
			close(release)
		}
	}()
	ids := make([]int64, 8)
	for i := range ids {
		ids[i] = fixtureID()
		id := ids[i]
		go func() {
			done <- repo.WithinExportExecution(ctx, id, func(delivery.ExportRepository) error {
				entered <- id
				select {
				case <-release:
					return nil
				case <-ctx.Done():
					return ctx.Err()
				}
			})
		}()
	}
	for range ids {
		select {
		case <-entered:
		case <-time.After(3 * time.Second):
			t.Fatal("eight execution slots did not start")
		}
	}
	// The same slot must yield promptly instead of occupying another connection for 30s.
	bounded, cancel := context.WithTimeout(ctx, time.Second)
	err = repo.WithinExportExecution(bounded, ids[0], func(delivery.ExportRepository) error { t.Fatal("busy export lock entered"); return nil })
	cancel()
	if !errors.Is(err, delivery.ErrExportYield) {
		t.Fatal("busy lock did not yield", err)
	}
	bounded, cancel = context.WithTimeout(ctx, time.Second)
	err = postgres.Ready(bounded, parallel, "app")
	cancel()
	if err != nil {
		t.Fatal("eight storage operations starved readiness", err)
	}
	close(release)
	for range ids {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
}

type exhaustedExportRepository struct {
	delivery.ExportRepository
	record            delivery.ExportRecord
	runErr, settleErr error
	calls, failed     int
	cleanup           delivery.ObjectRef
}

func (r *exhaustedExportRepository) WithinExportExecution(ctx context.Context, _ int64, run func(delivery.ExportRepository) error) error {
	r.calls++
	if r.calls == 1 && r.runErr != nil {
		return r.runErr
	}
	if r.calls > 1 && r.settleErr != nil {
		return r.settleErr
	}
	return run(r)
}
func (r *exhaustedExportRepository) Export(context.Context, int64) (delivery.ExportRecord, error) {
	return r.record, nil
}
func (r *exhaustedExportRepository) FailExport(_ context.Context, _ int64, _ string, location delivery.ObjectRef) error {
	r.failed++
	r.record.Task.Status = "failed"
	r.cleanup = location
	return nil
}

type failingExportCleanupStore struct {
	delivery.ExportStore
	err     error
	deletes int
}

func (s *failingExportCleanupStore) Delete(context.Context, delivery.ObjectRef) error {
	s.deletes++
	return s.err
}
func TestExportLastDeliverySettlesOrKeepsItsCleanupResponsibility(t *testing.T) {
	for _, kind := range []string{"settle", "database-down", "busy", "already-succeeded"} {
		t.Run(kind, func(t *testing.T) {
			repo := &exhaustedExportRepository{record: delivery.ExportRecord{Task: delivery.ExportTask{Base: tasks.Base{ID: 1, Status: "running"}}, Snapshot: delivery.Snapshot{Output: &delivery.ObjectRef{Path: "outputs/1.zip"}}}, runErr: errors.New("lost receipt")}
			if kind == "database-down" {
				repo.settleErr = errors.New("connection unavailable")
			}
			if kind == "busy" {
				repo.runErr = delivery.ErrExportYield
			}
			if kind == "already-succeeded" {
				repo.record.Task.Status = "succeeded"
			}
			service, _ := delivery.NewExportService(repo, &failingExportCleanupStore{}, NewExportBuffer, delivery.AssetOptions{})
			worker := ExportWorker{Service: service}
			err := worker.Work(context.Background(), &river.Job[ExportArgs]{Args: ExportArgs{TaskID: 1}, JobRow: &rivertype.JobRow{Attempt: 3, MaxAttempts: 3}})
			var snooze *river.JobSnoozeError
			if errors.As(err, &snooze) != (kind == "busy" || kind == "database-down") {
				t.Fatal("lost queue settlement responsibility", err)
			}
			if kind == "settle" && (repo.failed != 1 || repo.cleanup.Path != "outputs/1.zip") {
				t.Fatal(repo.failed, repo.cleanup)
			}
			if kind == "already-succeeded" && repo.failed != 0 {
				t.Fatal("uncertain successful receipt overwritten")
			}
		})
	}
}
func TestExportCleanupLastFailureIsDeferredWithoutHashingTheFile(t *testing.T) {
	repo := &exhaustedExportRepository{record: delivery.ExportRecord{Task: delivery.ExportTask{Base: tasks.Base{ID: 1, Status: "failed"}}}}
	store := &failingExportCleanupStore{err: errors.New("temporary storage outage")}
	service, _ := delivery.NewExportService(repo, store, NewExportBuffer, delivery.AssetOptions{})
	worker := ExportCleanupWorker{Service: service}
	err := worker.Work(context.Background(), &river.Job[ExportCleanupArgs]{Args: ExportCleanupArgs{TaskID: 1, Location: delivery.ObjectRef{Path: "outputs/1.zip"}}, JobRow: &rivertype.JobRow{Attempt: 10, MaxAttempts: 10}})
	var snooze *river.JobSnoozeError
	if !errors.As(err, &snooze) || store.deletes != 1 {
		t.Fatal("cleanup responsibility discarded", err, store.deletes)
	}
	store.err = nil
	if err = worker.Work(context.Background(), &river.Job[ExportCleanupArgs]{Args: ExportCleanupArgs{TaskID: 1, Location: delivery.ObjectRef{Path: "outputs/1.zip"}}, JobRow: &rivertype.JobRow{Attempt: 10, MaxAttempts: 10}}); err != nil {
		t.Fatal(err)
	}
}
