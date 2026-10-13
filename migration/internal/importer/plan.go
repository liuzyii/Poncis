package importer

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"poncis/migration/internal/platform"
)

type row struct {
	Model, OldID, Kind, Table string
	Values                    map[string]any
	Hash                      string
	Existing                  bool
	// MappingOnly records another legacy identity for an already planned current row.
	MappingOnly bool
	// MappingID overrides Values["id"] for archive tables with a differently named primary key.
	MappingID int64
}
type update struct {
	SQL  string
	Args []any
}
type metadataRow struct {
	Table  string
	Values map[string]any
}
type Plan struct {
	Manifest        Manifest
	Report          Report
	rows            []row
	updates         []update
	metadata        []metadataRow
	ids             map[string]int64
	existing        map[string]bool
	hashes          map[string]string
	data            Dataset
	index           map[string]map[string]Document
	db              *pgxpool.Pool
	ctx             context.Context
	err             error
	rolePermissions map[int64][]string
	reserved        []int64
}

func Build(ctx context.Context, db *pgxpool.Pool, data Dataset, manifest Manifest) (*Plan, error) {
	p := &Plan{Manifest: manifest, Report: Report{SourceInstance: manifest.SourceInstance, SourceVersion: manifest.SourceVersion, SnapshotID: manifest.SnapshotID, MappingVersion: MappingVersion, SourceCounts: map[string]int{}, ImportedCounts: map[string]int{}, Issues: []Issue{}}, ids: map[string]int64{}, existing: map[string]bool{}, data: data, index: map[string]map[string]Document{}, db: db, ctx: ctx, rolePermissions: map[int64][]string{}}
	p.hashes = map[string]string{}
	// Read prior identities once. Large snapshots must not perform a query for every reference.
	prior, e := db.Query(ctx, `SELECT old_model,old_id,new_kind,new_id,mapping_version,input_hash FROM import_meta.migration_items WHERE source_instance=$1`, manifest.SourceInstance)
	if e != nil {
		return nil, e
	}
	for prior.Next() {
		var model, old, kind, version, hash string
		var id int64
		if e := prior.Scan(&model, &old, &kind, &id, &version, &hash); e != nil {
			prior.Close()
			return nil, e
		}
		if version != MappingVersion {
			prior.Close()
			return nil, fmt.Errorf("existing mapping uses incompatible version")
		}
		key := model + "/" + old + "/" + kind
		p.ids[key] = id
		p.existing[key] = true
		p.hashes[key] = hash
	}
	if e := prior.Err(); e != nil {
		prior.Close()
		return nil, e
	}
	prior.Close()
	for model, docs := range data {
		p.Report.SourceCounts[model] = len(docs)
		p.index[model] = map[string]Document{}
		for _, d := range docs {
			p.index[model][text(d["_id"])] = d
		}
	}
	p.accounts()
	p.organization()
	p.rolesAndMemberships()
	p.glossaries()
	p.files()
	p.sources()
	p.translations()
	p.artifacts()
	if p.err != nil {
		return nil, p.err
	}
	p.Report.IDMap = make(map[string]string, len(p.ids))
	for key, id := range p.ids {
		p.Report.IDMap[key] = strconv.FormatInt(id, 10)
	}
	return p, nil
}
func (p *Plan) issue(model, id, field, message string, blocking bool) {
	severity := "warning"
	if blocking {
		severity = "blocking"
	}
	p.Report.Issues = append(p.Report.Issues, Issue{severity, model, id, field, message})
}
func (p *Plan) id(model, old, kind string) int64 {
	if old == "" || p.err != nil {
		return 0
	}
	key := model + "/" + old + "/" + kind
	if id, ok := p.ids[key]; ok {
		return id
	}
	if len(p.reserved) == 0 {
		ids, err := platform.ReserveIDs(p.ctx, p.db, 1024)
		if err != nil {
			p.err = fmt.Errorf("reserve entity IDs: %w", err)
			return 0
		}
		p.reserved = ids
	}
	id := p.reserved[0]
	p.reserved = p.reserved[1:]
	p.ids[key] = id
	return id
}
func (p *Plan) ref(model, old, kind string) any {
	if old == "" {
		return nil
	}
	if _, ok := p.index[model][old]; !ok {
		p.issue(model, old, "reference", "Referenced document is missing", true)
		return nil
	}
	return p.id(model, old, kind)
}
func (p *Plan) add(model string, d Document, kind, table string, fields map[string]any) {
	old := text(d["_id"])
	id := p.id(model, old, kind)
	if fields["id"] == nil {
		fields["id"] = id
	}
	key := model + "/" + old + "/" + kind
	hash := hashDoc(d)
	if p.existing[key] {
		if p.hashes[key] != hash {
			p.issue(model, old, "_id", "Imported source changed; old snapshots cannot overwrite new edits", true)
		}
	}
	p.rows = append(p.rows, row{Model: model, OldID: old, Kind: kind, Table: table, Values: fields, Hash: hash, Existing: p.existing[key]})
	p.Report.ImportedCounts[table]++
}
func (p *Plan) hasBlocking() bool {
	return slices.ContainsFunc(p.Report.Issues, func(i Issue) bool { return i.Severity == "blocking" })
}

