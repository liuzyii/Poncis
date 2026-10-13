package importer

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"poncis/migration/internal/metadata"
)

func TestPasswordSchemeUsesOnlyUnifiedPBKDF2(t *testing.T) {
	for _, test := range []struct {
		hash   string
		scheme string
	}{
		{"pbkdf2:sha256:260000$salt$digest", "pbkdf2_sha256"},
		{"pbkdf2:sha256:600000$salt$digest", "unknown"},
		{"pbkdf2:sha1:260000$salt$digest", "unknown"},
		{"$2a$10$other", "unknown"},
		{"scrypt:32768:8:1$salt$digest", "unknown"},
		{"", "unknown"},
	} {
		if got := passwordScheme(test.hash); got != test.scheme {
			t.Fatalf("password scheme = %s, want %s", got, test.scheme)
		}
	}
}

func TestDisplayNamePreservesFilenameBoundaries(t *testing.T) {
	for _, tc := range []struct{ name, kind, want string }{
		{"001.png", "image", "001"},
		{"chapter.scan.JPG", "image", "chapter.scan"},
		{".env", "attachment", ".env"},
		{"scan.", "image", "scan."},
		{"chapter", "text", "chapter"},
		{"vol.1", "folder", "vol.1"},
	} {
		if got := displayName(tc.name, tc.kind); got != tc.want {
			t.Fatalf("displayName(%q, %q) = %q, want %q", tc.name, tc.kind, got, tc.want)
		}
	}
}

func TestAssetAvailabilityDoesNotExposeLegacyWorkflowCodes(t *testing.T) {
	for _, tc := range []struct {
		name           string
		code, safe     int
		status, access string
		reason         any
	}{
		{"available", 0, 4, "ready", "open", nil},
		{"not uploaded", 1, 0, "unavailable", "open", "not_uploaded"},
		{"removed on completion", 2, 4, "unavailable", "open", "removed"},
		{"removed and blocked", 4, 4, "unavailable", "blocked", "removed"},
		{"unknown absence", 9, 0, "unavailable", "open", "missing"},
		{"blocked independently", 0, 5, "ready", "blocked", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := Document{"file_not_exist_reason": float64(tc.code), "safe_status": float64(tc.safe)}
			status, access, reason := assetAvailability(d)
			if status != tc.status || access != tc.access || reason != tc.reason {
				t.Fatalf("availability = %s/%s/%v, want %s/%s/%v", status, access, reason, tc.status, tc.access, tc.reason)
			}
			if d["file_not_exist_reason"] != float64(tc.code) || d["safe_status"] != float64(tc.safe) {
				t.Fatal("conversion changed the original evidence")
			}
		})
	}
}

func TestImportFileIntakeUsesResolvedPhysicalNamesAndLogicalPages(t *testing.T) {
	ctx, db := importTestDatabase(t)
	for _, test := range []struct {
		name      string
		pages     int
		duplicate bool
		blocked   bool
	}{
		{"256 pages", 256, false, false},
		{"257 pages", 257, false, true},
		{"same name across folders", 2, true, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			dir, manifest := fixture(t)
			data, m, err := Load(dir, manifest)
			if err != nil {
				t.Fatal(err)
			}
			data["User"][0]["email"] = m.SourceInstance + "@migration.test"
			original := data["File"][0]
			for i := 1; i < test.pages; i++ {
				copy := Document{}
				for key, value := range original {
					copy[key] = value
				}
				copy["_id"] = fmt.Sprintf("page-%d", i)
				copy["name"] = fmt.Sprintf("page-%d.jpg", i)
				copy["save_name"] = fmt.Sprintf("page-%d.jpg", i)
				if test.duplicate {
					copy["name"] = original["name"]
					copy["parent"] = "folder"
					data["File"] = append(data["File"], Document{"_id": "folder", "project": original["project"], "type": float64(1), "name": "folder"})
				}
				data["File"] = append(data["File"], copy)
			}
			plan, err := Build(ctx, db, data, m)
			if err != nil {
				t.Fatal(err)
			}
			if plan.Blocked() != test.blocked {
				t.Fatalf("blocked=%t: %v", plan.Blocked(), plan.Report.Issues)
			}
			if test.blocked {
				found := false
				for _, issue := range plan.Report.Issues {
					if issue.Severity == "blocking" && (issue.Field == "name" || issue.Field == "files") {
						found = true
					}
				}
				if !found {
					t.Fatal("missing explicit intake conflict", plan.Report.Issues)
				}
			}
		})
	}
}

