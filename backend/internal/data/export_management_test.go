package data

import (
	"context"
	"errors"
	"io"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"poncis/backend/internal/biz"
	"poncis/backend/internal/biz/delivery"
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

func verifyExportManagement(t *testing.T, ctx context.Context, pool *pgxpool.Pool, repository *DeliveryRepository, exports *delivery.ExportService, store *transactionProbeStore, options delivery.AssetOptions, actor biz.Actor, otherActor, projectID int64) {
	t.Helper()
	create := func(key string, input delivery.ExportInput) int64 {
		t.Helper()
		id, err := exports.Create(ctx, actor, projectID, key, input)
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
	stable := create("stable-output", delivery.ExportInput{})
	frozen := get(stable)
	if frozen.Snapshot.Output == nil || !strings.HasPrefix(frozen.Snapshot.Output.Path, options.OutputPrefix) || !strings.HasSuffix(frozen.Snapshot.Output.Path, ".txt") || frozen.Snapshot.Output.Path == options.OutputPrefix+strconv.FormatInt(stable, 10)+".txt" || frozen.Task.TargetID != frozen.Snapshot.Project.TargetID {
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
	if _, err := store.ObjectStore.Stat(ctx, *frozen.Snapshot.Output); err != nil {
		t.Fatal("retry used runtime output instead of frozen reference", err)
	}
	// A lost SQL receipt must not turn the committed artifact into a failed, cleaned object.
	uncertain := create("uncertain-commit", delivery.ExportInput{})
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
	duplicate := create("concurrent-run", delivery.ExportInput{})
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
		if err != nil {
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
			input.Format, input.Mode = "zip", "selected_only"
		} else if index%2 == 0 {
			input.Mode = "selected_only"
		}
		ids[index] = create("retention-"+time.Unix(int64(index), 0).Format("150405"), input)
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
	failed := create("retention-failed", delivery.ExportInput{})
	store.afterPut = func() {
		exec(`UPDATE assets SET access_state='blocked' WHERE project_id=$1 AND purpose='source_image'`, projectID)
	}
	// ZIP uses original access on the final receipt, producing a failure after the object exists.
	failedZIP := create("retention-failed-zip", delivery.ExportInput{Format: "zip"})
	if err := exports.Run(ctx, failedZIP); err == nil || get(failedZIP).Task.Status != "failed" {
		t.Fatal("late access block did not fail export", err)
	}
	store.afterPut = nil
	exec(`UPDATE assets SET access_state='open' WHERE project_id=$1 AND purpose='source_image'`, projectID)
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
	if _, err := exports.Cancel(ctx, actor, failed); err != nil {
		t.Fatal(err)
	}
	var jobs int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM river_job WHERE kind='export_cleanup' AND (args->>'task_id')::bigint=$1`, failed).Scan(&jobs); err != nil || jobs != 1 {
		t.Fatal("cancellation did not persist one cleanup job", jobs, err)
	}
	if _, err := exports.Cancel(ctx, actor, failed); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM river_job WHERE kind='export_cleanup' AND (args->>'task_id')::bigint=$1`, failed).Scan(&jobs); err != nil || jobs != 1 {
		t.Fatal("repeated cancellation duplicated cleanup", jobs, err)
	}

	latest := ids[len(ids)-1]
	if err := exports.Remove(ctx, biz.Actor{ID: otherActor}, latest); err == nil {
		t.Fatal("another member removed creator artifact")
	}
	if err := exports.Remove(ctx, actor, latest); err != nil {
		t.Fatal(err)
	}
	if err := exports.Remove(ctx, actor, latest); err != nil {
		t.Fatal("repeated removal was not idempotent", err)
	}
	for repeat := 0; repeat < 2; repeat++ {
		if err := exports.Cleanup(ctx, latest, *get(latest).Snapshot.Output); err != nil {
			t.Fatal("cleanup was not idempotent", err)
		}
	}
	if get(latest).Task.Status != "succeeded" || available() != delivery.ExportArtifactLimit-1 {
		t.Fatal("removal lost history or stayed downloadable")
	}

	// The project boundary is part of the read query; project authorization belongs to HTTP once.
	foreignProject := fixtureID()
	exec(`INSERT INTO projects(id,project_set_id,name) SELECT $1,project_set_id,'foreign export project' FROM projects WHERE id=$2`, foreignProject, projectID)
	foreignExport, err := exports.Create(ctx, actor, foreignProject, "foreign-export", delivery.ExportInput{})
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
