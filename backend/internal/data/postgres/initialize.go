package postgres

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"strings"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"
	"github.com/riverqueue/river/rivermigrate"

	dbinit "poncis/backend/db"
)

// Initialize serializes application initialization in one transaction. River then uses its own
// migration lock after that connection has been returned to the same pool.
func Initialize(ctx context.Context, pool *pgxpool.Pool, opts Options) error {
	err := InTx(ctx, pool, func(tx Tx) error {
		if _, err := EntExec(ctx, tx, entsql.Dialect(dialect.Postgres).SelectExpr(
			Call(AdvisoryTransactionLock, int64(726831912)),
		)); err != nil {
			return err
		}
		return initialize(ctx, tx, opts.Schema)
	})
	if err != nil {
		return err
	}
	migrator, err := rivermigrate.New(riverpgxv5.New(pool), &rivermigrate.Config{Schema: opts.Schema})
	if err != nil {
		return err
	}
	_, err = migrator.Migrate(ctx, rivermigrate.DirectionUp, nil)
	return err
}

// initialize applies the application initialization set only to an empty schema, as its owner.
func initialize(ctx context.Context, tx Tx, schema string) error {
	existing, err := Eval[int64](ctx, tx, Scalar(entsql.Dialect(dialect.Postgres).
		Select(entsql.Count("*")).
		From(entsql.Table("pg_tables").Schema("pg_catalog")).
		Where(entsql.EQ("schemaname", schema))))
	if err != nil {
		return err
	}
	if existing > 0 {
		return checkAppSchema(ctx, tx, schema)
	}
	entries, err := fs.Glob(dbinit.Files, "*.sql")
	if err != nil {
		return err
	}
	if len(entries) == 0 {
		return errors.New("initialization set is empty")
	}
	for _, name := range entries {
		raw, err := dbinit.Files.ReadFile(name)
		if err != nil {
			return err
		}
		// A file carries many statements, so it runs on the simple protocol, which also keeps
		// dollar-quoted function bodies intact.
		if _, err = tx.Exec(ctx, string(raw), pgx.QueryExecModeSimpleProtocol); err != nil {
			return fmt.Errorf("init %s: %w", name, err)
		}
	}
	return nil
}

// The initialization contract is a complete application schema, never an arbitrary nonempty one.
var applicationRelations = []string{
	"asset",
	"comment",
	"page",
	"membership_request",
	"membership",
	"project_set",
	"project_user_edit",
	"project",
	"role_permission",
	"role",
	"source",
	"team",
	"term_base",
	"term",
	"task",
	"work_run",
	"analysis_run",
	"export_run",
	"task_item",
	"translation",
	"proof",
	"current_translation",
	"current_proof",
	"current_term",
	"source_detail",
	"comment_detail",
	"usr",
	"membership_request_detail",
	"project_detail",
	"role_detail",
	"term_base_detail",
}

