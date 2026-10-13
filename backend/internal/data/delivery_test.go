package data

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"image"
	"image/png"
	"io"
	"poncis/backend/internal/biz"
	"poncis/backend/internal/biz/delivery"
	"poncis/backend/internal/biz/editing"
	"poncis/backend/internal/data/storage"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"
)

type transactionProbeStore struct {
	delivery.ObjectStore
	pool     *pgxpool.Pool
	t        *testing.T
	putCount atomic.Int64
	afterPut func()
	putError error
}

func (s *transactionProbeStore) probe(ctx context.Context, ref delivery.ObjectRef) {
	s.t.Helper()
	bounded, cancel := context.WithTimeout(ctx, 300*time.Millisecond)
	defer cancel()
	connection, err := s.pool.Acquire(bounded)
	if err != nil {
		s.t.Fatal("external storage cannot observe its execution connection", err)
	}
	var transactions int
	// Resolve the accepted task through its frozen path; object paths do not encode database IDs.
	err = connection.QueryRow(bounded, `SELECT count(*) FROM pg_stat_activity s JOIN pg_locks l ON l.pid=s.pid
JOIN export_tasks t ON l.classid::bigint=((hashtextextended('export-execution:'||t.project_id::text||':'||t.format,0)>>32)&4294967295)
 AND l.objid::bigint=(hashtextextended('export-execution:'||t.project_id::text||':'||t.format,0)&4294967295)
WHERE s.datname=current_database() AND s.state='idle in transaction' AND l.locktype='advisory' AND l.granted
 AND t.input_snapshot_json #>> '{output,path}'=$1`, ref.Path).Scan(&transactions)
	connection.Release()
	if err != nil || transactions != 0 {
		s.t.Fatal("external storage is inside a SQL transaction", transactions, err)
	}
}
func (s *transactionProbeStore) Stat(ctx context.Context, ref delivery.ObjectRef) (delivery.ObjectMetadata, error) {
	s.probe(ctx, ref)
	return s.ObjectStore.Stat(ctx, ref)
}
func (s *transactionProbeStore) Put(ctx context.Context, ref delivery.ObjectRef, body io.Reader, meta delivery.PutMetadata) (delivery.ObjectMetadata, error) {
	s.probe(ctx, ref)
	s.putCount.Add(1)
	result, err := s.ObjectStore.Put(ctx, ref, body, meta)
	if s.afterPut != nil {
		s.afterPut()
	}
	if err == nil && s.putError != nil {
		return delivery.ObjectMetadata{}, s.putError
	}
	return result, err
}

func verifyFileNames(t *testing.T, ctx context.Context, actor biz.Actor, repo *EditingRepository, docs *editing.DocumentService, assets *delivery.AssetService, upload delivery.UploadInput, original delivery.Asset, file editing.File, version editing.FileVersion) {
	t.Helper()
	current, err := repo.File(ctx, file.ID)
	if err != nil || current.Name != original.Name || current.DisplayName != "page" {
		t.Fatal("initial file name projection", current, err)
	}
	title := "用户命名的页面"
	current, err = docs.EditFile(ctx, actor, editing.FileEdit{ID: file.ID, ExpectedVersion: current.Version, DisplayName: &title})
	if err != nil || current.Name != "page.png" || current.DisplayName != title {
		t.Fatal("display rename changed the actual filename", current, err)
	}
	unchanged, err := assets.Get(ctx, original.ID)
	if err != nil || unchanged.Name != original.Name || unchanged.DisplayName != original.DisplayName || unchanged.Location != original.Location {
		t.Fatal("file title update rewrote the stored original", unchanged, err)
	}
	upload.Name, upload.RequestKey = "replacement.PNG", "replacement-image"
	upload.ExcludeFileID = &file.ID
	upload.Body = bytes.NewReader(imageBody(t))
	replacement, err := assets.Upload(ctx, actor, upload)
	if err != nil || replacement.Name != "replacement.PNG" || replacement.DisplayName != "replacement" {
		t.Fatal("replacement asset filename", replacement, err)
	}
	fresh, err := docs.NewVersion(ctx, actor, editing.VersionDraft{FileID: file.ID, AssetID: &replacement.ID, ExpectedVersion: current.Version})
	if err != nil {
		t.Fatal(err)
	}
	current, err = repo.File(ctx, file.ID)
	if err != nil || current.Name != replacement.Name || current.DisplayName != title || current.ActiveVersionID == nil || *current.ActiveVersionID != fresh.ID {
		t.Fatal("new version changed the title or retained the wrong actual name", current, err)
	}
	current, err = docs.Activate(ctx, actor, editing.Activation{FileID: file.ID, VersionID: version.ID, ExpectedVersion: current.Version})
	if err != nil || current.Name != original.Name || current.DisplayName != title {
		t.Fatal("historical activation did not restore the real filename independently of the title", current, err)
	}
}