func TestImportRealNameDisplayNameAndVersionMapping(t *testing.T) {
	ctx, db := importTestDatabase(t)
	dir, manifest := fixture(t)
	data, m, err := Load(dir, manifest)
	if err != nil {
		t.Fatal(err)
	}
	data["User"][0]["email"] = m.SourceInstance + "@migration.test"
	data["File"][0]["name"] = "chapter.scan.jpg"
	data["File"][0]["activated"] = false
	data["File"] = append(data["File"], Document{"_id": "file2", "project": "project1", "type": float64(2), "name": "replacement.PNG", "save_name": "unchanged-object-key.png", "activated": true, "revision": float64(2), "old_revision": "file1"})
	m.FileGroups = map[string]string{"file1": "page", "file2": "page"}
	m.PermissionMap = map[string][]string{"project:1110": {"translation.edit_own", "translation.edit_others"}}
	plan, err := Build(ctx, db, data, m)
	if err != nil {
		t.Fatal(err)
	}
	if plan.Blocked() {
		t.Fatal(plan.Report.Issues)
	}
	if err := plan.Apply(ctx); err != nil {
		t.Fatal(err)
	}
	fileID := plan.id("File", "file1", "file")
	var name, display, key string
	var active int64
	if err := db.QueryRow(ctx, `SELECT name,display_name,active_version_id FROM files WHERE id=$1`, fileID).Scan(&name, &display, &active); err != nil || name != "replacement.PNG" || display != "replacement" || active != plan.id("File", "file2", "file_version") {
		t.Fatal("active version name mapping", name, display, active, err)
	}
	for _, tc := range []struct{ old, name, display, key string }{
		{"file1", "chapter.scan.jpg", "chapter.scan", "actual-prefix/原来 storage name.png"},
		{"file2", "replacement.PNG", "replacement", "actual-prefix/unchanged-object-key.png"},
	} {
		if err := db.QueryRow(ctx, `SELECT name,display_name,path FROM assets WHERE id=$1`, plan.id("File", tc.old, "asset")).Scan(&name, &display, &key); err != nil || name != tc.name || display != tc.display || key != tc.key {
			t.Fatal("asset filename mapping", name, display, key, err)
		}
	}
	if _, err := db.Exec(ctx, `UPDATE files SET display_name='人工名称.v2' WHERE id=$1`, fileID); err != nil {
		t.Fatal(err)
	}
	again, err := Build(ctx, db, data, m)
	if err != nil {
		t.Fatal(err)
	}
	if err := again.Apply(ctx); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(ctx, `SELECT name,display_name FROM files WHERE id=$1`, fileID).Scan(&name, &display); err != nil || name != "replacement.PNG" || display != "人工名称.v2" {
		t.Fatal("repeat import overwrote user title", name, display, err)
	}
}

func importTestDatabase(t *testing.T) (context.Context, *pgxpool.Pool) {
	t.Helper()
	dsn := os.Getenv("PONCIS_IMPORT_TEST_DSN")
	if dsn == "" {
		t.Skip("requires isolated PONCIS_IMPORT_TEST_DSN")
	}
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatal("invalid isolated database configuration")
	}
	if cfg.ConnConfig.Database != "poncis_ddd_import_test" {
		t.Fatal("refusing non-disposable import database")
	}
	cfg.MaxConns = 2
	cfg.ConnConfig.RuntimeParams["search_path"] = "app,public"
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	t.Cleanup(cancel)
	db, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	if err := metadata.Initialize(ctx, db, "poncis_import_runtime"); err != nil {
		t.Fatal(err)
	}
	return ctx, db
}