// checkAppSchema walks the catalog once per fact instead of probing contract by contract: the
// relation names, each column's native type/nullability, and the zero-argument clock function are
// read once and every original condition is evaluated in Go against that snapshot.
func checkAppSchema(ctx context.Context, db DBTX, schema string) error {
	query := entsql.Dialect(dialect.Postgres)
	namespace := query.Select("oid").
		From(entsql.Table("pg_namespace").Schema("pg_catalog")).
		Where(entsql.EQ("nspname", schema))
	relations, err := EntMany[struct {
		Name string `db:"relname"`
	}](ctx, db, query.Select("relname").
		From(entsql.Table("pg_class").Schema("pg_catalog")).
		Where(entsql.In("relnamespace", namespace)))
	if err != nil {
		return err
	}
	relationExists := make(map[string]bool, len(relations))
	for _, relation := range relations {
		relationExists[relation.Name] = true
	}
	var missing []string
	for _, name := range applicationRelations {
		if !relationExists[name] {
			missing = append(missing, name)
		}
	}
	if len(missing) != 0 {
		return fmt.Errorf("incomplete application schema: %v", missing)
	}

	// The legacy-table contract is stated over information_schema.tables, so it stays separate
	// from to_regclass-style relation presence above.
	tables, err := EntMany[struct {
		Name string `db:"table_name"`
	}](ctx, db, query.Select("table_name").
		From(entsql.Table("tables").Schema("information_schema")).
		Where(entsql.EQ("table_schema", schema)))
	if err != nil {
		return err
	}
	tableExists := make(map[string]bool, len(tables))
	for _, table := range tables {
		tableExists[table.Name] = true
	}

	columns, err := EntMany[struct {
		Table    string `db:"table_name"`
		Column   string `db:"column_name"`
		DataType string `db:"data_type"`
		Nullable string `db:"is_nullable"`
	}](ctx, db, query.Select("table_name", "column_name", "data_type", "is_nullable").
		From(entsql.Table("columns").Schema("information_schema")).
		Where(entsql.EQ("table_schema", schema)))
	if err != nil {
		return err
	}
	columnTypes := make(map[string]string, len(columns))
	columnNullability := make(map[string]string, len(columns))
	for _, column := range columns {
		key := column.Table + "\x00" + column.Column
		columnTypes[key] = column.DataType
		columnNullability[key] = column.Nullable
	}
	hasColumn := func(table, column string) bool {
		_, ok := columnTypes[table+"\x00"+column]
		return ok
	}
	hasColumnType := func(table, column, dataType string) bool {
		value, ok := columnTypes[table+"\x00"+column]
		return ok && value == dataType
	}
	hasNullability := func(table, column, nullable string) bool {
		value, ok := columnNullability[table+"\x00"+column]
		return ok && value == nullable
	}

	compatible := true
	require := func(ok bool) {
		if !ok {
			compatible = false
		}
	}

	// Every identity is the application's bigint value, in tables and views alike.
	for _, column := range columns {
		if column.Column == "id" {
			require(column.DataType == "bigint")
		}
	}
	require(hasColumn("team", "join_policy"))
	require(!relationExists["join_setting"])
	require(hasColumnType("asset", "path", "text"))

	// Legacy relations of the removed models must not survive beside the current schema.
	// These rejected names (including task_runs) are not active application entities.
	for _, name := range []string{
		"project_tags", "project_tag", "operation_requests", "operation_request",
		"file_versions", "file_version", "source_history", "translation_history",
		"proof_history", "term_history", "files", "pages", "tasks", "task_runs",
		"target", "outbox", "outbox_event", "session", "sessions",
		"task_group", "analysis_task", "prefill_task", "export_task", "term_task",
	} {
		require(!tableExists[name])
	}

	// River owns the only database-native time columns; application times are Unix milliseconds.
	for _, column := range columns {
		if strings.HasPrefix(column.Table, "river_") {
			continue
		}
		switch column.DataType {
		case "timestamp with time zone", "timestamp without time zone", "date":
			require(false)
		}
	}
	for _, column := range columns {
		switch column.Column {
		case "active_version_id", "file_version_id", "previous_version_id", "version_no":
			require(false)
		}
	}

	// Required, forbidden, typed and nullable columns of the current model, one rule per table.
	for _, rule := range []struct {
		table     string
		required  []string
		forbidden []string
	}{
		{table: "page", required: []string{"asset_id"}, forbidden: []string{"parent_id", "archived", "version", "source_set_version", "no_text", "created_at"}},
		{table: "source", required: []string{"raw"}, forbidden: []string{"project_id", "archived", "requirement"}},
		{table: "comment", forbidden: []string{"project_id", "updated_at"}},
		{table: "project", forbidden: []string{"source_title", "target_title", "term_extract_token", "term_extract_started_at", "last_term_extract_hash", "last_term_extract_result"}},
		{table: "asset", required: []string{"project_id"}, forbidden: []string{"team_id", "user_id", "display_name", "width", "height", "created_at", "retention", "unavailable_reason"}},
		{table: "membership_request", forbidden: []string{"creator_name_snapshot", "decided_by"}},
		{table: "role", forbidden: []string{"scope"}},
		{table: "term_base", forbidden: []string{"edit_time"}},
		{table: "usr", forbidden: []string{"avatar_asset_id", "created_at", "auth_revision"}},
		{table: "team", forbidden: []string{"avatar_asset_id"}},
		{table: "source", forbidden: []string{"version", "text_version", "source_text_version", "translation_version", "selected", "selector_id", "selected_at"}},
		{table: "translation", forbidden: []string{"version", "text_version", "source_text_version", "translation_version", "selected", "selector_id", "selected_at"}},
		{table: "proof", forbidden: []string{"version", "text_version", "source_text_version", "translation_version", "selected", "selector_id", "selected_at"}},
		{table: "translation", forbidden: []string{"project_id", "contributor_id", "updated_by", "updated_at"}},
		{table: "proof", forbidden: []string{"project_id", "contributor_id", "updated_by", "updated_at"}},
		{table: "term", forbidden: []string{"version", "edit_time", "last_editor_name", "term_id", "deleted", "origin"}},
		{table: "task", forbidden: []string{"kind", "project_id", "initiated_by", "retry_count"}},
	} {
		for _, name := range rule.required {
			require(hasColumn(rule.table, name))
		}
		for _, name := range rule.forbidden {
			require(!hasColumn(rule.table, name))
		}
	}
	require(hasNullability("asset", "project_id", "NO"))

	// Saved text records share exactly the same three identity columns across the three tables.
	recordIdentityColumns := 0
	for _, column := range columns {
		switch column.Table {
		case "translation", "proof", "term":
			switch column.Column {
			case "created_by", "creator_name", "created_at":
				recordIdentityColumns++
			}
		}
	}
	require(recordIdentityColumns == 9)

	// One task receipt carries the complete lifecycle contract.
	taskContractColumns := 0
	for _, column := range columns {
		if column.Table != "task" {
			continue
		}
		switch column.Column {
		case "storage_bytes", "queued_at", "started_at", "finished_at", "status":
			taskContractColumns++
		}
	}
	require(taskContractColumns == 5)

	// The work operation, frozen targets and execution receipt have distinct
	// owners. An older task/task_group model must not appear ready just because
	// it happens to expose the same five lifecycle columns.
	for _, rule := range []struct {
		table, column, dataType, nullable string
	}{
		{"task", "run_id", "bigint", "YES"},
		{"task", "status", "text", "NO"},
		{"task", "storage_bytes", "bigint", "NO"},
		{"task", "queued_at", "bigint", "NO"},
		{"task", "started_at", "bigint", "YES"},
		{"task", "finished_at", "bigint", "YES"},
		{"work_run", "kind", "text", "NO"},
		{"work_run", "scope", "text", "NO"},
		{"work_run", "project_set_id", "bigint", "NO"},
		{"work_run", "project_id", "bigint", "YES"},
		{"work_run", "page_id", "bigint", "YES"},
		{"work_run", "initiated_by", "bigint", "NO"},
		{"work_run", "retry_count", "integer", "NO"},
		{"work_run", "cancelled", "boolean", "NO"},
		{"work_run", "created_at", "bigint", "NO"},
		{"analysis_run", "run_id", "bigint", "NO"},
		{"analysis_run", "mode", "text", "NO"},
		{"export_run", "run_id", "bigint", "NO"},
		{"export_run", "mode", "text", "NO"},
		{"export_run", "format", "text", "NO"},
		{"export_run", "output_path", "text", "NO"},
		{"export_run", "artifact_asset_id", "bigint", "YES"},
		{"task_item", "run_id", "bigint", "NO"},
		{"task_item", "task_id", "bigint", "NO"},
		{"task_item", "ordinal", "integer", "NO"},
		{"task_item", "project_id", "bigint", "NO"},
		{"task_item", "page_id", "bigint", "YES"},
		{"task_item", "display_name", "text", "NO"},
		{"task_item", "skip_reason", "text", "YES"},
	} {
		require(hasColumnType(rule.table, rule.column, rule.dataType))
		require(hasNullability(rule.table, rule.column, rule.nullable))
	}

	require(hasColumnType("term", "type", "integer"))
	require(relationExists["object_id_seq"])

	// to_regprocedure('%I.now_ms()') is the zero-argument clock function of this schema.
	functions, err := Eval[int64](ctx, db, Scalar(query.Select(entsql.Count("*")).
		From(entsql.Table("pg_proc").Schema("pg_catalog")).
		Where(entsql.EQ("proname", "now_ms")).
		Where(entsql.EQ("pronargs", 0)).
		Where(entsql.In("pronamespace", namespace))))
	if err != nil {
		return err
	}
	require(functions > 0)

	if !compatible {
		return errors.New("application schema is incompatible; rebuild an empty database with the current initialization set")
	}
	return nil
}

// Ready validates the application contract and River's own migration state.
func Ready(ctx context.Context, db DBTX, schema string) error {
	if err := checkAppSchema(ctx, db, schema); err != nil {
		return err
	}
	version, err := Eval[int64](ctx, db, Scalar(entsql.Dialect(dialect.Postgres).
		SelectExpr(Call(Coalesce, Call(Maximum, Column("version")), int64(0))).
		From(entsql.Table("river_migration"))))
	if err != nil {
		return err
	}
	if version < 1 {
		return errors.New("River schema not initialized")
	}
	return nil
}