func imageBody(t *testing.T) []byte {
	t.Helper()
	var buffer bytes.Buffer
	if err := png.Encode(&buffer, image.NewRGBA(image.Rect(0, 0, 2, 3))); err != nil {
		t.Fatal(err)
	}
	return buffer.Bytes()
}

func verifyDelivery(t *testing.T, ctx context.Context, pool *pgxpool.Pool, actorID int64, otherActor int64, workID int64) {
	t.Helper()
	cfg := pool.Config().Copy()
	cfg.MaxConns = 4
	deliveryPool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer deliveryPool.Close()
	pool = deliveryPool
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
	reject := func(err error, code biz.Code) {
		t.Helper()
		var failure *biz.Error
		if !errors.As(err, &failure) || failure.Code != code {
			t.Fatal(code, err)
		}
	}
	projectID := fixtureID()
	exec(`INSERT INTO projects(id,project_set_id,name) VALUES($1,$2,'delivery acceptance')`, projectID, workID)
	var targetID int64
	if err := pool.QueryRow(ctx, `SELECT id FROM targets WHERE project_id=$1`, projectID).Scan(&targetID); err != nil {
		t.Fatal(err)
	}
	workers := river.NewWorkers()
	river.AddWorker(workers, &ExportWorker{})
	river.AddWorker(workers, &ExportCleanupWorker{})
	queue, err := river.NewClient(riverpgxv5.New(pool), &river.Config{Schema: "app", Workers: workers})
	if err != nil {
		t.Fatal(err)
	}
	repository, err := NewDeliveryRepository(pool, queue)
	if err != nil {
		t.Fatal(err)
	}
	local, err := storage.NewStorage(storage.Config{StorageProvider: "local", LocalStorageDir: t.TempDir(), PublicURL: "http://example.test", SessionSecret: strings.Repeat("s", 32)}, false)
	if err != nil {
		t.Fatal(err)
	}
	store := &transactionProbeStore{ObjectStore: local, pool: pool, t: t}
	options := delivery.AssetOptions{FilePrefix: "files/", OutputPrefix: "outputs/", UploadLimit: 1024 * 1024, URLTTL: time.Minute}
	assets, err := delivery.NewAssetService(repository, store, options)
	if err != nil {
		t.Fatal(err)
	}
	exports, err := delivery.NewExportService(repository, store, NewExportBuffer, options)
	if err != nil {
		t.Fatal(err)
	}
	actor := biz.Actor{ID: actorID}
	var original bytes.Buffer
	if err := png.Encode(&original, image.NewRGBA(image.Rect(0, 0, 2, 3))); err != nil {
		t.Fatal(err)
	}
	body := original.Bytes()
	sum := sha256.Sum256(body)
	upload := delivery.UploadInput{ProjectID: projectID, Name: "page.png", Kind: "image", RequestKey: "upload", Checksum: hex.EncodeToString(sum[:]), ContentType: "image/png", Size: int64(len(body)), Body: bytes.NewReader(body)}
	asset, err := assets.Upload(ctx, actor, upload)
	if err != nil || asset.Status != "ready" || asset.Location.Path == "" || asset.ProjectID == nil || *asset.ProjectID != projectID {
		t.Fatal(asset, err)
	}
	if asset.Width == nil || *asset.Width != 2 || asset.Height == nil || *asset.Height != 3 {
		t.Fatal("upload lost dimensions derived from the offered image", asset)
	}
	if asset.Name != "page.png" || asset.DisplayName != "page" {
		t.Fatal("upload did not separate the original filename from its display title", asset)
	}
	if !strings.HasPrefix(asset.Location.Path, options.FilePrefix) || !strings.HasSuffix(asset.Location.Path, ".png") || asset.Location.Path == options.FilePrefix+strconv.FormatInt(asset.ID, 10)+".png" {
		t.Fatal("upload path was not allocated independently of the database identifier", asset.Location)
	}
	verifyExportAccessLock(t, ctx, pool, actorID, asset.ID)
	again, err := assets.Upload(ctx, actor, upload)
	if err != nil || again.ID != asset.ID || again.Location != asset.Location || store.putCount.Load() != 1 {
		t.Fatal("idempotent upload wrote another object", again, err, store.putCount.Load())
	}
	wrong := upload
	wrong.Checksum = "different"
	_, err = assets.Upload(ctx, actor, wrong)
	reject(err, biz.CodeConflict)
	// Archiving during external I/O wins over completion and every later retry.
	archival := upload
	archival.RequestKey = "archive-during-upload"
	archival.Body = bytes.NewReader(body)
	store.afterPut = func() {
		exec(`UPDATE assets SET status='archived' WHERE project_id=$1 AND operation_key=$2`, projectID, strconv.FormatInt(actor.ID, 10)+":"+archival.RequestKey)
	}
	_, err = assets.Upload(ctx, actor, archival)
	store.afterPut = nil
	reject(err, biz.CodeConflict)
	var archivedID int64
	if err = pool.QueryRow(ctx, `SELECT id FROM assets WHERE project_id=$1 AND operation_key=$2 AND status='archived'`, projectID, strconv.FormatInt(actor.ID, 10)+":"+archival.RequestKey).Scan(&archivedID); err != nil {
		t.Fatal("upload completion resurrected archived asset", err)
	}
	archivedPuts := store.putCount.Load()
	_, err = assets.Upload(ctx, actor, archival)
	reject(err, biz.CodeConflict)
	if store.putCount.Load() != archivedPuts {
		t.Fatal("retry wrote archived asset")
	}
	if err = repository.MarkUploadFailed(ctx, archivedID); err != nil || count(`SELECT count(*) FROM assets WHERE id=$1 AND status='archived'`, archivedID) != 1 {
		t.Fatal("upload failure downgraded archived asset", err)
	}
	edits, err := NewEditingRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	docs, err := editing.NewDocumentService(edits)
	if err != nil {
		t.Fatal(err)
	}
	text, err := editing.NewService(edits)
	if err != nil {
		t.Fatal(err)
	}
	file, err := docs.CreateFile(ctx, actor, editing.FileDraft{ProjectID: projectID, Name: "page.png", Kind: "image"})
	if err != nil {
		t.Fatal(err)
	}
	version, err := docs.NewVersion(ctx, actor, editing.VersionDraft{FileID: file.ID, AssetID: &asset.ID, ExpectedVersion: file.Version})
	if err != nil {
		t.Fatal(err)
	}
	verifyFileNames(t, ctx, actor, edits, docs, assets, upload, asset, file, version)
	x, y, position := 0.3, 0.4, "inside"
	source, err := docs.AddSource(ctx, actor, editing.SourceDraft{VersionID: version.ID, Source: editing.Source{Content: "原文", X: &x, Y: &y, PositionType: &position, OrderKey: 1}})
	if err != nil {
		t.Fatal(err)
	}
	translated, err := text.SaveTranslation(ctx, actor, editing.SaveTranslationCommand{SourceID: source.ID, TargetID: targetID, Content: "frozen translation"})
	if err != nil {
		t.Fatal(err)
	}
	exec(`UPDATE translations SET selected=true,selector_id=$2,selected_at=now() WHERE id=$1`, translated.ID, actorID)
	input := delivery.ExportInput{Format: "zip", Mode: "selected_only"}
	id, err := exports.Create(ctx, actor, projectID, "export", input)
	if err != nil || id == 0 {
		t.Fatal(id, err)
	}
	replay, err := exports.Create(ctx, actor, projectID, "export", input)
	if err != nil || replay != id || count(`SELECT count(*) FROM river_job WHERE kind='export' AND (args->>'task_id')::bigint=$1`, id) != 1 {
		t.Fatal("export idempotency/atomic queue", replay, err)
	}
	verifyWaitingExportReplay(t, ctx, pool, actorID, projectID, input)
	wrongExport := input
	wrongExport.Format = "labelplus"
	_, err = exports.Create(ctx, actor, projectID, "export", wrongExport)
	reject(err, biz.CodeConflict)
	snapshot, err := exports.Get(ctx, id)
	if err != nil || len(snapshot.Snapshot.Files) != 1 || snapshot.Snapshot.Files[0].Sources[0].Content != "frozen translation" || snapshot.Snapshot.Files[0].Path != "page.png" || snapshot.Snapshot.Files[0].DisplayName != "用户命名的页面" || snapshot.Snapshot.CreatedAt.IsZero() {
		t.Fatal(snapshot, err)
	}
	_, err = text.SaveTranslation(ctx, biz.Actor{ID: otherActor}, editing.SaveTranslationCommand{SourceID: source.ID, TargetID: targetID, Content: "later manual text"})
	if err != nil {
		t.Fatal(err)
	}
	// Accepted jobs do not look up changing account roles while running.
	exec(`UPDATE users SET disabled=true WHERE id=$1`, actorID)
	if err = exports.Run(ctx, id); err != nil {
		t.Fatal(err)
	}
	done, err := exports.Get(ctx, id)
	if err != nil || done.Task.Status != "succeeded" || done.Task.ArtifactAssetID == nil {
		t.Fatal(done, err)
	}
	artifact, err := assets.Get(ctx, *done.Task.ArtifactAssetID)
	if err != nil {
		t.Fatal(err)
	}
	object, err := local.Open(ctx, artifact.Location)
	if err != nil {
		t.Fatal(err)
	}
	zipped, err := io.ReadAll(object)
	object.Close()
	if err != nil {
		t.Fatal(err)
	}
	archive, err := zip.NewReader(bytes.NewReader(zipped), int64(len(zipped)))
	if err != nil {
		t.Fatal(err)
	}
	entries := map[string][]byte{}
	for _, entry := range archive.File {
		f, err := entry.Open()
		if err != nil {
			t.Fatal(err)
		}
		entries[entry.Name], err = io.ReadAll(f)
		f.Close()
		if err != nil {
			t.Fatal(err)
		}
	}
	if !bytes.Equal(entries["images/page.png"], body) || !bytes.Contains(entries["translations.txt"], []byte("frozen translation")) || bytes.Contains(entries["translations.txt"], []byte("later manual text")) || len(entries["project.json"]) == 0 {
		t.Fatal("frozen ZIP content differs")
	}
	puts := store.putCount.Load()
	if err = exports.Run(ctx, id); err != nil || store.putCount.Load() != puts {
		t.Fatal("terminal task reran", err)
	}
	_, err = exports.Cancel(ctx, actor, id)
	reject(err, biz.CodeConflict)
	exec(`UPDATE users SET disabled=false WHERE id=$1`, actorID)
	cancelID, err := exports.Create(ctx, actor, projectID, "cancel-during-output", delivery.ExportInput{})
	if err != nil {
		t.Fatal(err)
	}
	store.afterPut = func() {
		_, cancelErr := exports.Cancel(ctx, actor, cancelID)
		if cancelErr != nil {
			t.Fatal(cancelErr)
		}
	}
	if err = exports.Run(ctx, cancelID); err != nil {
		t.Fatal(err)
	}
	store.afterPut = nil
	cancelled, err := exports.Get(ctx, cancelID)
	if err != nil || cancelled.Task.Status != "cancelled" || cancelled.Task.ArtifactAssetID != nil {
		t.Fatal("cancelled task overwritten", cancelled, err)
	}
	rollbackID, err := exports.Create(ctx, actor, projectID, "rollback-artifact", delivery.ExportInput{})
	if err != nil {
		t.Fatal(err)
	}
	before := count(`SELECT count(*) FROM assets WHERE project_id=$1 AND purpose='export'`, projectID)
	exec(`CREATE FUNCTION app.test_reject_export_notify() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN IF NEW.object_id='` + strconv.FormatInt(rollbackID, 10) + `' THEN RAISE EXCEPTION 'synthetic final export failure' USING ERRCODE='23514'; END IF; RETURN NEW; END $$`)
	exec(`CREATE TRIGGER test_reject_export_notify BEFORE INSERT ON outbox FOR EACH ROW EXECUTE FUNCTION app.test_reject_export_notify()`)
	if err = exports.Run(ctx, rollbackID); err == nil {
		t.Fatal("failed export notification accepted")
	}
	failed, err := exports.Get(ctx, rollbackID)
	if err != nil || failed.Task.Status != "failed" || failed.Task.ArtifactAssetID != nil || count(`SELECT count(*) FROM assets WHERE project_id=$1 AND purpose='export'`, projectID) != before {
		t.Fatal("artifact/final status leaked", failed, err)
	}
	exec(`DROP TRIGGER test_reject_export_notify ON outbox`)
	exec(`DROP FUNCTION app.test_reject_export_notify()`)
	if err = exports.Run(ctx, rollbackID); err != nil {
		t.Fatal("terminal task repeat", err)
	}
	failed, err = exports.Get(ctx, rollbackID)
	if err != nil || failed.Task.Status != "failed" {
		t.Fatal(failed, err)
	}
	verifyExportManagement(t, ctx, pool, repository, exports, store, options, actor, otherActor, projectID)
}