func fixture(t *testing.T) (string, string) {
	t.Helper()
	dir := t.TempDir()
	a, e := aliases()
	if e != nil {
		t.Fatal(e)
	}
	for model := range a {
		if e = os.WriteFile(filepath.Join(dir, model+".json"), []byte("[]"), 0600); e != nil {
			t.Fatal(e)
		}
	}
	docs := map[string]string{
		"User":                `[{"_id":{"$oid":"account1"},"e":"user@migration.test","n":"原用户","p":"pbkdf2:sha256:260000$salt$hash","b":false}]`,
		"Team":                `[{"_id":"team1","n":"旧团队"}]`,
		"ProjectSet":          `[{"_id":"set1","t":"team1","n":"旧作品","d":false}]`,
		"Project":             `[{"_id":"project1","t":"team1","ps":"set1","n":"旧项目","ol":"ja"}]`,
		"Target":              `[{"_id":"target1","t":"project1","l":"zh-CN"}]`,
		"ProjectRole":         `[{"_id":"role1","g":"project1","m_n":"自定义译者","m_l":200,"m_p":[1,1110]}]`,
		"ProjectUserRelation": `[{"_id":"member1","u":"account1","g":"project1","r":"role1"}]`,
		"File":                `[{"_id":"file1","p":"project1","t":2,"n":"001.png","sa":"原来 storage name.png","ac":true,"v":1,"md5":"original-md5"}]`,
		"Source":              `[{"_id":"source1","f":"file1","c":"逐字原文\n ","r":1,"x":0.2,"y":0.3,"p":2}]`,
		"Translation":         `[{"_id":"translation1","o":"source1","t":"target1","u":"account1","c":"旧初稿\n","p":"校对正文\n ","s":true,"mt":true}]`,
	}
	for name, raw := range docs {
		if e = os.WriteFile(filepath.Join(dir, name+".json"), []byte(raw), 0600); e != nil {
			t.Fatal(e)
		}
	}
	manifest := filepath.Join(t.TempDir(), "manifest.json")
	raw, e := json.Marshal(Manifest{SourceInstance: uuid.NewString(), SourceVersion: "pinned-v1", SnapshotID: "offline-1", WritesStopped: true, FilePrefix: "actual-prefix/", OutputPrefix: ""})
	if e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(manifest, raw, 0600); e != nil {
		t.Fatal(e)
	}
	return dir, manifest
}
func TestLoadAliasesAndArchive(t *testing.T) {
	dir, manifest := fixture(t)
	data, m, e := Load(dir, manifest)
	if e != nil {
		t.Fatal(e)
	}
	if text(data["Translation"][0]["content"]) != "旧初稿\n" || text(data["Translation"][0]["proofread_content"]) != "校对正文\n " || text(data["User"][0]["_id"]) != "account1" {
		t.Fatal("legacy Mongo aliases were lost")
	}
	if m.OutputPrefix != "" {
		t.Fatal("empty actual prefix was silently replaced")
	}
	dest := filepath.Join(t.TempDir(), "archive")
	if e = Archive(dir, manifest, dest); e != nil {
		t.Fatal(e)
	}
	if info, e := os.Stat(filepath.Join(dest, "raw", "User.json")); e != nil || info.Mode().Perm() != 0600 {
		t.Fatal("private account archive permissions")
	}
	if e = Archive(filepath.Join(dest, "raw"), manifest, filepath.Join(t.TempDir(), "reused")); e != nil {
		t.Fatal("already decoded archived input could not be reused", e)
	}
	if e = Archive(dir, manifest, dest); e == nil {
		t.Fatal("archive replacement allowed")
	}
}

func TestLoadRejectsEmptyOrTrailingCollectionData(t *testing.T) {
	for _, raw := range []string{"", " \n\t", "[] {}", "[] []", "[] invalid"} {
		t.Run(raw, func(t *testing.T) {
			dir, manifest := fixture(t)
			if err := os.WriteFile(filepath.Join(dir, "Term.json"), []byte(raw), 0600); err != nil {
				t.Fatal(err)
			}
			if _, _, err := Load(dir, manifest); err == nil {
				t.Fatal("incomplete or extra collection input was silently accepted")
			}
		})
	}
}

func TestImportPreservesContentWithoutNewlineFlags(t *testing.T) {
	for _, flag := range []any{true, false, nil} {
		t.Run(fmt.Sprint(flag), func(t *testing.T) {
			ctx, db := importTestDatabase(t)
			dir, manifest := fixture(t)
			data, m, err := Load(dir, manifest)
			if err != nil {
				t.Fatal(err)
			}
			data["User"][0]["email"] = m.SourceInstance + "@migration.test"
			original, draft, proof := "原文\r\n\n末行\r ", "初稿\n\n", "校对\r\n\n末行\r"
			data["Source"][0]["content"] = original
			data["Source"][0]["line_feed"] = flag
			data["Translation"][0]["content"] = draft
			data["Translation"][0]["proofread_content"] = proof
			plan, err := Build(ctx, db, data, m)
			if err != nil {
				t.Fatal(err)
			}
			if err := plan.Apply(ctx); err != nil {
				t.Fatal(err)
			}
			sourceID := plan.id("Source", "source1", "source")
			translationID := plan.id("Translation", "translation1", "translation")
			var current, history string
			if err := db.QueryRow(ctx, `SELECT s.content,h.content FROM sources s JOIN source_history h ON h.source_id=s.id WHERE s.id=$1`, sourceID).Scan(&current, &history); err != nil || current != original || history != original {
				t.Fatal("source newlines changed", current, history, err)
			}
			if err := db.QueryRow(ctx, `SELECT content FROM translations WHERE id=$1`, translationID).Scan(&current); err != nil || current != proof {
				t.Fatal("translation newlines changed", current, err)
			}
			var preserved bool
			if err := db.QueryRow(ctx, `SELECT count(*)=2 AND bool_and(content IN ($2,$3)) FROM translation_history WHERE translation_id=$1`, translationID, draft, proof).Scan(&preserved); err != nil || !preserved {
				t.Fatal("historical newlines changed", preserved, err)
			}
			var columns int
			if err := db.QueryRow(ctx, `SELECT count(*) FROM information_schema.columns WHERE table_schema='app' AND table_name IN ('sources','source_history') AND column_name='line_break_after'`).Scan(&columns); err != nil || columns != 0 {
				t.Fatal("independent newline control remains in schema", columns, err)
			}
		})
	}
}

