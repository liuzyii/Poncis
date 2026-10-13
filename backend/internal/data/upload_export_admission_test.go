package data

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"

	"poncis/backend/internal/biz"
	"poncis/backend/internal/biz/delivery"
	"poncis/backend/internal/biz/editing"
	"poncis/backend/internal/data/storage"
)

type blockingExportPublicationStore struct {
	delivery.ExportStore
	firstPath string
	entered   chan<- struct{}
	release   <-chan struct{}
	next      chan<- struct{}
}

func (s blockingExportPublicationStore) Put(ctx context.Context, ref delivery.ObjectRef, body io.Reader, meta delivery.PutMetadata) (delivery.ObjectMetadata, error) {
	if ref.Path == s.firstPath {
		s.entered <- struct{}{}
		select {
		case <-s.release:
		case <-ctx.Done():
			return delivery.ObjectMetadata{}, ctx.Err()
		}
	} else {
		s.next <- struct{}{}
	}
	return s.ExportStore.Put(ctx, ref, body, meta)
}

// The caller has initialized a fresh disposable PostgreSQL database. All storage
// writes stay in t.TempDir; every case creates its own project under the shared fixture set.
func verifyUploadExportAdmission(t *testing.T, ctx context.Context, pool *pgxpool.Pool, actorID, otherActorID, setID int64) {
	t.Helper()
	config := pool.Config().Copy()
	config.MaxConns = 4
	parallelPool, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		t.Fatal(err)
	}
	defer parallelPool.Close()
	pool = parallelPool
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
	edits, err := NewEditingRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	docs, err := editing.NewDocumentService(edits)
	if err != nil {
		t.Fatal(err)
	}
	local, err := storage.NewStorage(storage.Config{StorageProvider: "local", LocalStorageDir: t.TempDir(), PublicURL: "http://example.test", SessionSecret: strings.Repeat("s", 32)}, false)
	if err != nil {
		t.Fatal(err)
	}
	store := &transactionProbeStore{ObjectStore: local, pool: pool, t: t}
	options := delivery.AssetOptions{FilePrefix: "files/", OutputPrefix: "outputs/", UploadLimit: delivery.MaxImageUploadBytes, URLTTL: time.Minute}
	assets, err := delivery.NewAssetService(repository, store, options)
	if err != nil {
		t.Fatal(err)
	}
	exports, err := delivery.NewExportService(repository, store, NewExportBuffer, options)
	if err != nil {
		t.Fatal(err)
	}
	actor, otherActor := biz.Actor{ID: actorID}, biz.Actor{ID: otherActorID}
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
	project := func(name string) int64 {
		t.Helper()
		id := fixtureID()
		exec(`INSERT INTO projects(id,project_set_id,name) VALUES($1,$2,$3)`, id, setID, name)
		return id
	}
	seedPages := func(projectID int64, total int) {
		t.Helper()
		exec(`INSERT INTO files(project_id,name,display_name,kind) SELECT $1,'page-'||n||'.png','page-'||n,'image' FROM generate_series(1,$2::int) n`, projectID, total)
	}
	reject := func(t *testing.T, err error, code biz.Code, message string) {
		t.Helper()
		var failure *biz.Error
		if !errors.As(err, &failure) || failure.Code != code || !strings.Contains(failure.Message, message) {
			t.Fatalf("expected %s containing %q, got %v", code, message, err)
		}
	}
	body := imageBody(t)
	checksum := sha256.Sum256(body)
	upload := func(projectID int64, name, key string, exclude *int64) (delivery.Asset, error) {
		return assets.Upload(ctx, actor, delivery.UploadInput{ProjectID: projectID, ExcludeFileID: exclude, Name: name, Kind: "image", RequestKey: key, Checksum: hex.EncodeToString(checksum[:]), ContentType: "image/png", Size: int64(len(body)), Body: bytes.NewReader(body)})
	}

	t.Run("zip-freezes-and-includes-original-text-and-reference-attachments", func(t *testing.T) {
		projectID := project("complete downloadable assets")
		// The UI creates flat files; a migrated file tree still needs its relative paths.
		folderID := fixtureID()
		exec(`INSERT INTO files(id,project_id,name,display_name,kind) VALUES($1,$2,'reference','reference','folder')`, folderID, projectID)
		originals := map[string]string{"originals/reference/source.txt": "原始文本\r\n第二行\n", "attachments/reference/layout.pdf": "%PDF-1.4\nsynthetic reference\x00"}
		for _, item := range []struct{ kind, name, contentType, body string }{
			{"text", "source.txt", "text/plain", originals["originals/reference/source.txt"]},
			{"attachment", "layout.pdf", "application/pdf", originals["attachments/reference/layout.pdf"]},
		} {
			sum := sha256.Sum256([]byte(item.body))
			asset, err := assets.Upload(ctx, actor, delivery.UploadInput{ProjectID: projectID, Name: item.name, Kind: item.kind, RequestKey: item.name,
				Checksum: hex.EncodeToString(sum[:]), ContentType: item.contentType, Size: int64(len(item.body)), Body: strings.NewReader(item.body)})
			if err != nil {
				t.Fatal(err)
			}
			file, err := docs.CreateFile(ctx, actor, editing.FileDraft{ProjectID: projectID, Name: item.name, Kind: item.kind})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := docs.NewVersion(ctx, actor, editing.VersionDraft{FileID: file.ID, AssetID: &asset.ID, ExpectedVersion: file.Version}); err != nil {
				t.Fatal(err)
			}
			exec(`UPDATE files SET parent_id=$2 WHERE id=$1`, file.ID, folderID)
		}
		manual, err := docs.CreateFile(ctx, actor, editing.FileDraft{ProjectID: projectID, Name: "manual.txt", Kind: "text"})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := docs.NewVersion(ctx, actor, editing.VersionDraft{FileID: manual.ID, ExpectedVersion: manual.Version}); err != nil {
			t.Fatal(err)
		}
		id, err := exports.Create(ctx, actor, projectID, "complete-assets", delivery.ExportInput{Format: "zip", Mode: "draft"})
		if err != nil {
			t.Fatal(err)
		}
		record, err := exports.Get(ctx, id)
		if err != nil || len(record.Snapshot.Files) != 3 {
			t.Fatal("freeze omitted a downloadable file", record.Snapshot.Files, err)
		}
		for _, file := range record.Snapshot.Files {
			if file.FileID == manual.ID {
				if file.AssetID != nil || file.ObjectRef != nil {
					t.Fatal("manual text invented an uploaded original", file)
				}
			} else if file.AssetID == nil || file.ObjectRef == nil || file.ObjectRef.Path == "" {
				t.Fatal("freeze omitted an uploaded original reference", file)
			}
		}
		if err := exports.Run(ctx, id); err != nil {
			t.Fatal(err)
		}
		record, err = exports.Get(ctx, id)
		if err != nil || record.Task.Status != "succeeded" || record.Task.ArtifactAssetID == nil {
			t.Fatal("complete asset export did not succeed", record.Task, err)
		}
		artifact, err := repository.Asset(ctx, *record.Task.ArtifactAssetID)
		if err != nil {
			t.Fatal(err)
		}
		stream, err := local.Open(ctx, artifact.Location)
		if err != nil {
			t.Fatal(err)
		}
		raw, err := io.ReadAll(stream)
		stream.Close()
		if err != nil {
			t.Fatal(err)
		}
		archive, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
		if err != nil {
			t.Fatal(err)
		}
		for _, entry := range archive.File {
			if expected, found := originals[entry.Name]; found {
				reader, err := entry.Open()
				if err != nil {
					t.Fatal(err)
				}
				body, err := io.ReadAll(reader)
				reader.Close()
				if err != nil || string(body) != expected {
					t.Fatal("export changed uploaded original bytes", entry.Name, err)
				}
				delete(originals, entry.Name)
			}
		}
		if len(originals) != 0 {
			t.Fatal("ZIP omitted uploaded files", originals)
		}
	})

	t.Run("page-256-accepted-257-rejected", func(t *testing.T) {
		id := project("page capacity")
		seedPages(id, 255)
		exec(`INSERT INTO files(project_id,name,display_name,kind) VALUES($1,'folder','folder','folder'),($1,'notes.bin','notes','attachment')`, id)
		last, err := docs.CreateFile(ctx, actor, editing.FileDraft{ProjectID: id, Name: "last.txt", Kind: "text"})
		if err != nil || last.ID == 0 {
			t.Fatal("256th image/text page was refused", err)
		}
		_, err = docs.CreateFile(ctx, actor, editing.FileDraft{ProjectID: id, Name: "overflow.png", Kind: "image"})
		reject(t, err, biz.CodeConflict, "256")
		if count(`SELECT count(*) FROM files WHERE project_id=$1 AND NOT archived AND kind IN ('image','text')`, id) != 256 {
			t.Fatal("rejected 257th page was persisted")
		}
		puts := store.putCount.Load()
		_, err = upload(id, "overflow.png", "capacity-upload", nil)
		reject(t, err, biz.CodeConflict, "256")
		if store.putCount.Load() != puts || count(`SELECT count(*) FROM assets WHERE project_id=$1`, id) != 0 {
			t.Fatal("capacity rejection happened after an asset or storage write")
		}
		if err := docs.DeleteFile(ctx, actor, editing.FileDelete{ID: last.ID, ExpectedVersion: last.Version}); err != nil {
			t.Fatal(err)
		}
		if _, err = docs.CreateFile(ctx, actor, editing.FileDraft{ProjectID: id, Name: "after-deletion.png", Kind: "image"}); err != nil {
			t.Fatal("deleting a page did not release capacity", err)
		}
	})

	t.Run("concurrent-page-intake-cannot-exceed-256", func(t *testing.T) {
		id := project("concurrent page capacity")
		seedPages(id, 255)
		start := make(chan struct{})
		results := make(chan error, 2)
		for index := 0; index < 2; index++ {
			go func(index int) {
				<-start
				_, err := docs.CreateFile(ctx, actor, editing.FileDraft{ProjectID: id, Name: fmt.Sprintf("concurrent-%d.png", index), Kind: "image"})
				results <- err
			}(index)
		}
		close(start)
		successes, conflicts := 0, 0
		for index := 0; index < 2; index++ {
			if err := <-results; err == nil {
				successes++
			} else {
				reject(t, err, biz.CodeConflict, "256")
				conflicts++
			}
		}
		if successes != 1 || conflicts != 1 || count(`SELECT count(*) FROM files WHERE project_id=$1 AND NOT archived AND kind IN ('image','text')`, id) != 256 {
			t.Fatal("concurrent intake exceeded capacity", successes, conflicts)
		}
	})

	t.Run("physical-names-are-project-wide-display-names-are-not", func(t *testing.T) {
		id := project("physical names")
		folderA, folderB, originalID := fixtureID(), fixtureID(), fixtureID()
		exec(`INSERT INTO files(id,project_id,name,display_name,kind) VALUES($1,$3,'a','a','folder'),($2,$3,'b','b','folder')`, folderA, folderB, id)
		exec(`INSERT INTO files(id,project_id,parent_id,name,display_name,kind) VALUES($1,$2,$3,'same.png','same display','image')`, originalID, id, folderA)
		_, err := pool.Exec(ctx, `INSERT INTO files(project_id,parent_id,name,display_name,kind) VALUES($1,$2,'same.png','other display','image')`, id, folderB)
		reject(t, storageError(err), biz.CodeConflict, "真实文件名")
		_, err = docs.CreateFile(ctx, actor, editing.FileDraft{ProjectID: id, Name: "same.png", Kind: "image"})
		reject(t, err, biz.CodeConflict, "真实文件名")
		puts := store.putCount.Load()
		_, err = upload(id, "same.png", "duplicate-upload", nil)
		reject(t, err, biz.CodeConflict, "真实文件名")
		if store.putCount.Load() != puts || count(`SELECT count(*) FROM assets WHERE project_id=$1`, id) != 0 {
			t.Fatal("filename rejection happened after an asset or storage write")
		}
		second, err := docs.CreateFile(ctx, actor, editing.FileDraft{ProjectID: id, Name: "different.png", Kind: "image"})
		if err != nil {
			t.Fatal(err)
		}
		title := "same display"
		second, err = docs.EditFile(ctx, actor, editing.FileEdit{ID: second.ID, ExpectedVersion: second.Version, DisplayName: &title})
		if err != nil || second.DisplayName != title || second.Name != "different.png" {
			t.Fatal("repeated editable display name was refused or changed physical name", second, err)
		}
		otherProject := project("same name in another project")
		if _, err = docs.CreateFile(ctx, actor, editing.FileDraft{ProjectID: otherProject, Name: "same.png", Kind: "image"}); err != nil {
			t.Fatal("another project's filename was treated as a duplicate", err)
		}
		exec(`UPDATE files SET archived=true WHERE id=$1`, originalID)
		if _, err = docs.CreateFile(ctx, actor, editing.FileDraft{ProjectID: id, Name: "same.png", Kind: "image"}); err != nil {
			t.Fatal("archived filename was not released", err)
		}
	})

	t.Run("replacement-can-reuse-its-own-name-at-page-capacity", func(t *testing.T) {
		id := project("same name replacement")
		original, err := upload(id, "same.png", "original", nil)
		if err != nil {
			t.Fatal(err)
		}
		file, err := docs.CreateFile(ctx, actor, editing.FileDraft{ProjectID: id, Name: original.Name, Kind: "image"})
		if err != nil {
			t.Fatal(err)
		}
		page, err := docs.NewVersion(ctx, actor, editing.VersionDraft{FileID: file.ID, AssetID: &original.ID, ExpectedVersion: file.Version})
		if err != nil {
			t.Fatal(err)
		}
		seedPages(id, 255)
		replacement, err := upload(id, "same.png", "replacement", &file.ID)
		if err != nil || replacement.ID == original.ID || replacement.Location == original.Location {
			t.Fatal("own-name replacement reused storage or consumed new-page capacity", replacement, err)
		}
		current, err := edits.File(ctx, file.ID)
		if err != nil {
			t.Fatal(err)
		}
		replaced, err := docs.ReplaceImage(ctx, actor, editing.ImageReplacement{FileID: file.ID, AssetID: replacement.ID, ExpectedVersion: current.Version})
		if err != nil || replaced.ID != page.ID || replaced.AssetID == nil || *replaced.AssetID != replacement.ID {
			t.Fatal("image replacement did not preserve the page", replaced, err)
		}
		puts := store.putCount.Load()
		_, err = upload(id, "page-1.png", "replacement-other-name", &file.ID)
		reject(t, err, biz.CodeConflict, "真实文件名")
		if store.putCount.Load() != puts {
			t.Fatal("replacement overwrote another page's filename after storage write")
		}
	})

	t.Run("archived-project-rejected-before-storage", func(t *testing.T) {
		id := project("archived upload")
		exec(`UPDATE projects SET status='archived' WHERE id=$1`, id)
		puts := store.putCount.Load()
		_, err := upload(id, "page.png", "archived-upload", nil)
		reject(t, err, biz.CodeConflict, "已归档")
		if store.putCount.Load() != puts || count(`SELECT count(*) FROM assets WHERE project_id=$1`, id) != 0 {
			t.Fatal("archived upload reserved an asset or wrote storage")
		}
	})

	for _, status := range []string{"queued", "running"} {
		t.Run(status+"-format-slot-is-independent-of-mode-scope-actor", func(t *testing.T) {
			id := project(status + " format admission")
			file, err := docs.CreateFile(ctx, actor, editing.FileDraft{ProjectID: id, Name: "scope.txt", Kind: "text"})
			if err != nil {
				t.Fatal(err)
			}
			if _, err = docs.NewVersion(ctx, actor, editing.VersionDraft{FileID: file.ID, ExpectedVersion: file.Version}); err != nil {
				t.Fatal(err)
			}
			first, err := exports.Create(ctx, actor, id, "first", delivery.ExportInput{Format: "labelplus"})
			if err != nil {
				t.Fatal(err)
			}
			if status == "running" {
				if _, claimed, err := repository.ClaimExport(ctx, first); err != nil || !claimed {
					t.Fatal("could not mark accepted task running", claimed, err)
				}
			}
			for index, attempt := range []struct {
				actor biz.Actor
				input delivery.ExportInput
			}{
				{actor, delivery.ExportInput{Format: "labelplus"}},
				{actor, delivery.ExportInput{Format: "labelplus", Mode: "selected_only"}},
				{actor, delivery.ExportInput{Format: "labelplus", ScopeFileID: &file.ID}},
				{otherActor, delivery.ExportInput{Format: "labelplus"}},
			} {
				_, err := exports.Create(ctx, attempt.actor, id, fmt.Sprintf("blocked-%d", index), attempt.input)
				reject(t, err, biz.CodeConflict, "相同格式")
			}
			if count(`SELECT count(*) FROM export_tasks WHERE project_id=$1`, id) != 1 || count(`SELECT count(*) FROM river_job j JOIN export_tasks t ON (j.args->>'task_id')::bigint=t.id WHERE j.kind='export' AND t.project_id=$1`, id) != 1 {
				t.Fatal("rejected export persisted a task or queue job")
			}
			retry, err := exports.Create(ctx, actor, id, "first", delivery.ExportInput{Format: "labelplus"})
			if err != nil || retry != first {
				t.Fatal("same-key replay was blocked by its own format slot", retry, err)
			}
			if _, err = exports.Create(ctx, otherActor, id, "different-format", delivery.ExportInput{Format: "zip", Mode: "selected_only", ScopeFileID: &file.ID}); err != nil {
				t.Fatal("different format could not be accepted concurrently", err)
			}
			if count(`SELECT count(*) FROM export_tasks WHERE project_id=$1 AND status IN ('queued','running')`, id) != 2 {
				t.Fatal("different format did not acquire its own slot")
			}
		})
	}

	t.Run("concurrent-export-admission-has-one-task-and-job", func(t *testing.T) {
		id := project("concurrent export admission")
		start := make(chan struct{})
		results := make(chan error, 2)
		for index, by := range []biz.Actor{actor, otherActor} {
			go func(index int, by biz.Actor) {
				<-start
				mode := "draft"
				if index == 1 {
					mode = "selected_only"
				}
				_, err := exports.Create(ctx, by, id, fmt.Sprintf("concurrent-%d", index), delivery.ExportInput{Format: "labelplus", Mode: mode})
				results <- err
			}(index, by)
		}
		close(start)
		successes := 0
		for index := 0; index < 2; index++ {
			if err := <-results; err == nil {
				successes++
			} else {
				reject(t, err, biz.CodeConflict, "相同格式")
			}
		}
		if successes != 1 || count(`SELECT count(*) FROM export_tasks WHERE project_id=$1`, id) != 1 || count(`SELECT count(*) FROM river_job j JOIN export_tasks t ON (j.args->>'task_id')::bigint=t.id WHERE j.kind='export' AND t.project_id=$1`, id) != 1 {
			t.Fatal("concurrent admission created duplicate tasks or jobs", successes)
		}
	})

	t.Run("cancelled-worker-releases-execution-slot-after-storage-returns", func(t *testing.T) {
		id := project("cancelled publication serialization")
		first, err := exports.Create(ctx, actor, id, "first", delivery.ExportInput{})
		if err != nil {
			t.Fatal(err)
		}
		frozen, err := exports.Get(ctx, first)
		if err != nil {
			t.Fatal(err)
		}
		entered, release, next := make(chan struct{}, 1), make(chan struct{}), make(chan struct{}, 1)
		released := false
		defer func() {
			if !released {
				close(release)
			}
		}()
		blocked, err := delivery.NewExportService(repository, blockingExportPublicationStore{ExportStore: store, firstPath: frozen.Snapshot.Output.Path, entered: entered, release: release, next: next}, NewExportBuffer, options)
		if err != nil {
			t.Fatal(err)
		}
		results := make(chan error, 2)
		go func() { results <- blocked.Run(ctx, first) }()
		select {
		case <-entered:
		case <-ctx.Done():
			t.Fatal("first worker never entered storage", ctx.Err())
		}
		if _, err = exports.Cancel(ctx, actor, first); err != nil {
			t.Fatal(err)
		}
		second, err := exports.Create(ctx, otherActor, id, "second", delivery.ExportInput{})
		if err != nil {
			t.Fatal("cancelled task retained admission slot", err)
		}
		go func() { results <- blocked.Run(ctx, second) }()
		deadline := time.Now().Add(2 * time.Second)
		for count(`SELECT count(*) FROM pg_locks WHERE locktype='advisory' AND NOT granted
 AND classid::bigint=((hashtextextended('export-execution:'||$1::bigint::text||':labelplus',0)>>32)&4294967295)
 AND objid::bigint=(hashtextextended('export-execution:'||$1::bigint::text||':labelplus',0)&4294967295)`, id) == 0 {
			select {
			case <-next:
				t.Fatal("successor entered storage before the cancelled worker returned")
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			default:
			}
			if time.Now().After(deadline) {
				t.Fatal("successor did not wait on the project's format execution slot")
			}
			time.Sleep(5 * time.Millisecond)
		}
		secondState, err := exports.Get(ctx, second)
		if err != nil || secondState.Task.Status != "queued" {
			t.Fatal("waiting successor was claimed before the old storage call finished", secondState.Task.Status, err)
		}
		close(release)
		released = true
		for index := 0; index < 2; index++ {
			if err := <-results; err != nil {
				t.Fatal(err)
			}
		}
		firstState, err := exports.Get(ctx, first)
		if err != nil || firstState.Task.Status != "cancelled" || firstState.Task.ArtifactAssetID != nil {
			t.Fatal("late publication resurrected the cancelled task", firstState.Task, err)
		}
		secondState, err = exports.Get(ctx, second)
		if err != nil || secondState.Task.Status != "succeeded" {
			t.Fatal("successor did not run after execution slot was released", secondState.Task.Status, err)
		}
	})

	for _, status := range []string{"succeeded", "failed", "cancelled"} {
		t.Run(status+"-releases-format-slot-and-replays-original-key", func(t *testing.T) {
			id := project(status + " releases export slot")
			first, err := exports.Create(ctx, actor, id, "first", delivery.ExportInput{})
			if err != nil {
				t.Fatal(err)
			}
			switch status {
			case "succeeded":
				err = exports.Run(ctx, first)
			case "failed":
				value, getErr := exports.Get(ctx, first)
				if getErr != nil {
					t.Fatal(getErr)
				}
				err = repository.FailExport(ctx, first, "synthetic failure", *value.Snapshot.Output)
			case "cancelled":
				_, err = exports.Cancel(ctx, actor, first)
			}
			if err != nil {
				t.Fatal(err)
			}
			value, err := exports.Get(ctx, first)
			if err != nil || value.Task.Status != status {
				t.Fatal("terminal status not recorded", value.Task.Status, err)
			}
			second, err := exports.Create(ctx, otherActor, id, "second", delivery.ExportInput{})
			if err != nil || second == first {
				t.Fatal("terminal task retained the format slot", second, err)
			}
			retry, err := exports.Create(ctx, actor, id, "first", delivery.ExportInput{})
			if err != nil || retry != first || count(`SELECT count(*) FROM export_tasks WHERE project_id=$1`, id) != 2 {
				t.Fatal("terminal idempotency receipt restarted an export", retry, err)
			}
		})
	}
}