// Final export access reads must hold the asset's state until the task receipt commits.
// Without a shared lock an administrator could block the original in the intervening window.
func verifyExportAccessLock(t *testing.T, ctx context.Context, pool *pgxpool.Pool, actorID, assetID int64) {
	t.Helper()
	cfg := pool.Config()
	cfg.MaxConns = 2
	parallel, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer parallel.Close()
	bounded, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	held, release := make(chan struct{}), make(chan struct{})
	defer func() {
		select {
		case <-release:
		default:
			close(release)
		}
	}()
	readDone, updateDone := make(chan error, 1), make(chan error, 1)
	repository := &DeliveryRepository{db: parallel}
	go func() {
		readDone <- repository.WithinExport(bounded, actorID, func(w delivery.ExportWriter) error {
			value, err := w.Asset(bounded, assetID)
			if err != nil {
				return err
			}
			if value.Status != "ready" || value.AccessState != "open" {
				return errors.New("export access probe did not read the ready original")
			}
			close(held)
			select {
			case <-release:
				return nil
			case <-bounded.Done():
				return bounded.Err()
			}
		})
	}()
	select {
	case <-held:
	case err := <-readDone:
		t.Fatal("export access read failed", err)
	case <-bounded.Done():
		t.Fatal(bounded.Err())
	}
	pid := make(chan uint32, 1)
	go func() {
		conn, err := parallel.Acquire(bounded)
		if err != nil {
			updateDone <- err
			return
		}
		defer conn.Release()
		pid <- conn.Conn().PgConn().PID()
		_, err = conn.Exec(bounded, `UPDATE assets SET access_state='blocked' WHERE id=$1`, assetID)
		updateDone <- err
	}()
	var backendPID uint32
	select {
	case backendPID = <-pid:
	case err := <-updateDone:
		t.Fatal("could not begin concurrent asset block", err)
	case <-bounded.Done():
		t.Fatal(bounded.Err())
	}
	for {
		select {
		case err := <-updateDone:
			t.Fatal("asset block bypassed the final export access lock", err)
		default:
		}
		var waiting bool
		if err = pool.QueryRow(bounded, `SELECT EXISTS(SELECT 1 FROM pg_stat_activity WHERE pid=$1 AND wait_event_type='Lock')`, backendPID).Scan(&waiting); err != nil {
			t.Fatal(err)
		}
		if waiting {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	close(release)
	if err = <-readDone; err != nil {
		t.Fatal(err)
	}
	if err = <-updateDone; err != nil {
		t.Fatal("asset block did not resume after export access commit", err)
	}
	if _, err = pool.Exec(ctx, `UPDATE assets SET access_state='open' WHERE id=$1`, assetID); err != nil {
		t.Fatal(err)
	}
}

// A request which has already begun must see the receipt committed while it waits for its key.
func verifyWaitingExportReplay(t *testing.T, ctx context.Context, pool *pgxpool.Pool, actorID, projectID int64, input delivery.ExportInput) {
	t.Helper()
	cfg := pool.Config()
	cfg.MaxConns = 2
	parallel, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer parallel.Close()
	repository := &DeliveryRepository{db: parallel}
	held, release := make(chan struct{}), make(chan struct{})
	defer func() {
		select {
		case <-release:
		default:
			close(release)
		}
	}()
	finished := make(chan error, 2)
	var first, second int64
	key := "concurrent-export-receipt"
	go func() {
		finished <- repository.WithinExport(ctx, actorID, func(w delivery.ExportWriter) error {
			var err error
			first, err = w.Operation(ctx, projectID, actorID, key, input, func() (int64, error) {
				close(held)
				select {
				case <-release:
				case <-ctx.Done():
					return 0, ctx.Err()
				}
				return 9007199254740993, nil
			})
			return err
		})
	}()
	select {
	case <-held:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	go func() {
		finished <- repository.WithinExport(ctx, actorID, func(w delivery.ExportWriter) error {
			var err error
			second, err = w.Operation(ctx, projectID, actorID, key, input, func() (int64, error) {
				return 0, errors.New("waiting request reran committed operation")
			})
			return err
		})
	}()
	deadline := time.Now().Add(time.Second)
	for {
		var waiting bool
		if err := pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM pg_stat_activity WHERE datname=current_database() AND wait_event='advisory')`).Scan(&waiting); err != nil {
			t.Fatal(err)
		}
		if waiting {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("second request did not wait on the receipt key")
		}
		time.Sleep(5 * time.Millisecond)
	}
	close(release)
	for range 2 {
		if err := <-finished; err != nil {
			t.Fatal(err)
		}
	}
	if first != second || first != 9007199254740993 {
		t.Fatal("receipt lost identity", first, second)
	}
}