func TestImportSharedCurrentTranslationsAndHistoricalAliases(t *testing.T) {
	ctx, db := importTestDatabase(t)
	dir, manifest := fixture(t)
	data, m, err := Load(dir, manifest)
	if err != nil {
		t.Fatal(err)
	}
	data["User"][0]["email"] = m.SourceInstance + "@migration.test"
	data["User"] = append(data["User"], Document{"_id": "account2", "email": m.SourceInstance + "-2@migration.test", "name": "second", "password": "unused"})
	data["Translation"][0]["edit_time"] = nil
	data["Translation"] = append(data["Translation"], Document{"_id": "translation2", "source": "source1", "target": "target1", "user": "account2", "content": "latest current", "proofread_content": "", "selected": false, "edit_time": "2025-01-01T00:00:00Z", "private_legacy_note": "preserve in archive"})
	m.PermissionMap = map[string][]string{"project:1110": {"translation.edit_own", "translation.edit_others"}}
	plan, err := Build(ctx, db, data, m)
	if err != nil {
		t.Fatal(err)
	}
	if plan.Blocked() {
		t.Fatal(plan.Report.Issues)
	}
	if err = plan.Apply(ctx); err != nil {
		t.Fatal(err)
	}
	id := plan.id("Translation", "translation2", "translation")
	if id != plan.id("Translation", "translation1", "translation") {
		t.Fatal("legacy aliases do not share current identity")
	}
	var count int
	var content string
	var selected bool
	if err = db.QueryRow(ctx, `SELECT count(*) FROM translations WHERE source_id=$1`, plan.id("Source", "source1", "source")).Scan(&count); err != nil || count != 1 {
		t.Fatal("multiple current rows", count, err)
	}
	if err = db.QueryRow(ctx, `SELECT content,selected FROM translations WHERE id=$1`, id).Scan(&content, &selected); err != nil || content != "latest current" || selected {
		t.Fatal("wrong latest text", content, selected, err)
	}
	if err = db.QueryRow(ctx, `SELECT count(*) FROM translation_history WHERE translation_id=$1`, id).Scan(&count); err != nil || count != 3 {
		t.Fatal("missing original draft/proofreading history", count, err)
	}
	if err = db.QueryRow(ctx, `SELECT count(*) FROM import_meta.translation_history_origins m JOIN app.translation_history h ON h.id=m.history_id WHERE h.translation_id=$1`, id).Scan(&count); err != nil || count != 3 {
		t.Fatal("history provenance did not move to offline metadata", count, err)
	}
	if err = db.QueryRow(ctx, `SELECT count(*) FROM import_meta.translation_merge_archive WHERE retained_translation_id=$1 AND translation_snapshot->>'proofread_content'=$2`, id, "校对正文\n ").Scan(&count); err != nil || count != 1 {
		t.Fatal("missing full loser archive", count, err)
	}
	if err = db.QueryRow(ctx, `SELECT count(*) FROM import_meta.migration_items WHERE source_instance=$1 AND old_model='Translation' AND new_kind='translation' AND new_id=$2`, m.SourceInstance, id).Scan(&count); err != nil || count != 2 {
		t.Fatal("lost legacy mapping", count, err)
	}
	if err = db.QueryRow(ctx, `SELECT count(*) FROM import_meta.migration_items m JOIN import_meta.translation_merge_archive a ON a.original_translation_id=m.new_id WHERE m.source_instance=$1 AND m.old_model='Translation' AND m.new_kind='translation_archive' AND a.retained_translation_id=$2`, m.SourceInstance, id).Scan(&count); err != nil || count != 1 {
		t.Fatal("archive identity did not map to its own primary key", count, err)
	}
	var preservedTimes bool
	if err = db.QueryRow(ctx, `SELECT count(*)=2 AND bool_and(h.recorded_at=s.recorded_at) FROM app.translation_history h JOIN app.source_history s ON s.source_id=$2 WHERE h.translation_id=$1 AND h.occurred_at IS NULL`, id, plan.id("Source", "source1", "source")).Scan(&preservedTimes); err != nil || !preservedTimes {
		t.Fatal("omitted history timestamps did not use the transaction default", preservedTimes, err)
	}
	if err = db.QueryRow(ctx, `SELECT recorded_at=occurred_at AND recorded_at='2025-01-01T00:00:00Z'::timestamptz FROM app.translation_history WHERE translation_id=$1 AND translation_version=1`, id).Scan(&preservedTimes); err != nil || !preservedTimes {
		t.Fatal("explicit history timestamp changed", preservedTimes, err)
	}
	var perms []string
	if err = db.QueryRow(ctx, `SELECT permissions FROM role_details WHERE id=$1`, plan.id("ProjectRole", "role1", "role:project1")).Scan(&perms); err != nil {
		t.Fatal(err)
	}
	if len(perms) != 5 {
		t.Fatal("old explicit capability aliases were not normalized", perms)
	}
	if _, err = db.Exec(ctx, `UPDATE translations SET content='human edit',version=2 WHERE id=$1`, id); err != nil {
		t.Fatal(err)
	}
	again, err := Build(ctx, db, data, m)
	if err != nil {
		t.Fatal(err)
	}
	if err = again.Apply(ctx); err != nil {
		t.Fatal("repeat import", err)
	}
	if err = db.QueryRow(ctx, `SELECT content FROM translations WHERE id=$1`, id).Scan(&content); err != nil || content != "human edit" {
		t.Fatal("repeat import overwrote current edit", content, err)
	}
}
func TestImportedHistoryRetainsFiveIncludingCurrentAndFrozenNames(t *testing.T) {
	ctx, db := importTestDatabase(t)
	dir, manifest := fixture(t)
	data, m, err := Load(dir, manifest)
	if err != nil {
		t.Fatal(err)
	}
	data["User"][0]["email"] = m.SourceInstance + "@migration.test"
	data["Translation"] = nil
	for i := 1; i <= 8; i++ {
		data["Translation"] = append(data["Translation"], Document{
			"_id": fmt.Sprintf("revision%d", i), "source": "source1", "target": "target1",
			"user": "account1", "proofreader": "account1", "selected": i == 8,
			"content": fmt.Sprintf("draft %d", i), "proofread_content": fmt.Sprintf("proof %d", i),
			"edit_time": fmt.Sprintf("2025-01-%02dT00:00:00Z", i),
		})
	}
	plan, err := Build(ctx, db, data, m)
	if err != nil {
		t.Fatal(err)
	}
	if err := plan.Apply(ctx); err != nil {
		t.Fatal(err)
	}
	id := plan.id("Translation", "revision8", "translation")
	var count int
	if err := db.QueryRow(ctx, `SELECT count(*) FROM translation_history WHERE translation_id=$1`, id).Scan(&count); err != nil || count != 5 {
		t.Fatal("history includes current within five", count, err)
	}
	var body, editor string
	var version int64
	var selected bool
	if err := db.QueryRow(ctx, `SELECT content,editor_name,translation_version,selected FROM translation_history WHERE translation_id=$1 ORDER BY id DESC LIMIT 1`, id).Scan(&body, &editor, &version, &selected); err != nil || body != "proof 8" || editor != "原用户" || version != 1 || !selected {
		t.Fatal("formal imported value is not the latest snapshot", body, editor, version, selected, err)
	}
	if _, err := db.Exec(ctx, `UPDATE users SET name='renamed' WHERE id=$1`, plan.id("User", "account1", "user")); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(ctx, `SELECT count(*) FROM translation_history WHERE translation_id=$1 AND editor_name='原用户'`, id).Scan(&count); err != nil || count != 5 {
		t.Fatal("history usernames changed after account rename", count, err)
	}
	var sourceVersion int64
	if err := db.QueryRow(ctx, `SELECT source_version,editor_name FROM source_history WHERE source_id=$1`, plan.id("Source", "source1", "source")).Scan(&sourceVersion, &editor); err != nil || sourceVersion != 1 || editor != "未知" {
		t.Fatal("source current snapshot or unknown attribution was fabricated", sourceVersion, editor, err)
	}
	// Retention must not reintroduce pruned rows when the unchanged snapshot is rerun.
	again, err := Build(ctx, db, data, m)
	if err != nil {
		t.Fatal(err)
	}
	if err := again.Apply(ctx); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(ctx, `SELECT count(*) FROM translation_history WHERE translation_id=$1`, id).Scan(&count); err != nil || count != 5 {
		t.Fatal("repeat import changed retention", count, err)
	}
}

