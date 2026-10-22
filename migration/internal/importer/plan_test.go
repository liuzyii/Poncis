package importer

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"poncis/migration/internal/metadata"
)

func TestLegacyInstantsUseUnixMilliseconds(t *testing.T) {
	for _, test := range []struct {
		value any
		want  any
	}{
		{nil, nil}, {"", nil}, {"invalid", nil}, {"1970-01-01T00:00:00Z", int64(0)},
		{"1970-01-01T08:00:00+08:00", int64(0)},
		{"1969-12-31T23:59:59.999Z", int64(-1)},
		{"2025-01-01T00:00:00.123456Z", int64(1735689600123)},
		{map[string]any{"$date": map[string]any{"$numberLong": "0"}}, int64(0)},
		{map[string]any{"$date": json.Number("0")}, int64(0)},
	} {
		if got := timestamp(test.value); got != test.want {
			t.Fatalf("instant %#v = %#v, want %#v", test.value, got, test.want)
		}
	}
}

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
	for _, tc := range []struct{ name, want string }{
		{"001.png", "001"},
		{"chapter.scan.JPG", "chapter.scan"},
		{".env", ".env"},
		{"scan.", "scan."},
		{"chapter", "chapter"},
	} {
		if got := displayName(tc.name); got != tc.want {
			t.Fatalf("displayName(%q) = %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestAssetAvailabilityDoesNotExposeLegacyWorkflowCodes(t *testing.T) {
	for _, tc := range []struct {
		name           string
		code, safe     int
		status, access string
	}{
		{"available", 0, 4, "ready", "open"},
		{"not uploaded", 1, 0, "unavailable", "open"},
		{"removed on completion", 2, 4, "unavailable", "open"},
		{"removed and blocked", 4, 4, "unavailable", "blocked"},
		{"unknown absence", 9, 0, "unavailable", "open"},
		{"blocked independently", 0, 5, "ready", "blocked"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := Document{"file_not_exist_reason": float64(tc.code), "safe_status": float64(tc.safe)}
			status, access := assetAvailability(d)
			if status != tc.status || access != tc.access {
				t.Fatalf("availability = %s/%s, want %s/%s", status, access, tc.status, tc.access)
			}
			if d["file_not_exist_reason"] != float64(tc.code) || d["safe_status"] != float64(tc.safe) {
				t.Fatal("conversion changed the original evidence")
			}
		})
	}
}

func TestSourceOrderCompactsLegacyRanksWithoutChangingIdentityOrText(t *testing.T) {
	file := Document{"_id": "page", "type": float64(2)}
	data := Dataset{"Source": {
		{"_id": "c", "file": "page", "rank": float64(9), "content": "相同原文"},
		{"_id": "b", "file": "page", "rank": float64(0), "content": "相同原文"},
		{"_id": "a", "file": "page", "rank": float64(0), "content": "相同原文"},
	}}
	p := &Plan{data: data, index: map[string]map[string]Document{"File": {"page": file}},
		ids: map[string]int64{"File/page/page": 10}, reserved: []int64{11, 12, 13},
		Report: Report{ImportedCounts: map[string]int{}}}
	p.sources()
	if p.err != nil || p.hasBlocking() || len(p.rows) != 3 {
		t.Fatal("source conversion failed", p.err, p.Report.Issues)
	}
	for i, old := range []string{"a", "b", "c"} {
		r := p.rows[i]
		if r.OldID != old || r.Values["order"] != int64(i+1) || r.Values["raw"] != "相同原文" || r.Values["page_id"] != int64(10) {
			t.Fatal("identity, text or continuous order changed", r)
		}
		if _, exists := r.Values["order_key"]; exists {
			t.Fatal("obsolete source order field retained")
		}
	}
	if number(data["Source"][0]["rank"]) != 9 || number(data["Source"][1]["rank"]) != 0 {
		t.Fatal("legacy evidence was modified")
	}
}

func TestImportPageIntakePreservesNamesAndLimits(t *testing.T) {
	ctx, db := importTestDatabase(t)
	for _, test := range []struct {
		name      string
		pages     int
		duplicate bool
		blocked   bool
	}{
		{"256 pages", 256, false, false},
		{"257 pages", 257, false, true},
		{"same name in project", 2, true, true},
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
					if issue.Severity == "blocking" && (issue.Field == "name" || issue.Field == "pages") {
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

func TestImportPagePreservesAssetAndManualDisplayName(t *testing.T) {
	ctx, db := importTestDatabase(t)
	dir, manifest := fixture(t)
	data, m, err := Load(dir, manifest)
	if err != nil {
		t.Fatal(err)
	}
	data["User"][0]["email"] = m.SourceInstance + "@migration.test"
	data["File"][0]["name"] = "chapter.scan.PNG"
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
	pageID := plan.id("File", "file1", "page")
	var name, display, path string
	var assetID int64
	if err := db.QueryRow(ctx, `SELECT name,display_name,asset_id FROM page WHERE id=$1`, pageID).Scan(&name, &display, &assetID); err != nil || name != "chapter.scan.PNG" || display != "chapter.scan" || assetID != plan.id("File", "file1", "asset") {
		t.Fatal("page image mapping", name, display, assetID, err)
	}
	if err := db.QueryRow(ctx, `SELECT name,path FROM asset WHERE id=$1`, assetID).Scan(&name, &path); err != nil || name != "chapter.scan.PNG" || path != "actual-prefix/原来 storage name.png" {
		t.Fatal("asset path mapping", name, path, err)
	}
	if _, err := db.Exec(ctx, `UPDATE page SET display_name='人工名称.v2' WHERE id=$1`, pageID); err != nil {
		t.Fatal(err)
	}
	again, err := Build(ctx, db, data, m)
	if err != nil {
		t.Fatal(err)
	}
	if err := again.Apply(ctx); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(ctx, `SELECT name,display_name FROM page WHERE id=$1`, pageID).Scan(&name, &display); err != nil || name != "chapter.scan.PNG" || display != "人工名称.v2" {
		t.Fatal("repeat import overwrote user title", name, display, err)
	}
	var removed int
	if err := db.QueryRow(ctx, `SELECT count(*) FROM information_schema.tables WHERE table_schema='app' AND table_name IN ('files','file_versions','source_history','operation_requests','project_tags')`).Scan(&removed); err != nil || removed != 0 {
		t.Fatal("removed online structures remain", removed, err)
	}
}

func TestImportRejectsRevisionChainsAndNonPageObjects(t *testing.T) {
	ctx, db := importTestDatabase(t)
	for _, test := range []struct {
		name   string
		change func(Dataset, *Manifest)
	}{
		{"folder", func(d Dataset, m *Manifest) { d["File"][0]["type"] = float64(1) }},
		{"attachment", func(d Dataset, m *Manifest) { d["File"][0]["type"] = float64(4) }},
		{"parent", func(d Dataset, m *Manifest) { d["File"][0]["parent"] = "folder" }},
		{"revision chain", func(d Dataset, m *Manifest) { d["File"][0]["old_revision"] = "previous" }},
		{"revision mapping", func(d Dataset, m *Manifest) { m.FileGroups = map[string]string{"file1": "group"} }},
	} {
		t.Run(test.name, func(t *testing.T) {
			dir, manifest := fixture(t)
			data, m, err := Load(dir, manifest)
			if err != nil {
				t.Fatal(err)
			}
			test.change(data, &m)
			plan, err := Build(ctx, db, data, m)
			if err != nil {
				t.Fatal(err)
			}
			if !plan.Blocked() || plan.Apply(ctx) == nil {
				t.Fatal("unsupported objects were silently reduced", plan.Report.Issues)
			}
		})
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
			var current string
			if err := db.QueryRow(ctx, `SELECT raw FROM source WHERE id=$1`, sourceID).Scan(&current); err != nil || current != original {
				t.Fatal("source newlines changed", current, err)
			}
			if err := db.QueryRow(ctx, `SELECT content FROM translation WHERE id=$1`, translationID).Scan(&current); err != nil || current != draft {
				t.Fatal("translation newlines changed", current, err)
			}
			if err := db.QueryRow(ctx, `SELECT content FROM proof WHERE source_id=$1`, sourceID).Scan(&current); err != nil || current != proof {
				t.Fatal("proof newlines changed", current, err)
			}
			var columns int
			if err := db.QueryRow(ctx, `SELECT count(*) FROM information_schema.columns WHERE table_schema='app' AND table_name='source' AND column_name='line_break_after'`).Scan(&columns); err != nil || columns != 0 {
				t.Fatal("independent newline control remains in schema", columns, err)
			}
		})
	}
}

func TestImportDerivesOwnershipAndUnicodeSeparators(t *testing.T) {
	for _, test := range []struct {
		name, body, requirement string
		kind                    float64
	}{
		{"text whitespace", "\t\r\n\u0085\u00a0\u1680\u2000\u200a\u2028\u2029\u202f\u205f\u3000", "separator", 3},
		{"text nonblank", "\u3000原文\u00a0", "required", 3},
		{"image empty", "", "required", 2},
	} {
		t.Run(test.name, func(t *testing.T) {
			ctx, db := importTestDatabase(t)
			dir, manifest := fixture(t)
			data, m, err := Load(dir, manifest)
			if err != nil {
				t.Fatal(err)
			}
			data["User"][0]["email"] = m.SourceInstance + "@migration.test"
			data["File"][0]["type"] = test.kind
			data["Source"][0]["content"] = test.body
			data["Tip"] = []Document{{"_id": "note1", "source": "source1", "user": "account1", "content": "旧备注", "edit_time": "2026-01-01T00:00:00Z"}}
			plan, err := Build(ctx, db, data, m)
			if err != nil {
				t.Fatal(err)
			}
			if err := plan.Apply(ctx); err != nil {
				t.Fatal(err)
			}
			sourceID, projectID := plan.id("Source", "source1", "source"), plan.id("Project", "project1", "project")
			var body, requirement string
			var owner int64
			if err := db.QueryRow(ctx, `SELECT raw,requirement,project_id FROM source_detail WHERE id=$1`, sourceID).Scan(&body, &requirement, &owner); err != nil || body != test.body || requirement != test.requirement || owner != projectID {
				t.Fatal("source ownership or separator derivation changed", body, requirement, owner, err)
			}
			if err := db.QueryRow(ctx, `SELECT project_id FROM comment_detail WHERE id=$1`, plan.id("Tip", "note1", "comment")).Scan(&owner); err != nil || owner != projectID {
				t.Fatal("comment ownership did not follow its source page", owner, err)
			}
			if _, err := db.Exec(ctx, `DELETE FROM source WHERE id=$1`, sourceID); err != nil {
				t.Fatal(err)
			}
			var children int
			if err := db.QueryRow(ctx, `SELECT (SELECT count(*) FROM translation WHERE source_id=$1)+(SELECT count(*) FROM proof WHERE source_id=$1)+(SELECT count(*) FROM comment WHERE source_id=$1)`, sourceID).Scan(&children); err != nil || children != 0 {
				t.Fatal("deleted source retained imported child records", children, err)
			}
		})
	}
}

func TestImportSharedCurrentTranslationsAndArchivedAliases(t *testing.T) {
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
	if err = db.QueryRow(ctx, `SELECT count(*) FROM translation WHERE source_id=$1`, plan.id("Source", "source1", "source")).Scan(&count); err != nil || count != 1 {
		t.Fatal("multiple current rows", count, err)
	}
	if err = db.QueryRow(ctx, `SELECT content FROM translation WHERE id=$1`, id).Scan(&content); err != nil || content != "latest current" {
		t.Fatal("wrong latest text", content, err)
	}
	if err = db.QueryRow(ctx, `SELECT count(*) FROM proof WHERE source_id=$1`, plan.id("Source", "source1", "source")).Scan(&count); err != nil || count != 0 {
		t.Fatal("proof from a losing candidate leaked into the winner", count, err)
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
	var perms []string
	if err = db.QueryRow(ctx, `SELECT permissions FROM role_detail WHERE id=$1`, plan.id("ProjectRole", "role1", "role:project1")).Scan(&perms); err != nil {
		t.Fatal(err)
	}
	if len(perms) != 5 {
		t.Fatal("old explicit capability aliases were not normalized", perms)
	}
	if _, err = db.Exec(ctx, `INSERT INTO translation(source_id,content,creator_name,created_at) SELECT source_id,'human edit','人工',0 FROM translation WHERE id=$1`, id); err != nil {
		t.Fatal(err)
	}
	again, err := Build(ctx, db, data, m)
	if err != nil {
		t.Fatal(err)
	}
	if err = again.Apply(ctx); err != nil {
		t.Fatal("repeat import", err)
	}
	if err = db.QueryRow(ctx, `SELECT content FROM current_translation WHERE source_id=$1`, plan.id("Source", "source1", "source")).Scan(&content); err != nil || content != "human edit" {
		t.Fatal("repeat import overwrote current edit", content, err)
	}
}
func TestImportedIndependentTextsPreserveAuthorsAndUnknownSaveTimes(t *testing.T) {
	ctx, db := importTestDatabase(t)
	dir, manifest := fixture(t)
	data, m, err := Load(dir, manifest)
	if err != nil {
		t.Fatal(err)
	}
	data["User"][0]["email"] = m.SourceInstance + "@migration.test"
	data["User"] = append(data["User"], Document{"_id": "proof-account", "email": m.SourceInstance + "-proof@migration.test", "name": "校对者", "password_hash": "pbkdf2:sha256:260000$salt$hash"})
	data["Translation"][0]["proofreader"] = "proof-account"
	data["Project"][0]["create_time"] = "1970-01-01T00:00:00Z"
	data["Translation"][0]["create_time"] = "2000-01-01T00:00:00Z"
	data["Translation"][0]["edit_time"] = "2025-01-01T00:00:00Z"
	plan, err := Build(ctx, db, data, m)
	if err != nil {
		t.Fatal(err)
	}
	if err := plan.Apply(ctx); err != nil {
		t.Fatal(err)
	}
	sourceID := plan.id("Source", "source1", "source")
	var projectAt int64
	if err := db.QueryRow(ctx, `SELECT created_at FROM project WHERE id=$1`, plan.id("Project", "project1", "project")).Scan(&projectAt); err != nil || projectAt != 0 {
		t.Fatal("known epoch was treated as absent", projectAt, err)
	}
	for _, test := range []struct{ table, body, name, user string }{{"translation", "旧初稿\n", "原用户", "account1"}, {"proof", "校对正文\n ", "校对者", "proof-account"}} {
		var body, name string
		var author, at *int64
		if err := db.QueryRow(ctx, `SELECT content,created_by,creator_name,created_at FROM `+test.table+` WHERE source_id=$1`, sourceID).Scan(&body, &author, &name, &at); err != nil || body != test.body || name != test.name || author == nil || *author != plan.id("User", test.user, "user") || at != nil {
			t.Fatal("independent saved text attribution/time", test.table, body, name, author, at, err)
		}
	}
	if _, err := db.Exec(ctx, `UPDATE usr SET name='renamed' WHERE id=ANY($1::bigint[])`, []int64{plan.id("User", "account1", "user"), plan.id("User", "proof-account", "user")}); err != nil {
		t.Fatal(err)
	}
	var name string
	if err := db.QueryRow(ctx, `SELECT creator_name FROM proof WHERE source_id=$1`, sourceID).Scan(&name); err != nil || name != "校对者" {
		t.Fatal("saved author snapshot changed", name, err)
	}
	// An explicit empty save is current even when the imported value is nonempty
	// and its time is unknown. The backend view chooses the highest record id.
	if _, err := db.Exec(ctx, `INSERT INTO translation(source_id,content,created_by,creator_name,created_at) VALUES($1,'',$2,'人工',0)`, sourceID, plan.id("User", "account1", "user")); err != nil {
		t.Fatal(err)
	}
	again, err := Build(ctx, db, data, m)
	if err != nil {
		t.Fatal(err)
	}
	if err := again.Apply(ctx); err != nil {
		t.Fatal(err)
	}
	var body string
	var at *int64
	if err := db.QueryRow(ctx, `SELECT content,created_at FROM current_translation WHERE source_id=$1`, sourceID).Scan(&body, &at); err != nil || body != "" || at == nil || *at != 0 {
		t.Fatal("empty/epoch current save lost", body, at, err)
	}
	var removed int
	if err := db.QueryRow(ctx, `SELECT count(*) FROM information_schema.tables WHERE table_schema='app' AND table_name IN('translation_history','proof_history','term_history')`).Scan(&removed); err != nil || removed != 0 {
		t.Fatal("duplicate history tables remain", removed, err)
	}
}

func TestImportedCandidatesAreArchivedNotFabricatedSaveEvents(t *testing.T) {
	ctx, db := importTestDatabase(t)
	dir, manifest := fixture(t)
	data, m, err := Load(dir, manifest)
	if err != nil {
		t.Fatal(err)
	}
	data["User"][0]["email"] = m.SourceInstance + "@migration.test"
	data["Translation"] = nil
	for i := 1; i <= 8; i++ {
		data["Translation"] = append(data["Translation"], Document{"_id": fmt.Sprintf("candidate%d", i), "source": "source1", "target": "target1", "user": "account1", "proofreader": "account1", "content": fmt.Sprintf("draft %d", i), "proofread_content": fmt.Sprintf("proof %d", i), "edit_time": fmt.Sprintf("2025-01-%02dT00:00:00Z", i)})
	}
	plan, err := Build(ctx, db, data, m)
	if err != nil {
		t.Fatal(err)
	}
	if err := plan.Apply(ctx); err != nil {
		t.Fatal(err)
	}
	sourceID := plan.id("Source", "source1", "source")
	var translations, proofs, archives int
	if err := db.QueryRow(ctx, `SELECT (SELECT count(*) FROM translation WHERE source_id=$1),(SELECT count(*) FROM proof WHERE source_id=$1),(SELECT count(*) FROM import_meta.translation_merge_archive WHERE source_id=$1)`, sourceID).Scan(&translations, &proofs, &archives); err != nil || translations != 1 || proofs != 1 || archives != 7 {
		t.Fatal("alternatives became fake saves", translations, proofs, archives, err)
	}
	var draft, proof string
	if err := db.QueryRow(ctx, `SELECT t.content,p.content FROM current_translation t JOIN current_proof p ON p.source_id=t.source_id WHERE t.source_id=$1`, sourceID).Scan(&draft, &proof); err != nil || draft != "draft 8" || proof != "proof 8" {
		t.Fatal("winner pair mixed", draft, proof, err)
	}
	again, err := Build(ctx, db, data, m)
	if err != nil {
		t.Fatal(err)
	}
	if err := again.Apply(ctx); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(ctx, `SELECT count(*) FROM translation WHERE source_id=$1`, sourceID).Scan(&translations); err != nil || translations != 1 {
		t.Fatal("repeat imported artificial saves", translations, err)
	}
}

func TestImportedUnknownSaveAuthorsStayNull(t *testing.T) {
	ctx, db := importTestDatabase(t)
	dir, manifest := fixture(t)
	data, m, err := Load(dir, manifest)
	if err != nil {
		t.Fatal(err)
	}
	data["User"][0]["email"] = m.SourceInstance + "@migration.test"
	data["Translation"][0]["user"] = "missing-translator"
	data["Translation"][0]["proofreader"] = "missing-proofreader"
	plan, err := Build(ctx, db, data, m)
	if err != nil {
		t.Fatal(err)
	}
	if err := plan.Apply(ctx); err != nil {
		t.Fatal(err)
	}
	sourceID := plan.id("Source", "source1", "source")
	var unknown int
	if err := db.QueryRow(ctx, `SELECT count(*) FROM (SELECT created_by,creator_name FROM translation WHERE source_id=$1 UNION ALL SELECT created_by,creator_name FROM proof WHERE source_id=$1) s WHERE created_by IS NULL AND creator_name='未知'`, sourceID).Scan(&unknown); err != nil || unknown != 2 {
		t.Fatal("unknown save author fabricated", unknown, err)
	}
	var placeholders int
	if err := db.QueryRow(ctx, `SELECT count(*) FROM import_meta.migration_items WHERE source_instance=$1 AND old_model='User'`, m.SourceInstance).Scan(&placeholders); err != nil || placeholders != 1 {
		t.Fatal("unknown author became a synthetic account", placeholders, err)
	}
}

func TestImportedEmptyCurrentValueSurvives(t *testing.T) {
	ctx, db := importTestDatabase(t)
	dir, manifest := fixture(t)
	data, m, err := Load(dir, manifest)
	if err != nil {
		t.Fatal(err)
	}
	data["User"][0]["email"] = m.SourceInstance + "@migration.test"
	data["Translation"][0]["content"], data["Translation"][0]["proofread_content"] = "", ""
	plan, err := Build(ctx, db, data, m)
	if err != nil {
		t.Fatal(err)
	}
	if err := plan.Apply(ctx); err != nil {
		t.Fatal(err)
	}
	var body, name string
	var at *int64
	if err := db.QueryRow(ctx, `SELECT content,creator_name,created_at FROM current_translation WHERE source_id=$1`, plan.id("Source", "source1", "source")).Scan(&body, &name, &at); err != nil || body != "" || name != "原用户" || at != nil {
		t.Fatal("empty current text missing", body, name, at, err)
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
	if e = db.QueryRow(ctx, `SELECT p.project_set_id,s.name FROM project p JOIN project_set s ON s.id=p.project_set_id WHERE p.id=$1`, plan.id("Project", "project1", "project")).Scan(&setID, &setName); e != nil || setID != plan.id("ProjectSet", "set1", "project_set") || setName != "旧作品" {
		t.Fatal("original series identity or chapter membership was lost", setID, setName, e)
	}
	var code string
	if e = db.QueryRow(ctx, `SELECT template_code FROM role WHERE id=$1`, plan.id("ProjectRole", "role1", "role:project1")).Scan(&code); e != nil || code != "creator" {
		t.Fatal("creator/system protection was lost", code, e)
	}
	var body, key string
	var reset bool
	var proofs int
	if e = db.QueryRow(ctx, `SELECT content FROM translation WHERE id=$1`, plan.id("Translation", "translation1", "translation")).Scan(&body); e != nil || body != "旧初稿\n" {
		t.Fatal("ordinary current text changed", body, e)
	}
	if e = db.QueryRow(ctx, `SELECT count(*) FROM proof WHERE source_id=$1`, plan.id("Source", "source1", "source")).Scan(&proofs); e != nil || proofs != 1 {
		t.Fatal(proofs, e)
	}
	if e = db.QueryRow(ctx, `SELECT path FROM asset WHERE id=$1`, plan.id("File", "file1", "asset")).Scan(&key); e != nil || key != "actual-prefix/原来 storage name.png" {
		t.Fatal("physical key was renamed", key, e)
	}
	if e = db.QueryRow(ctx, `SELECT legacy_md5 FROM import_meta.asset_origins WHERE asset_id=$1`, plan.id("File", "file1", "asset")).Scan(&key); e != nil || key != "original-md5" {
		t.Fatal("asset provenance was lost", e)
	}
	var passwordHash, scheme string
	if e = db.QueryRow(ctx, `SELECT password_hash,password_scheme,needs_reset FROM usr WHERE id=$1`, plan.id("User", "account1", "user")).Scan(&passwordHash, &scheme, &reset); e != nil || reset || scheme != "pbkdf2_sha256" || passwordHash != text(data["User"][0]["password_hash"]) {
		t.Fatal("supported original password was not preserved", e)
	}
	// A repeat must not replace a human edit made after the one-time import.
	if _, e = db.Exec(ctx, `INSERT INTO translation(source_id,content,creator_name,created_at) SELECT source_id,'迁移后人工修改','人工',0 FROM translation WHERE id=$1`, plan.id("Translation", "translation1", "translation")); e != nil {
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
	if e = db.QueryRow(ctx, `SELECT content FROM current_translation WHERE source_id=$1`, plan.id("Source", "source1", "source")).Scan(&body); e != nil || body != "迁移后人工修改" {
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
		(SELECT count(*) FROM app.usr WHERE id=$2),
		(SELECT count(*) FROM app.asset WHERE id=$3),
		(SELECT count(*) FROM app.translation WHERE id=$4)`,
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
	if err := db.QueryRow(ctx, `SELECT count(*) FROM membership WHERE user_id=$1 AND team_id IS NOT NULL AND active`, plan.id("User", "account1", "user")).Scan(&count); err != nil || count != 2 {
		t.Fatal("legacy team memberships lost", count, err)
	}
}

func TestImportRejectsMixedTargetLanguagesWithinChapter(t *testing.T) {
	ctx, db := importTestDatabase(t)
	for _, language := range []string{"zh-CN", "zh-TW"} {
		t.Run(language, func(t *testing.T) {
			dir, manifest := fixture(t)
			data, m, err := Load(dir, manifest)
			if err != nil {
				t.Fatal(err)
			}
			data["Target"] = append(data["Target"], Document{"_id": "other-target", "project": "project1", "language": language})
			data["User"][0]["email"] = m.SourceInstance + "@migration.test"
			data["Translation"] = append(data["Translation"], Document{"_id": "other-translation", "source": "source1", "target": "other-target", "user": "account1", "content": "同语种的新译文", "edit_time": "2025-01-01T00:00:00Z"})
			plan, err := Build(ctx, db, data, m)
			if err != nil {
				t.Fatal(err)
			}
			if plan.Blocked() != (language == "zh-TW") {
				t.Fatal("target language conflict handling", plan.Report.Issues)
			}
			if language == "zh-TW" {
				if plan.Apply(ctx) == nil {
					t.Fatal("mixed languages were merged into one translation")
				}
				return
			}
			if err := plan.Apply(ctx); err != nil {
				t.Fatal(err)
			}
			var current string
			var histories int
			id := plan.id("Translation", "translation1", "translation")
			if id != plan.id("Translation", "other-translation", "translation") {
				t.Fatal("same-language targets split the current translation")
			}
			if err := db.QueryRow(ctx, `SELECT content FROM translation WHERE id=$1`, id).Scan(&current); err != nil || current != "同语种的新译文" {
				t.Fatal("same-language current translation lost", current, err)
			}
			if err := db.QueryRow(ctx, `SELECT count(*) FROM translation WHERE source_id=$1`, plan.id("Source", "source1", "source")).Scan(&histories); err != nil || histories != 1 {
				t.Fatal("same-language alternatives became fabricated saves", histories, err)
			}
		})
	}
}

func TestImportLanguageEditionsKeepLanguagesAndExplicitBases(t *testing.T) {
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
	if err = db.QueryRow(ctx, `SELECT count(*) FROM project_set WHERE team_id=$1`, teamID).Scan(&editions); err != nil || editions != 2 {
		t.Fatal("work editions lost", editions, err)
	}
	var alteredNames int
	if err = db.QueryRow(ctx, `SELECT count(*) FROM project_set WHERE team_id=$1 AND name<>$2`, teamID, data["ProjectSet"][0]["name"]).Scan(&alteredNames); err != nil || alteredNames != 0 {
		t.Fatal("language codes were added to the original work name", alteredNames, err)
	}
	if err = db.QueryRow(ctx, `SELECT count(*) FROM term_base_detail b WHERE b.project_set_id IN(SELECT id FROM project_set WHERE team_id=$1)`, teamID).Scan(&bases); err != nil || bases != 2 {
		t.Fatal("shared term bases missing", bases, err)
	}
	again, err := Build(ctx, db, data, m)
	if err != nil {
		t.Fatal(err)
	}
	if err = again.Apply(ctx); err != nil {
		t.Fatal("repeat import recreated the shared bases", err)
	}
	if err = db.QueryRow(ctx, `SELECT count(*) FROM term_base WHERE project_set_id IN(SELECT id FROM project_set WHERE team_id=$1)`, teamID).Scan(&bases); err != nil || bases != 2 {
		t.Fatal("repeat import changed shared term bases", bases, err)
	}
	for _, v := range []struct{ old, language string }{{"project1", "zh-CN"}, {"chapter2", "zh-TW"}} {
		var language string
		if err = db.QueryRow(ctx, `SELECT s.target_language FROM project p JOIN project_set s ON s.id=p.project_set_id WHERE p.id=$1`, plan.id("Project", v.old, "project")).Scan(&language); err != nil || language != v.language {
			t.Fatal("project inherited language changed", language, err)
		}
	}
	var targetTables, targetMappings int
	if err = db.QueryRow(ctx, `SELECT count(*) FROM information_schema.tables WHERE table_schema='app' AND table_name='target'`).Scan(&targetTables); err != nil || targetTables != 0 {
		t.Fatal("target must remain an offline source concept", targetTables, err)
	}
	if err = db.QueryRow(ctx, `SELECT count(*) FROM import_meta.migration_items WHERE source_instance=$1 AND old_model='Target'`, m.SourceInstance).Scan(&targetMappings); err != nil || targetMappings != 0 {
		t.Fatal("offline Target generated online identities", targetMappings, err)
	}

	var status, path string
	if err = db.QueryRow(ctx, `SELECT status,path FROM asset WHERE id=$1`, plan.id("File", "file1", "asset")).Scan(&status, &path); err != nil || status != "ready" || path != "actual-prefix/原来 storage name.png" {
		t.Fatal("storage-neutral import lost original path", err)
	}
}

func TestSourceCoordinatesUseFourDecimalsAfterRangeValidation(t *testing.T) {
	for _, test := range []struct {
		input any
		want  float64
	}{
		{float64(0), 0}, {float64(1), 1}, {float64(0.2), 0.2},
		{float64(0.123449), 0.1234}, {float64(0.12345), 0.1235},
		{json.Number("0.43216789"), 0.4322}, {float64(0.99999), 1},
	} {
		got := floating(test.input)
		if got == nil || *got != test.want {
			t.Fatalf("coordinate %#v = %v, want %v", test.input, got, test.want)
		}
	}
	for _, input := range []any{nil, "0.5", -0.00001, 1.00001, math.NaN(), math.Inf(1)} {
		if got := floating(input); got != nil {
			t.Fatalf("invalid coordinate %#v was rounded into a valid marker: %v", input, *got)
		}
	}
}