var rollbackDryRun = errors.New("dry-run rollback")

func (p *Plan) Validate(ctx context.Context) error { return p.apply(ctx, true) }
func (p *Plan) Apply(ctx context.Context) error    { return p.apply(ctx, false) }
func (p *Plan) apply(ctx context.Context, dryRun bool) error {
	if p.hasBlocking() {
		return fmt.Errorf("migration has blocking issues; inspect the report")
	}
	err := platform.InTx(ctx, p.db, func(tx pgx.Tx) error {
		if _, e := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1,1))`, p.Manifest.SourceInstance); e != nil {
			return e
		}
		batch := &pgx.Batch{}
		labels := []string{}
		flush := func() error {
			if batch.Len() == 0 {
				return nil
			}
			results := tx.SendBatch(ctx, batch)
			for _, label := range labels {
				if _, e := results.Exec(); e != nil {
					_ = results.Close()
					return fmt.Errorf("import %s: %w", label, e)
				}
			}
			if e := results.Close(); e != nil {
				return e
			}
			batch = &pgx.Batch{}
			labels = nil
			return nil
		}
		queue := func(label, sql string, args ...any) { batch.Queue(sql, args...); labels = append(labels, label) }
		mappingRows := make([]int, 0, len(p.rows))
		historyRows := map[string][]int{}
		for i, r := range p.rows {
			if r.Existing {
				continue
			}
			mappingRows = append(mappingRows, i)
			label := r.Model + "/" + r.OldID
			if !r.MappingOnly {
				switch r.Table {
				case "source_history", "translation_history", "term_history":
					historyRows[r.Table] = append(historyRows[r.Table], i)
					continue
				}
				columns := make([]string, 0, len(r.Values))
				for k := range r.Values {
					columns = append(columns, k)
				}
				sort.Strings(columns)
				args := make([]any, len(columns))
				places := make([]string, len(columns))
				quoted := make([]string, len(columns))
				for i, key := range columns {
					args[i] = r.Values[key]
					places[i] = fmt.Sprintf("$%d", i+1)
					quoted[i] = pgx.Identifier{key}.Sanitize()
				}
				sql := `INSERT INTO ` + importTable(r.Table).Sanitize() + ` (` + strings.Join(quoted, ",") + `) VALUES (` + strings.Join(places, ",") + ")"
				// Chapter creation supplies an empty target identity. Replace it with the stable legacy identity before importing any translation references.
				if r.Table == "targets" {
					sql += ` ON CONFLICT(project_id) DO UPDATE SET id=excluded.id,description=excluded.description`
				}
				queue(label, sql, args...)
				if r.Table == "projects" {
					for _, tag := range stringsOf(p.index["Project"][r.OldID]["tags"]) {
						if strings.TrimSpace(tag) != "" {
							queue(label, `INSERT INTO project_tags(project_id,tag) VALUES($1,$2) ON CONFLICT DO NOTHING`, r.Values["id"], tag)
						}
					}
				}
				if r.Table == "roles" {
					for _, permission := range p.rolePermissions[r.Values["id"].(int64)] {
						queue(label, `INSERT INTO role_permissions(role_id,permission) VALUES($1,$2) ON CONFLICT DO NOTHING`, r.Values["id"], permission)
					}
				}
			}
			if batch.Len() >= 512 {
				if e := flush(); e != nil {
					return e
				}
			}
		}
		if e := flush(); e != nil {
			return e
		}
		// Histories depend on current rows, and no current row depends on history.
		// Keep foreign keys and retention triggers active during each COPY.
		for _, table := range []string{"source_history", "translation_history", "term_history"} {
			if err := p.copyHistory(ctx, tx, table, historyRows[table]); err != nil {
				return err
			}
		}
		if len(mappingRows) != 0 {
			// Mappings have no application-table dependencies. Copy them after the
			// business rows, including aliases, without allocating a second row set.
			_, e := tx.CopyFrom(ctx, pgx.Identifier{"import_meta", "migration_items"},
				[]string{"source_instance", "old_model", "old_id", "new_kind", "new_id", "input_hash", "disposition", "mapping_version"},
				pgx.CopyFromSlice(len(mappingRows), func(i int) ([]any, error) {
					r := p.rows[mappingRows[i]]
					mappedID := r.Values["id"]
					if r.MappingID != 0 {
						mappedID = r.MappingID
					}
					return []any{p.Manifest.SourceInstance, r.Model, r.OldID, r.Kind, mappedID, r.Hash, "imported", MappingVersion}, nil
				}))
			if e != nil {
				return fmt.Errorf("import identity mappings: %w", e)
			}
		}
		for _, evidence := range p.metadata {
			switch evidence.Table {
			case "asset_origins":
				queue("asset provenance", `INSERT INTO import_meta.asset_origins(asset_id,legacy_md5) VALUES($1,$2) ON CONFLICT(asset_id) DO NOTHING`, evidence.Values["asset_id"], evidence.Values["legacy_md5"])
			case "translation_history_origins":
				queue("history provenance", `INSERT INTO import_meta.translation_history_origins(history_id,migration_ref) VALUES($1,$2) ON CONFLICT(history_id) DO NOTHING`, evidence.Values["history_id"], evidence.Values["migration_ref"])
			default:
				return fmt.Errorf("unsupported metadata table %s", evidence.Table)
			}
			if batch.Len() >= 512 {
				if err := flush(); err != nil {
					return err
				}
			}
		}
		if err := flush(); err != nil {
			return err
		}
		for _, u := range p.updates {
			queue("reference updates", u.SQL, u.Args...)
			if batch.Len() >= 512 {
				if e := flush(); e != nil {
					return e
				}
			}
		}
		if e := flush(); e != nil {
			return e
		}
		projectIDs := make([]int64, 0, len(p.data["Project"]))
		teamIDs := make([]int64, 0, len(p.data["Team"]))
		for _, row := range p.rows {
			if row.Table == "projects" {
				projectIDs = append(projectIDs, row.Values["id"].(int64))
			} else if row.Table == "teams" {
				teamIDs = append(teamIDs, row.Values["id"].(int64))
			}
		}
		if err := CompleteProjectRoles(ctx, tx, projectIDs); err != nil {
			return fmt.Errorf("complete project role presets: %w", err)
		}
		if err := completeTeamRoles(ctx, tx, teamIDs); err != nil {
			return fmt.Errorf("complete team role presets: %w", err)
		}
		if dryRun {
			return rollbackDryRun
		}
		return nil
	})
	if dryRun && errors.Is(err, rollbackDryRun) {
		return nil
	}
	if err == nil {
		p.Report.Applied = true
	}
	return err
}

func (p *Plan) copyHistory(ctx context.Context, tx pgx.Tx, table string, rows []int) error {
	type group struct {
		columns []string
		rows    []int
	}
	groups := []group{}
	byColumns := map[string]int{}
	for _, index := range rows {
		columns := make([]string, 0, len(p.rows[index].Values))
		for column := range p.rows[index].Values {
			columns = append(columns, column)
		}
		sort.Strings(columns)
		key := strings.Join(columns, ",")
		i, exists := byColumns[key]
		if !exists {
			i = len(groups)
			byColumns[key] = i
			groups = append(groups, group{columns: columns})
		}
		groups[i].rows = append(groups[i].rows, index)
	}
	// Equal column sets preserve omitted defaults such as recorded_at. Retention
	// keeps the highest five preallocated IDs, regardless of the group order.
	for _, g := range groups {
		_, err := tx.CopyFrom(ctx, importTable(table), g.columns, pgx.CopyFromSlice(len(g.rows), func(i int) ([]any, error) {
			values := p.rows[g.rows[i]].Values
			args := make([]any, len(g.columns))
			for j, column := range g.columns {
				args[j] = values[column]
			}
			return args, nil
		}))
		if err != nil {
			return fmt.Errorf("import %s: %w", table, err)
		}
	}
	return nil
}

// Only these historical objects belong to offline metadata. Every runtime object
// remains explicitly qualified in the application schema.
func importTable(table string) pgx.Identifier {
	switch table {
	case "legacy_artifacts", "term_base_merge_archive", "translation_merge_archive":
		return pgx.Identifier{"import_meta", table}
	}
	return pgx.Identifier{"app", table}
}
func (p *Plan) user(old, fallback string) any {
	if old != "" {
		if _, ok := p.index["User"][old]; ok {
			return p.id("User", old, "user")
		}
	}
	if old == "" {
		old = "missing:" + fallback
	}
	key := "User/" + old + "/user"
	if _, ok := p.ids[key]; !ok {
		d := Document{"_id": old, "placeholder": true}
		p.add("User", d, "user", "users", map[string]any{"name": "历史缺失成员", "email": "placeholder-" + strconv.FormatInt(p.id("User", old, "user"), 10) + "@invalid.local", "password_hash": "", "password_scheme": "unknown", "needs_reset": true, "disabled": true, "is_placeholder": true})
		p.issue("User", old, "user", "Disabled placeholder preserves missing attribution", false)
	}
	return p.id("User", old, "user")
}
func (p *Plan) optionalUser(old string) any {
	if old == "" {
		return nil
	}
	return p.user(old, old)
}

// A legacy document has no reliable historical rename ledger. Capture the name
// present in the read-only snapshot, without retaining an online user reference.
func (p *Plan) editorName(old string) string {
	if name := text(p.index["User"][old]["name"]); name != "" {
		return name
	}
	return "未知"
}
func (p *Plan) language(value any) string {
	key := text(value)
	if code := p.Manifest.LanguageCodes[key]; code != "" {
		return code
	}
	if d, ok := p.index["Language"][key]; ok {
		return text(d["code"])
	}
	if len(key) >= 2 && len(key) <= 35 && len(key) != 24 && !strings.Contains(key, " ") {
		return key
	}
	p.issue("Language", key, "code", "Language reference requires an explicit code map", true)
	return "und"
}
func (p *Plan) accounts() {
	emails := map[string]bool{}
	for _, d := range p.data["User"] {
		id := text(d["_id"])
		email := strings.ToLower(text(d["email"]))
		if !validEmail(email) || emails[email] {
			p.issue("User", id, "email", "Missing, invalid or duplicate account email", true)
		}
		emails[email] = true
		hash := text(d["password_hash"])
		scheme := passwordScheme(hash)
		reset := scheme == "unknown"
		if reset {
			hash = ""
			p.issue("User", id, "password_hash", "Account requires a password reset; original hash remains only in the private archive", false)
		}
		p.add("User", d, "user", "users", map[string]any{"name": text(d["name"]), "email": email, "password_hash": hash, "password_scheme": scheme, "needs_reset": reset, "disabled": boolean(d["banned"]), "admin": boolean(d["admin"])})
	}
}

// Preserve PBKDF2-SHA256 hashes verbatim; migration never needs plaintext passwords.
func passwordScheme(hash string) string {
	if strings.HasPrefix(hash, "pbkdf2:sha256:260000$") {
		return "pbkdf2_sha256"
	}
	return "unknown"
}
func (p *Plan) organization() {
	for _, d := range p.data["Team"] {
		p.add("Team", d, "team", "teams", map[string]any{"name": text(d["name"]), "description": text(d["intro"])})
	}
	type pair struct{ Source, Target string }
	targetByProject := map[string]Document{}
	pairs := map[string]pair{}
	for _, d := range p.data["Target"] {
		chapter := text(d["project"])
		if _, ok := targetByProject[chapter]; ok {
			p.issue("Project", chapter, "targets", "Multiple target identities require a lossless chapter split before import", true)
		}
		targetByProject[chapter] = d
	}
	for _, d := range p.data["Project"] {
		old := text(d["_id"])
		target, ok := targetByProject[old]
		if !ok {
			p.issue("Project", old, "target", "Project target is missing", true)
			continue
		}
		pairs[old] = pair{p.language(d["source_language"]), p.language(target["language"])}
	}
	setForChapter := map[string]int64{}
	for _, d := range p.data["ProjectSet"] {
		old := text(d["_id"])
		groups := map[string]pair{}
		for _, chapter := range p.data["Project"] {
			if text(chapter["project_set"]) == old {
				v := pairs[text(chapter["_id"])]
				groups[strings.ToLower(v.Source)+"→"+strings.ToLower(v.Target)] = v
			}
		}
		if len(groups) == 0 {
			if p.Manifest.DefaultSourceLanguage == "" || p.Manifest.DefaultTargetLanguage == "" {
				p.issue("ProjectSet", old, "languages", "An empty work requires declared default_source_language/default_target_language", true)
			}
			v := pair{p.Manifest.DefaultSourceLanguage, p.Manifest.DefaultTargetLanguage}
			groups[strings.ToLower(v.Source)+"→"+strings.ToLower(v.Target)] = v
		}
		keys := make([]string, 0, len(groups))
		for key := range groups {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		for i, key := range keys {
			v := groups[key]
			kind := "project_set"
			// Language editions keep their own identity and language pair, but the name stays as written.
			name := text(d["name"])
			if i > 0 {
				kind = "edition:" + key
			}
			if v.Source == "" || v.Target == "" || strings.EqualFold(v.Source, v.Target) {
				p.issue("ProjectSet", old, "languages", "Invalid work language pair", true)
			}
			p.add("ProjectSet", d, kind, "project_sets", map[string]any{"team_id": p.ref("Team", text(d["team"]), "team"), "name": name, "description": text(d["intro"]), "source_language": v.Source, "target_language": v.Target})
			for _, chapter := range p.data["Project"] {
				chapterOld := text(chapter["_id"])
				if text(chapter["project_set"]) == old && pairs[chapterOld] == v {
					setForChapter[chapterOld] = p.id("ProjectSet", old, kind)
				}
			}
		}
		if len(keys) > 1 {
			p.issue("ProjectSet", old, "languages", "Work split into language editions; every original chapter and its translation identity are retained", false)
		}
	}
	for _, d := range p.data["Project"] {
		old := text(d["_id"])
		status := "active"
		if number(d["status"]) == 1 {
			status = "completed"
		} else if number(d["status"]) == 4 {
			status = "archived"
		}
		set, ok := p.index["ProjectSet"][text(d["project_set"])]
		if !ok || text(set["team"]) != text(d["team"]) {
			p.issue("Project", old, "project_set", "Missing work or team mismatch", true)
		}
		// The backup's creation time is restored when it has one; otherwise the database default applies.
		fields := map[string]any{"project_set_id": setForChapter[old], "name": text(d["name"]), "description": text(d["intro"]), "source_title": text(d["source_name"]), "target_title": text(d["target_name"]), "status": status}
		if created := timestamp(d["create_time"]); created != nil {
			fields["created_at"] = created
		}
		p.add("Project", d, "project", "projects", fields)
	}
	for _, d := range p.data["Target"] {
		p.add("Target", d, "target", "targets", map[string]any{"project_id": p.ref("Project", text(d["project"]), "project"), "description": text(d["intro"])})
	}
}

func (p *Plan) rolesAndMemberships() {
	created := map[string]bool{}
	for _, kind := range []string{"Team", "Project"} {
		model := kind + "UserRelation"
		roleModel := kind + "Role"
		scope := strings.ToLower(kind)
		for _, role := range p.data[roleModel] {
			if group := text(role["group"]); group != "" {
				role = p.membershipRole(kind, group, role)
				if role == nil {
					continue
				}
				key := roleModel + text(role["_id"]) + group
				if !created[key] {
					created[key] = true
					p.addRole(kind, group, role)
				}
			}
		}
		for _, d := range p.data[model] {
			id := text(d["_id"])
			group := text(d["group"])
			roleID := text(d["role"])
			role, ok := p.index[roleModel][roleID]
			if !ok {
				p.issue(model, id, "role", "Membership role missing", true)
				continue
			}
			if text(role["group"]) != "" && text(role["group"]) != group {
				p.issue(model, id, "role", "Role belongs to another group", true)
				continue
			}
			role = p.membershipRole(kind, group, role)
			if role == nil {
				continue
			}
			roleID = text(role["_id"])
			cloneKind := "role:" + group
			roleKey := roleModel + roleID + group
			if !created[roleKey] {
				created[roleKey] = true
				p.addRole(kind, group, role)
			}
			oldUser := text(d["user"])
			if user, ok := p.index["User"][oldUser]; !ok || boolean(user["banned"]) {
				p.issue(model, id, "user", "Disabled or missing member archived without granting access", false)
				continue
			}
			p.add(model, d, "membership", "memberships", map[string]any{"user_id": p.ref("User", oldUser, "user"), scope + "_id": p.ref(kind, group, scope), "role_id": p.id(roleModel, roleID, cloneKind)})
		}
	}
}

// Senior was a legacy team preset. Resolve it to the team's administrator at
// import time so the runtime has only the current role and permission contract.
func (p *Plan) membershipRole(kind, group string, role Document) Document {
	if kind != "Team" || !boolean(role["system"]) || text(role["system_code"]) != "senior" {
		return role
	}
	var globalAdmin Document
	for _, candidate := range p.data["TeamRole"] {
		if !boolean(candidate["system"]) || text(candidate["system_code"]) != "admin" {
			continue
		}
		switch text(candidate["group"]) {
		case group:
			return candidate
		case "":
			globalAdmin = candidate
		}
	}
	if globalAdmin != nil {
		return globalAdmin
	}
	p.issue("TeamRole", text(role["_id"]), "system_code", "Senior role requires a source administrator role in the same team", true)
	return nil
}

func defaultPermission(scope string, n int64) []string {
	// Coarse legacy actions with ambiguous new authority require a manifest decision.
	if scope == "project" {
		switch n {
		case 1:
			return []string{"project.read", "file.read"}
		case 1110:
			return []string{"translation.edit", "comment.edit_own"}
		case 1130:
			return []string{"translation.edit", "comment.edit_others"}
		case 1140:
			return []string{"translation.select"}
		case 1060:
			return []string{"file.export"}
		}
	}
	return nil
}

func (p *Plan) addRole(kind, group string, role Document) {
	scope := strings.ToLower(kind)
	roleModel := kind + "Role"
	roleID := text(role["_id"])
	cloneKind := "role:" + group

	perms := []string{}
	for _, value := range values(role["permissions"]) {
		permission := number(value)
		key := scope + ":" + fmt.Sprint(permission)
		mapped, ok := p.Manifest.PermissionMap[key]
		if !ok {
			mapped = defaultPermission(scope, permission)
			if mapped == nil {
				p.issue(roleModel, roleID, "permissions", "Permission "+key+" needs an explicit mapping", true)
			}
		}
		for _, capability := range mapped {
			// An explicit legacy mapping becomes the shared edit capability plus its note scope.
			switch capability {
			case "translation.edit_own":
				perms = append(perms, "translation.edit", "comment.edit_own")
			case "translation.edit_others":
				perms = append(perms, "translation.edit", "comment.edit_others")
			default:
				perms = append(perms, capability)
			}
		}
	}
	sort.Strings(perms)
	perms = slices.Compact(perms)
	// Range validation runs after the legacy conversion and de-duplication.
	for _, capability := range perms {
		allowed := knownProjectCapabilities
		if scope == "team" {
			allowed = knownTeamCapabilities
		}
		if !slices.Contains(allowed, capability) {
			p.issue(roleModel, roleID, "permissions", "Unknown or out-of-scope target capability "+capability, true)
		}
	}
	fields := map[string]any{"scope": scope, scope + "_id": p.ref(kind, group, scope), "name": text(role["_name"]), "management_level": number(role["level"])}
	p.rolePermissions[p.id(roleModel, roleID, cloneKind)] = perms
	if boolean(role["system"]) {
		code := text(role["system_code"])
		codes := []string{"creator", "admin", "coordinator", "proofreader", "translator", "picture_editor", "supporter", "observer"}
		if scope == "team" {
			codes = []string{"creator", "admin", "senior", "member", "beginner"}
		}
		if !slices.Contains(codes, code) {
			p.issue(roleModel, roleID, "system_code", "Missing or unknown system role code requires review", true)
		} else {
			fields["template_code"] = code
		}
	}
	p.add(roleModel, role, cloneKind, "roles", fields)
}

var knownProjectCapabilities = []string{"project.read", "project.manage", "members.manage", "file.read", "file.edit", "source.edit", "translation.edit", "comment.edit_own", "comment.edit_others", "translation.select", "translation.prefill", "file.export"}
var knownTeamCapabilities = append([]string{"project.create"}, knownProjectCapabilities...)