func TestImportedEmptyCurrentValueHasHistory(t *testing.T) {
	ctx, db := importTestDatabase(t)
	dir, manifest := fixture(t)
	data, m, err := Load(dir, manifest)
	if err != nil {
		t.Fatal(err)
	}
	data["User"][0]["email"] = m.SourceInstance + "@migration.test"
	d := data["Translation"][0]
	d["content"], d["proofread_content"], d["selected"] = "", "", false
	plan, err := Build(ctx, db, data, m)
	if err != nil {
		t.Fatal(err)
	}
	if err := plan.Apply(ctx); err != nil {
		t.Fatal(err)
	}
	var body, editor string
	var version int64
	if err := db.QueryRow(ctx, `SELECT content,editor_name,translation_version FROM translation_history WHERE translation_id=$1`, plan.id("Translation", "translation1", "translation")).Scan(&body, &editor, &version); err != nil || body != "" || editor != "原用户" || version != 1 {
		t.Fatal("empty current value missing from history", body, editor, version, err)
	}
}

func TestIncompleteAndConflictingSnapshotsFail(t *testing.T) {
	dir, manifest := fixture(t)
	if e := os.Remove(filepath.Join(dir, "Source.json")); e != nil {
		t.Fatal(e)
	}
	if _, _, e := Load(dir, manifest); e == nil {
		t.Fatal("partial snapshot accepted")
	}
	dir, manifest = fixture(t)
	if e := os.WriteFile(filepath.Join(dir, "User.json"), []byte(`[{"_id":"u","e":"a@example.test","email":"b@example.test"}]`), 0600); e != nil {
		t.Fatal(e)
	}
	if _, _, e := Load(dir, manifest); e == nil {
		t.Fatal("conflicting alias accepted")
	}
}
func TestImportTransactionAndIdempotency(t *testing.T) {
	ctx, db := importTestDatabase(t)
	dir, manifest := fixture(t)
	data, m, e := Load(dir, manifest)
	if e != nil {
		t.Fatal(e)
	}
	data["User"][0]["email"] = m.SourceInstance + "@migration.test"
	// System/creator metadata must survive cloning into a concrete project scope.
	data["ProjectRole"][0]["system"] = true
	data["ProjectRole"][0]["system_code"] = "creator"
	data["ProjectRole"][0]["level"] = float64(500)
	plan, e := Build(ctx, db, data, m)
	if e != nil {
		t.Fatal(e)
	}
	if plan.Blocked() {
		t.Fatal(plan.Report.Issues)
	}
	if e = plan.Validate(ctx); e != nil {
		t.Fatal(e)
	}
	var count int
	if e = db.QueryRow(ctx, `SELECT count(*) FROM import_meta.migration_items WHERE source_instance=$1`, m.SourceInstance).Scan(&count); e != nil || count != 0 {
		t.Fatal("dry run wrote data", count, e)
	}
	if e = plan.Apply(ctx); e != nil {
		t.Fatal(e)
	}
	var setID int64
	var setName string
	if e = db.QueryRow(ctx, `SELECT p.project_set_id,s.name FROM projects p JOIN project_sets s ON s.id=p.project_set_id WHERE p.id=$1`, plan.id("Project", "project1", "project")).Scan(&setID, &setName); e != nil || setID != plan.id("ProjectSet", "set1", "project_set") || setName != "旧作品" {
		t.Fatal("original series identity or chapter membership was lost", setID, setName, e)
	}
	var code string
	if e = db.QueryRow(ctx, `SELECT template_code FROM roles WHERE id=$1`, plan.id("ProjectRole", "role1", "role:project1")).Scan(&code); e != nil || code != "creator" {
		t.Fatal("creator/system protection was lost", code, e)
	}
	var body, key string
	var selected, reset bool
	var history int
	if e = db.QueryRow(ctx, `SELECT content,selected FROM translations WHERE id=$1`, plan.id("Translation", "translation1", "translation")).Scan(&body, &selected); e != nil || body != "校对正文\n " || !selected {
		t.Fatal("ordinary current text changed", body, e)
	}
	if e = db.QueryRow(ctx, `SELECT count(*) FROM translation_history WHERE translation_id=$1`, plan.id("Translation", "translation1", "translation")).Scan(&history); e != nil || history != 2 {
		t.Fatal(history, e)
	}
	if e = db.QueryRow(ctx, `SELECT path FROM assets WHERE id=$1`, plan.id("File", "file1", "asset")).Scan(&key); e != nil || key != "actual-prefix/原来 storage name.png" {
		t.Fatal("physical key was renamed", key, e)
	}
	if e = db.QueryRow(ctx, `SELECT legacy_md5 FROM import_meta.asset_origins WHERE asset_id=$1`, plan.id("File", "file1", "asset")).Scan(&key); e != nil || key != "original-md5" {
		t.Fatal("asset provenance was lost", e)
	}
	if e = db.QueryRow(ctx, `SELECT retention FROM app.assets WHERE id=$1`, plan.id("File", "file1", "asset")).Scan(&key); e != nil || key != "protected" {
		t.Fatal("imported asset lost generic retention protection", e)
	}
	var passwordHash, scheme string
	if e = db.QueryRow(ctx, `SELECT password_hash,password_scheme,needs_reset FROM users WHERE id=$1`, plan.id("User", "account1", "user")).Scan(&passwordHash, &scheme, &reset); e != nil || reset || scheme != "pbkdf2_sha256" || passwordHash != text(data["User"][0]["password_hash"]) {
		t.Fatal("supported original password was not preserved", e)
	}
	// A repeat must not replace a human edit made after the one-time import.
	if _, e = db.Exec(ctx, `UPDATE translations SET content='迁移后人工修改',version=2 WHERE id=$1`, plan.id("Translation", "translation1", "translation")); e != nil {
		t.Fatal(e)
	}
	again, e := Build(ctx, db, data, m)
	if e != nil {
		t.Fatal(e)
	}
	if e = again.Apply(ctx); e != nil {
		t.Fatal(e)
	}
	if again.id("Translation", "translation1", "translation") != plan.id("Translation", "translation1", "translation") {
		t.Fatal("unstable ID mapping")
	}
	if e = db.QueryRow(ctx, `SELECT content FROM translations WHERE id=$1`, plan.id("Translation", "translation1", "translation")).Scan(&body); e != nil || body != "迁移后人工修改" {
		t.Fatal("repeat overwrote human edit", e)
	}
	data["Translation"][0]["content"] = "changed snapshot"
	changed, e := Build(ctx, db, data, m)
	if e != nil {
		t.Fatal(e)
	}
	if !changed.Blocked() || changed.Apply(ctx) == nil {
		t.Fatal("changed snapshot overwritten")
	}
}

