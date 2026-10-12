package postgres

import (
	"io/fs"
	"strings"
	"testing"

	dbinit "poncis/backend/db"
)

// The initialization set must stay self-consistent: files are applied in filename order, so the
// schema and its functions come first and the foreign keys come last.
func TestInitSetOrderAndShape(t *testing.T) {
	names, err := fs.Glob(dbinit.Files, "*.sql")
	if err != nil || len(names) == 0 {
		t.Fatal(names, err)
	}
	if names[0] != "000_schema_and_functions.sql" {
		t.Fatalf("first file must create the schema, its extensions and its functions: %s", names[0])
	}
	if last := names[len(names)-1]; last != "999_foreign_keys.sql" {
		t.Fatalf("foreign keys must be applied last: %s", last)
	}
	for _, name := range names {
		raw, err := dbinit.Files.ReadFile(name)
		if err != nil {
			t.Fatal(name, err)
		}
		body := string(raw)
		for _, sourceSpecific := range []string{"import_meta", "migration_items", "legacy_artifacts", "merge_archive", "migration_ref", "legacy_md5", "legacy_protected"} {
			if strings.Contains(body, sourceSpecific) {
				t.Fatalf("%s contains offline import state %s", name, sourceSpecific)
			}
		}
		if strings.Contains(body, "CREATE TABLE schema_migrations") {
			// An empty database is initialized from this set; there is no change chain to track.
			t.Fatalf("%s reintroduces the migration ledger", name)
		}
		if strings.Contains(body, "CREATE TABLE app.river_") {
			// River owns its queue tables and creates them from its own migrations.
			t.Fatalf("%s defines River's own tables", name)
		}
	}
}