func TestImportMappingFailureRollsBackBusinessRows(t *testing.T) {
	ctx, db := importTestDatabase(t)
	dir, manifest := fixture(t)
	data, m, err := Load(dir, manifest)
	if err != nil {
		t.Fatal(err)
	}
	data["User"][0]["email"] = m.SourceInstance + "@migration.test"
	m.PermissionMap = map[string][]string{"project:1110": {"translation.edit_own", "translation.edit_others"}}
	plan, err := Build(ctx, db, data, m)
	if err != nil {
		t.Fatal(err)
	}
	// A conflicting alias fails only when identities are persisted, after the
	// application rows have been inserted. Those writes must also roll back.
	duplicate := plan.rows[0]
	duplicate.MappingOnly = true
	plan.rows = append(plan.rows, duplicate)
	err = plan.Apply(ctx)
	var conflict *pgconn.PgError
	if !errors.As(err, &conflict) || conflict.Code != "23505" || conflict.TableName != "migration_items" {
		t.Fatal("expected conflicting migration identity", err)
	}
	if plan.Report.Applied {
		t.Fatal("failed import was reported as applied")
	}
	var mappings, users, assets, translations int
	if err := db.QueryRow(ctx, `SELECT
		(SELECT count(*) FROM import_meta.migration_items WHERE source_instance=$1),
		(SELECT count(*) FROM app.users WHERE id=$2),
		(SELECT count(*) FROM app.assets WHERE id=$3),
		(SELECT count(*) FROM app.translations WHERE id=$4)`,
		m.SourceInstance, plan.id("User", "account1", "user"), plan.id("File", "file1", "asset"), plan.id("Translation", "translation1", "translation")).Scan(&mappings, &users, &assets, &translations); err != nil {
		t.Fatal(err)
	}
	if mappings != 0 || users != 0 || assets != 0 || translations != 0 {
		t.Fatalf("failed identity import left rows: mappings=%d users=%d assets=%d translations=%d", mappings, users, assets, translations)
	}
}

func TestImportPreservesMultipleTeams(t *testing.T) {
	ctx, db := importTestDatabase(t)
	dir, manifest := fixture(t)
	data, mapping, err := Load(dir, manifest)
	if err != nil {
		t.Fatal(err)
	}
	data["Team"] = append(data["Team"], Document{"_id": "team2", "name": "第二团队"})
	data["TeamRole"] = []Document{{"_id": "teamrole1", "name": "成员", "level": float64(200), "permissions": []any{}}}
	data["TeamUserRelation"] = []Document{{"_id": "relation1", "user": "account1", "group": "team1", "role": "teamrole1"}, {"_id": "relation2", "user": "account1", "group": "team2", "role": "teamrole1"}}
	plan, err := Build(ctx, db, data, mapping)
	if err != nil {
		t.Fatal(err)
	}
	if plan.Blocked() {
		t.Fatal(plan.Report.Issues)
	}
	if err := plan.Validate(ctx); err != nil {
		t.Fatal(err)
	}
	if err := plan.Apply(ctx); err != nil {
		t.Fatal(err)
	}
	var count int
	if err := db.QueryRow(ctx, `SELECT count(*) FROM memberships WHERE user_id=$1 AND team_id IS NOT NULL AND active`, plan.id("User", "account1", "user")).Scan(&count); err != nil || count != 2 {
		t.Fatal("legacy team memberships lost", count, err)
	}
}

func TestImportLanguageEditionsKeepTargetsAndAutomaticBases(t *testing.T) {
	ctx, db := importTestDatabase(t)
	dir, manifest := fixture(t)
	data, m, err := Load(dir, manifest)
	if err != nil {
		t.Fatal(err)
	}
	data["User"][0]["email"] = m.SourceInstance + "@migration.test"
	data["Project"] = append(data["Project"], Document{"_id": "chapter2", "team": "team1", "project_set": "set1", "name": "另一语言的话", "source_language": "ja"})
	data["Target"] = append(data["Target"], Document{"_id": "target2", "project": "chapter2", "language": "zh-TW"})
	plan, err := Build(ctx, db, data, m)
	if err != nil {
		t.Fatal(err)
	}
	if plan.Blocked() {
		t.Fatal(plan.Report.Issues)
	}
	if err = plan.Apply(ctx); err != nil {
		t.Fatal(err)
	}
	var editions, bases int
	teamID := plan.id("Team", "team1", "team")
	if err = db.QueryRow(ctx, `SELECT count(*) FROM project_sets WHERE team_id=$1`, teamID).Scan(&editions); err != nil || editions != 2 {
		t.Fatal("work editions lost", editions, err)
	}
	var alteredNames int
	if err = db.QueryRow(ctx, `SELECT count(*) FROM project_sets WHERE team_id=$1 AND name<>$2`, teamID, data["ProjectSet"][0]["name"]).Scan(&alteredNames); err != nil || alteredNames != 0 {
		t.Fatal("language codes were added to the original work name", alteredNames, err)
	}
	if err = db.QueryRow(ctx, `SELECT count(*) FROM term_base_details b WHERE b.project_set_id IN(SELECT id FROM project_sets WHERE team_id=$1)`, teamID).Scan(&bases); err != nil || bases != 2 {
		t.Fatal("automatic banks missing", bases, err)
	}
	for _, v := range []struct{ old, target, language string }{{"project1", "target1", "zh-CN"}, {"chapter2", "target2", "zh-TW"}} {
		var id int64
		var language string
		if err = db.QueryRow(ctx, `SELECT id,language_code FROM target_details WHERE project_id=$1`, plan.id("Project", v.old, "project")).Scan(&id, &language); err != nil || id != plan.id("Target", v.target, "target") || language != v.language {
			t.Fatal("target identity/language changed", err)
		}
	}
	var status, path string
	var reason *string
	if err = db.QueryRow(ctx, `SELECT status,path,unavailable_reason FROM assets WHERE id=$1`, plan.id("File", "file1", "asset")).Scan(&status, &path, &reason); err != nil || status != "ready" || reason != nil || path != "actual-prefix/原来 storage name.png" {
		t.Fatal("storage-neutral import lost original path", err)
	}
}
