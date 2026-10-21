package data_test

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"

	"poncis/backend/internal/biz"
	"poncis/backend/internal/biz/automation"
	"poncis/backend/internal/biz/editing"
	biziam "poncis/backend/internal/biz/iam"
	"poncis/backend/internal/biz/tasks"
	"poncis/backend/internal/data/postgres"
	automationdata "poncis/backend/internal/data/postgres/automation"
	editingdata "poncis/backend/internal/data/postgres/editing"
	"poncis/backend/internal/data/postgres/ent/membershiprequestdetail"
	"poncis/backend/internal/data/postgres/ent/projectdetail"
	"poncis/backend/internal/data/postgres/ent/roledetail"
	"poncis/backend/internal/data/postgres/ent/termbasedetail"
	iamdata "poncis/backend/internal/data/postgres/iam"
	tasksdata "poncis/backend/internal/data/postgres/tasks"
	redisdata "poncis/backend/internal/data/redis"
)

// seedWork inserts one project set and its mandatory unnamed term base in one transaction, so
// the deferred "exactly one term base" guard sees a complete work at commit.
func seedWork(t *testing.T, ctx context.Context, pool *pgxpool.Pool, setID, teamID int64, name, source, target string) {
	t.Helper()
	if err := postgres.InTx(ctx, pool, func(tx postgres.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO app.project_set(id,team_id,name,source_language,target_language) VALUES($1,$2,$3,$4,$5)`, setID, teamID, name, source, target); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `INSERT INTO app.term_base(id,project_set_id) VALUES($1,$2)`, fixtureID(), setID)
		return err
	}); err != nil {
		t.Fatal(err)
	}
}

var fixtureSequence atomic.Int64

func fixtureID() int64 { return 1<<54 + fixtureSequence.Add(1) }

// This test never connects to the configured development database. The separate DSN and
// database-name guard require an explicitly created disposable database.
func TestPostgresWorkflows(t *testing.T) {
	pool, ctx := openDatabase(t, "PONCIS_EDITING_TEST_DSN", "poncis_ddd_editing_test", 45*time.Second)
	exec := func(t *testing.T, sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	first, second, team, set, project, otherProject, pageID, source := fixtureID(), fixtureID(), fixtureID(), fixtureID(), fixtureID(), fixtureID(), fixtureID(), fixtureID()
	exec(t, `INSERT INTO usr(id,name,email,password_hash) VALUES($1,'first','first@example.invalid','synthetic'),($2,'second','second@example.invalid','synthetic')`, first, second)
	exec(t, `INSERT INTO team(id,name) VALUES($1,'test team')`, team)
	if err := postgres.InTx(ctx, pool, func(tx postgres.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO project_set(id,team_id,name,source_language,target_language) VALUES($1,$2,'test work','ja','zh-CN')`, set, team); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `INSERT INTO app.term_base(id,project_set_id) VALUES($1,$2)`, fixtureID(), set)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	exec(t, `INSERT INTO project(id,project_set_id,name) VALUES($1,$3,'test chapter'),($2,$3,'other chapter')`, project, otherProject, set)
	exec(t, `INSERT INTO page(id,project_id,name,display_name,kind) VALUES($1,$2,'page.jpg','page','image')`, pageID, project)
	exec(t, `INSERT INTO source(id,page_id,"order",raw) VALUES($1,$2,1,'原文')`, source, pageID)
	if err := postgres.Initialize(ctx, pool, postgres.Options{Schema: "app"}); err != nil {
		t.Fatalf("repeated initialization: %v", err)
	}
	var retained int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM source WHERE id=$1`, source).Scan(&retained); err != nil || retained != 1 {
		t.Fatal("repeated initialization changed existing data")
	}
	if err := postgres.Ready(ctx, pool, "app"); err != nil {
		t.Fatalf("initialized schema not ready: %v", err)
	}
	t.Run("view-nullability", func(t *testing.T) { verifyViewNullability(t, ctx, pool, first, second, team, set, project) })
	t.Run("atomic-save", func(t *testing.T) { verifyAtomicSavedPages(t, ctx, pool, first, set) })
	repo, err := editingdata.NewEditingRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	service, err := editing.NewService(repo)
	if err != nil {
		t.Fatal(err)
	}
	t.Run("append-only-translations", func(t *testing.T) {
		save := func(actor int64, content string) editing.Translation {
			t.Helper()
			value, err := saveTestTranslation(t, ctx, service, biz.Actor{ID: actor}, project, pageID, source, content)
			if err != nil {
				t.Fatal(err)
			}
			return value
		}
		created := save(first, "first text")
		if created.ID == 0 || created.CreatedAt == nil || created.CreatedBy == nil || *created.CreatedBy != first || created.ProjectID != project || created.CreatorName != "first" {
			t.Fatalf("database defaults or attribution missing: %+v", created)
		}
		// An unchanged text keeps the current record; a later change appends a new record.
		same := save(second, "first text")
		if same.ID != created.ID || same.Content != "first text" {
			t.Fatalf("identical save appended instead of keeping the current record: %+v", same)
		}
		changed := save(second, "changed text")
		if changed.ID == created.ID || changed.CreatedBy == nil || *changed.CreatedBy != second || changed.Content != "changed text" || changed.ProjectID != project {
			t.Fatalf("incorrect appended edit: %+v", changed)
		}
		cleared := save(second, "")
		if cleared.Content != "" || cleared.ID == changed.ID {
			t.Fatalf("clear rejected or reused a record: %+v", cleared)
		}
		records, err := service.Translations(ctx, source)
		if err != nil || len(records) != 3 || records[0].ID != cleared.ID || records[1].ID != changed.ID || records[2].ID != created.ID {
			t.Fatalf("saved records are not newest first: %+v %v", records, err)
		}
		counts := func() int {
			t.Helper()
			var rows int
			if err := pool.QueryRow(ctx, `SELECT count(*) FROM translation WHERE source_id=$1`, source).Scan(&rows); err != nil {
				t.Fatal(err)
			}
			return rows
		}
		if rows := counts(); rows != 3 {
			t.Fatalf("saved records = %d, want 3", rows)
		}
		var credited int
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM project_user_edit WHERE project_id=$1 AND user_id=ANY($2::bigint[])`, project, []int64{first, second}).Scan(&credited); err != nil || credited != 2 {
			t.Fatalf("recent editing attribution missing: %d, %v", credited, err)
		}
		management, err := iamdata.NewManagementRepository(pool)
		if err != nil {
			t.Fatal(err)
		}
		contributors, err := management.Contributors(ctx, project)
		if err != nil || len(contributors) != 2 || contributors[0].UserID != first || contributors[1].UserID != second || contributors[0].Membership != nil {
			t.Fatal("saved contributors disappeared without a membership or crossed projects", contributors, err)
		}
		if other, err := management.Contributors(ctx, otherProject); err != nil || len(other) != 0 {
			t.Fatal("another project inherited this project's contributors", other, err)
		}
		// The appended record, its attribution and its publish are one transaction: a rejected insert
		// leaves no record at all.
		exec(t, `CREATE FUNCTION app.test_reject_translation_write() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN IF NEW.content='__reject_write__' THEN RAISE EXCEPTION 'synthetic write failure' USING ERRCODE='23514'; END IF; RETURN NEW; END $$`)
		exec(t, `CREATE TRIGGER test_reject_translation BEFORE INSERT ON translation FOR EACH ROW EXECUTE FUNCTION app.test_reject_translation_write()`)
		_, err = saveTestTranslation(t, ctx, service, biz.Actor{ID: first}, project, pageID, source, "__reject_write__")
		if err == nil {
			t.Fatal("rejected save did not abort the transaction")
		}
		exec(t, `DROP TRIGGER test_reject_translation ON translation`)
		exec(t, `DROP FUNCTION app.test_reject_translation_write()`)
		var body string
		if err := pool.QueryRow(ctx, `SELECT content FROM translation WHERE id=$1`, created.ID).Scan(&body); err != nil {
			t.Fatal(err)
		}
		if body != "first text" {
			t.Fatal("a saved record was rewritten by the failed transaction")
		}
		if rows := counts(); rows != 3 {
			t.Fatal("failed transaction left a saved record")
		}
		// Two concurrent first writers append one record each, and the newest record stays current.
		concurrentSource := fixtureID()
		exec(t, `INSERT INTO source(id,page_id,"order",raw) VALUES($1,$2,2,'another original')`, concurrentSource, pageID)
		type saveResult struct {
			value editing.Translation
			err   error
		}
		parallelConfig := pool.Config()
		parallelConfig.MaxConns = 2
		parallelPool, err := pgxpool.NewWithConfig(ctx, parallelConfig)
		if err != nil {
			t.Fatal(err)
		}
		defer parallelPool.Close()
		parallelRepository, err := editingdata.NewEditingRepository(parallelPool)
		if err != nil {
			t.Fatal(err)
		}
		parallelService, err := editing.NewService(parallelRepository)
		if err != nil {
			t.Fatal(err)
		}
		startSaves := make(chan struct{})
		results := make(chan saveResult, 2)
		for _, byline := range []int64{first, second} {
			go func(actor int64) {
				<-startSaves
				result, err := parallelService.Save(ctx, biz.Actor{ID: actor}, editing.SaveCommand{
					ProjectID: project,
					Pages: []editing.PageEdits{{PageID: pageID, Entries: []editing.EntryEdits{{
						SourceID: concurrentSource, Translation: &editing.TranslationEdit{Content: strconv.FormatInt(actor, 10)},
					}}}},
				})
				var value editing.Translation
				if err == nil {
					value = result.Pages[0].Translations[0]
				}
				results <- saveResult{value, err}
			}(byline)
		}
		close(startSaves)
		for i := 0; i < 2; i++ {
			result := <-results
			if result.err != nil {
				t.Fatal(result.err)
			}
			if result.value.ID == 0 || result.value.CreatedBy == nil || result.value.Content != strconv.FormatInt(*result.value.CreatedBy, 10) {
				t.Fatalf("concurrent save lost its record or byline: %+v", result.value)
			}
		}
		var concurrentRows int
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM translation WHERE source_id=$1`, concurrentSource).Scan(&concurrentRows); err != nil {
			t.Fatal(err)
		}
		if concurrentRows != 2 {
			t.Fatal("concurrent saves did not append one record each")
		}
		concurrent, err := service.Translations(ctx, concurrentSource)
		if err != nil || len(concurrent) != 2 || concurrent[0].ID <= concurrent[1].ID || concurrent[0].CreatedBy == nil || concurrent[0].Content != strconv.FormatInt(*concurrent[0].CreatedBy, 10) {
			t.Fatalf("the newest saved record is not the current value: %+v %v", concurrent, err)
		}
	})
	t.Run("translation-and-proof", func(t *testing.T) { verifyOriginalEditing(t, ctx, pool, service, first, second, project) })
	t.Run("source-insertion-and-moving", func(t *testing.T) { verifySourceOrdering(t, ctx, pool, service, first, project, 0) })
	t.Run("page-commands", func(t *testing.T) { verifyPageCommands(t, ctx, pool, first, team) })
	t.Run("entry-grants-and-isolation", func(t *testing.T) {
		saved, err := saveTestTranslation(t, ctx, service, biz.Actor{ID: first}, project, pageID, source, "permission fixture")
		if err != nil {
			t.Fatal(err)
		}
		verifyAccessGrants(t, ctx, pool, first, second, team, set, project, source, saved.ID)
	})
	t.Run("accounts-and-sessions", func(t *testing.T) { verifyIdentitySessions(t, ctx, pool) })
	t.Run("shared-work-terminology", func(t *testing.T) { verifyTerminology(t, ctx, pool) })
	t.Run("terms-input-proof", func(t *testing.T) { verifyTermInputIndependentProof(t, ctx, pool) })
	t.Run("teams-and-default-roles", func(t *testing.T) { verifyTeams(t, ctx, pool, first) })
	t.Run("scoped-management-commands", func(t *testing.T) { verifyManagementCommands(t, ctx, pool, first, second) })
	t.Run("project-visibility-and-personal-recent", func(t *testing.T) { verifyProjectRead(t, ctx, pool, first, second) })
	t.Run("project-statistics", func(t *testing.T) { verifyProjectStatistics(t, ctx, pool, first) })
	t.Run("join-settings-and-request-inbox", func(t *testing.T) { verifyRequestRead(t, ctx, pool, first, second) })
	t.Run("invitation-and-application-lifecycle", func(t *testing.T) { verifyRequestCommands(t, ctx, pool) })
	t.Run("complete-project-writes", func(t *testing.T) { verifyProjectCommands(t, ctx, pool, first, team) })
	t.Run("complete-document-lifecycle", func(t *testing.T) { verifyDocuments(t, ctx, pool, first, otherProject) })
	t.Run("complete-delivery-lifecycle", func(t *testing.T) { verifyDelivery(t, ctx, pool, first, second, set) })
	t.Run("editing-history-retention", func(t *testing.T) { verifyEditingHistorySnapshotsAndRetention(t, ctx, pool) })
	t.Run("work-run-records", func(t *testing.T) { verifyWorkRunRecords(t, ctx, pool, first, set) })
	t.Run("work-run-controls", func(t *testing.T) {
		verifyWorkRunControls(t, ctx, pool, tasks.Access{Actor: biz.Actor{ID: first, Admin: true}, TeamID: team,
			Projects: map[int64]tasks.Permissions{project: {Read: true, Source: true, Translation: true, Prefill: true, Manage: true, Export: true}}}, project, pageID)
	})
	t.Run("work-run-visibility", func(t *testing.T) { verifyWorkRunVisibility(t, ctx, pool) })
	t.Run("work-run-target-existence", func(t *testing.T) { verifyWorkTargetExistence(t, ctx, pool) })
	t.Run("task-lifecycle-clock", func(t *testing.T) { verifyTaskLifecycleClock(t, ctx, pool, first, project) })
	t.Run("task-execution-lock-scope", func(t *testing.T) { verifyTaskExecutionLockScope(t, ctx, pool) })
	t.Run("terms-task-lifecycle", func(t *testing.T) { verifyTermTaskLifecycle(t, ctx, pool, first) })
	t.Run("terms-project-set-exclusive", func(t *testing.T) { verifyTermProjectSetExclusive(t, ctx, pool, first) })
	t.Run("terms-cancel-remaining-pages", func(t *testing.T) { verifyTermCancelRemaining(t, ctx, pool, first) })
	t.Run("terms-delete-queued-jobs", func(t *testing.T) { verifyTermDeleteQueuedJobs(t, ctx, pool, first) })
	t.Run("terms-redis-receipts", func(t *testing.T) { verifyTermRedisReceipts(t, ctx, pool, first) })
	t.Run("terms-retry-controls", func(t *testing.T) { verifyTermRetryControls(t, ctx, pool, first) })
	t.Run("page-read-snapshot", func(t *testing.T) { verifyPageReadSnapshot(t, ctx, pool, project) })
	t.Run("export-execution-capacity", func(t *testing.T) { verifyExportExecutionCapacity(t, ctx, pool) })
	t.Run("configured-connection-limit", func(t *testing.T) { verifyConfiguredConnectionLimit(t, ctx, pool) })
}

func verifyConfiguredConnectionLimit(t *testing.T, ctx context.Context, pool *pgxpool.Pool) {
	t.Helper()
	var maximum int32
	if err := pool.QueryRow(ctx, `SELECT setting::integer FROM pg_settings WHERE name='max_connections'`).Scan(&maximum); err != nil {
		t.Fatal(err)
	}
	connection := pool.Config().ConnConfig
	options := postgres.Options{Host: connection.Host, Port: connection.Port, Name: connection.Database,
		User: connection.User, Password: connection.Password, Schema: "app", SSLMode: "disable", MaxConnections: maximum}
	options.MaxConnections = maximum - 1
	if wrong, err := postgres.Open(ctx, options); err == nil {
		wrong.Close()
		t.Fatal("declared instance limit was silently accepted despite mismatch")
	} else if !strings.Contains(err.Error(), "PG_MAX_CONNECTIONS") {
		t.Fatal(err)
	}
	options.MaxConnections = maximum
	elastic, err := postgres.Open(ctx, options)
	if err != nil {
		t.Fatal(err)
	}
	defer elastic.Close()
	actual := elastic.Config()
	if actual.MaxConns != maximum || actual.MinConns != 0 || actual.MinIdleConns != 0 {
		t.Fatal("connection configuration was rewritten")
	}
	held := make([]*pgxpool.Conn, 0, 8)
	defer func() {
		for _, conn := range held {
			conn.Release()
		}
	}()
	for range 8 {
		conn, err := elastic.Acquire(ctx)
		if err != nil {
			t.Fatal(err)
		}
		held = append(held, conn)
	}
	if elastic.Stat().AcquiredConns() != 8 {
		t.Fatal("native pool did not grow on demand")
	}
}

func verifyAccessGrants(t *testing.T, ctx context.Context, pool *pgxpool.Pool, first int64, second int64, team int64, set int64, project int64, source int64, translation int64) {
	t.Helper()
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, query, args...); err != nil {
			t.Fatal(err)
		}
	}
	repository, err := iamdata.NewAccessRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	service, err := biziam.NewAccessService(repository)
	if err != nil {
		t.Fatal(err)
	}
	var pageID, termBaseID int64
	if err := pool.QueryRow(ctx, `SELECT page_id FROM app.source WHERE id=$1`, source).Scan(&pageID); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `SELECT id FROM app.term_base WHERE project_set_id=$1`, set).Scan(&termBaseID); err != nil {
		t.Fatal(err)
	}
	commentID, termID := fixtureID(), fixtureID()
	exec(`INSERT INTO app.comment(id,source_id,content) VALUES($1,$2,'ownership fixture')`, commentID, source)
	exec(`INSERT INTO app.term(id,term_base_id,source,target) VALUES($1,$2,'名前','姓名')`, termID, termBaseID)
	var failure *biz.Error
	for _, owner := range []struct {
		kind  biziam.ResourceKind
		id    int64
		scope biziam.Scope
	}{
		{biziam.ResourceSource, source, biziam.Scope{Kind: "project", ID: project}},
		{biziam.ResourceTranslation, translation, biziam.Scope{Kind: "project", ID: project}},
		{biziam.ResourceComment, commentID, biziam.Scope{Kind: "project", ID: project}},
		{biziam.ResourcePage, pageID, biziam.Scope{Kind: "project", ID: project}},
		{biziam.ResourceProject, project, biziam.Scope{Kind: "project", ID: project}},
		{biziam.ResourceProjectSet, set, biziam.Scope{Kind: "team", ID: team}},
		{biziam.ResourceTeam, team, biziam.Scope{Kind: "team", ID: team}},
		{biziam.ResourceTermBase, termBaseID, biziam.Scope{Kind: "team", ID: team}},
		{biziam.ResourceTerm, termID, biziam.Scope{Kind: "team", ID: team}},
	} {
		scope, err := service.Resolve(ctx, biziam.Resource{Kind: owner.kind, ID: owner.id})
		if err != nil || scope != owner.scope {
			t.Fatalf("%s ownership: %+v %v", owner.kind, scope, err)
		}
		if _, err := service.Resolve(ctx, biziam.Resource{Kind: owner.kind, ID: fixtureID()}); !errors.As(err, &failure) || failure.Code != biz.CodeNotFound {
			t.Fatal("unknown resource did not report not found", owner.kind, err)
		}
	}
	if _, err := service.Resolve(ctx, biziam.Resource{Kind: "unsupported", ID: source}); !errors.As(err, &failure) || failure.Code != biz.CodeInvalid {
		t.Fatal("unsupported resource kind was not rejected", err)
	}
	teamRole, teamMember := fixtureID(), fixtureID()
	exec(`INSERT INTO role(id,team_id,name,management_level) VALUES($1,$2,'project administrator',400)`, teamRole, team)
	for _, permission := range biziam.DefaultPermissions("team") {
		exec(`INSERT INTO role_permission(role_id,permission) VALUES($1,$2)`, teamRole, permission)
	}
	exec(`INSERT INTO membership(id,user_id,team_id,role_id) VALUES($1,$2,$3,$4)`, teamMember, first, team, teamRole)
	chapter := biziam.Scope{Kind: "project", ID: project}
	actor := biz.Actor{ID: first}
	permissions, level, err := service.Permissions(ctx, actor, chapter)
	if err != nil || level != 400 || len(permissions) != len(biziam.DefaultPermissions("project")) {
		t.Fatalf("inherited team project grant: %d %v", level, err)
	}
	if err := service.Authorize(ctx, actor, chapter, biziam.EditSource); err != nil {
		t.Fatal(err)
	}
	if err := service.Authorize(ctx, biz.Actor{ID: second}, chapter, biziam.EditSource); !errors.As(err, &failure) || failure.Code != biz.CodeForbidden {
		t.Fatal("another account inherited the grant")
	}
	exec(`UPDATE membership SET active=false WHERE id=$1`, teamMember)
	if err := service.Authorize(ctx, actor, chapter, biziam.EditSource); !errors.As(err, &failure) || failure.Code != biz.CodeForbidden {
		t.Fatal("revoked team grant remained cached")
	}
	exec(`UPDATE membership SET active=true WHERE id=$1`, teamMember)
	projectRole, projectMember := fixtureID(), fixtureID()
	exec(`INSERT INTO role(id,project_id,name,management_level) VALUES($1,$2,'translator',50)`, projectRole, project)
	exec(`INSERT INTO role_permission(role_id,permission) VALUES($1,$2)`, projectRole, biziam.EditTranslation)
	exec(`INSERT INTO membership(id,user_id,project_id,role_id,active) VALUES($1,$2,$3,$4,false)`, projectMember, first, project, projectRole)
	if err := service.Authorize(ctx, actor, chapter, biziam.EditSource); !errors.As(err, &failure) || failure.Code != biz.CodeForbidden {
		t.Fatal("inactive explicit role fell back to project administration")
	}
	if err := service.Authorize(ctx, actor, chapter, biziam.ReadPage); !errors.As(err, &failure) || failure.Code != biz.CodeForbidden {
		t.Fatal("inactive explicit role retained team page visibility")
	}
	exec(`UPDATE membership SET active=true WHERE id=$1`, projectMember)
	if err := service.Authorize(ctx, actor, chapter, biziam.EditTranslation); err != nil {
		t.Fatal(err)
	}
	if err := service.Authorize(ctx, actor, chapter, biziam.EditSource); !errors.As(err, &failure) || failure.Code != biz.CodeForbidden {
		t.Fatal("explicit translator role gained source editing")
	}
	exec(`UPDATE membership SET active=false WHERE id=$1`, teamMember)
	if err := service.Authorize(ctx, actor, chapter, biziam.EditTranslation); !errors.As(err, &failure) || failure.Code != biz.CodeForbidden {
		t.Fatal("revoked team retained active project override")
	}
	exec(`UPDATE membership SET active=true WHERE id=$1`, teamMember)
	foreignTeam, foreignSet, foreignProject := fixtureID(), fixtureID(), fixtureID()
	exec(`INSERT INTO team(id,name) VALUES($1,'foreign team')`, foreignTeam)
	if err := postgres.InTx(ctx, pool, func(tx postgres.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO project_set(id,team_id,name,source_language,target_language) VALUES($1,$2,'foreign work','ja','zh-CN')`, foreignSet, foreignTeam); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `INSERT INTO app.term_base(id,project_set_id) VALUES($1,$2)`, fixtureID(), foreignSet)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	exec(`INSERT INTO project(id,project_set_id,name) VALUES($1,$2,'foreign chapter')`, foreignProject, foreignSet)
	if err := service.Authorize(ctx, actor, biziam.Scope{Kind: "project", ID: foreignProject}, biziam.ReadPage); !errors.As(err, &failure) || failure.Code != biz.CodeForbidden {
		t.Fatal("team grant leaked to another team")
	}
}

func verifyViewNullability(t *testing.T, ctx context.Context, pool *pgxpool.Pool, first int64, second int64, team int64, set int64, project int64) {
	t.Helper()
	client := postgres.ORM(pool)
	chapter, err := client.ProjectDetail.Query().Where(projectdetail.IDEQ(project)).Only(ctx)
	if err != nil || chapter.Name != "test chapter" || chapter.TeamID != team || chapter.ProjectSetID != set || chapter.SourceLanguage != "ja" || chapter.CreatedAt == 0 {
		t.Fatalf("project view required/optional mapping: %+v %v", chapter, err)
	}
	base, err := client.TermBaseDetail.Query().Where(termbasedetail.ProjectSetIDEQ(set)).Only(ctx)
	if err != nil || base.ProjectSetID != set || base.SourceLanguage != "ja" || base.TargetLanguage != "zh-CN" || base.Version != 1 {
		t.Fatalf("term base view mapping: %+v %v", base, err)
	}
	role, request := fixtureID(), fixtureID()
	if _, err := pool.Exec(ctx, `INSERT INTO role(id,team_id,name,management_level) VALUES($1,$2,'reader',100)`, role, team); err != nil {
		t.Fatal(err)
	}
	grant, err := client.RoleDetail.Query().Where(roledetail.IDEQ(role)).Only(ctx)
	if err != nil || grant.Scope != "team" || grant.Name != "reader" || grant.ManagementLevel != 100 || grant.Version != 1 || len(grant.Permissions) != 0 || grant.ProjectID != nil || grant.TemplateCode != nil {
		t.Fatalf("role view mapping: %+v %v", grant, err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO membership_request(id,kind,team_id,user_id,created_by,expires_at,status,decided_at) VALUES($1,'invitation',$2,$3,$4,app.now_ms()+3600000,'rejected',app.now_ms())`, request, team, second, first); err != nil {
		t.Fatal(err)
	}
	invitation, err := client.MembershipRequestDetail.Query().Where(membershiprequestdetail.IDEQ(request)).Only(ctx)
	if err != nil || invitation.Kind != "invitation" || invitation.UserID != second || invitation.CreatedBy != first || invitation.ScopeName != "test team" || invitation.UserName != "second" || invitation.CreatorName != "first" || invitation.RoleID != nil || invitation.RoleName != nil || invitation.DecidedAt == nil {
		t.Fatalf("join view required/optional mapping: %+v %v", invitation, err)
	}
}

func verifyOriginalEditing(t *testing.T, ctx context.Context, pool *pgxpool.Pool, service *editing.Service, first int64, second int64, project int64) {
	t.Helper()
	pageID := fixtureID()
	if _, err := pool.Exec(ctx, `INSERT INTO page(id,project_id,name,display_name,kind) VALUES($1,$2,'proof.txt','proof','text')`, pageID, project); err != nil {
		t.Fatal(err)
	}
	documents, err := editing.NewService(mustEditingRepository(t, pool))
	if err != nil {
		t.Fatal(err)
	}
	actor := biz.Actor{ID: second}
	original, err := documents.AddSource(ctx, actor, editing.SourceDraft{PageID: pageID, Source: editing.Source{Raw: "原文", Order: 1}})
	if err != nil {
		t.Fatal(err)
	}
	translated, err := saveTestTranslation(t, ctx, service, biz.Actor{ID: first}, project, pageID, original.ID, "translated")
	if err != nil {
		t.Fatal(err)
	}
	proof, err := saveTestProof(t, ctx, service, actor, project, pageID, original.ID, "proofed")
	if err != nil || proof.Content != "proofed" || proof.CreatedBy == nil || *proof.CreatedBy != second {
		t.Fatal("proof save", proof, err)
	}
	proofs, err := service.Proofs(ctx, original.ID)
	if err != nil || len(proofs) != 1 || proofs[0].ID != proof.ID {
		t.Fatal("proof read", proofs, err)
	}
	translations, err := service.Translations(ctx, original.ID)
	stored, found := savedTranslationByID(translations, translated.ID)
	if err != nil || !found || stored.Content != "translated" {
		t.Fatal("proof save overwrote translation", stored, err)
	}
	body := "new original"
	changed, err := saveTestSource(t, ctx, service, actor, project, pageID, original.ID, editing.SourcePatch{Raw: &body})
	if err != nil || changed.Raw != body {
		t.Fatal("raw edit", changed, err)
	}
	still, found := savedProofByID(proofs, proof.ID)
	if !found || still.Content != "proofed" {
		t.Fatal("raw edit changed independent proof", still)
	}
}

func mustEditingRepository(t *testing.T, pool *pgxpool.Pool) *editingdata.EditingRepository {
	t.Helper()
	repo, err := editingdata.NewEditingRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	return repo
}

// savedTranslationByID and savedProofByID pick one record from the retained list, matching the
// list reads that replaced the removed single-record repository reads.
func savedTranslationByID(values []editing.Translation, id int64) (editing.Translation, bool) {
	for _, value := range values {
		if value.ID == id {
			return value, true
		}
	}
	return editing.Translation{}, false
}

func savedProofByID(values []editing.Proof, id int64) (editing.Proof, bool) {
	for _, value := range values {
		if value.ID == id {
			return value, true
		}
	}
	return editing.Proof{}, false
}

// saveTestEntry runs one entry through the unified editing save command, so tests keep exercising
// the same production path that replaced the removed single-record write facades.
func saveTestEntry(t *testing.T, ctx context.Context, service *editing.Service, actor biz.Actor, projectID, pageID int64, entry editing.EntryEdits) (editing.SavedPage, error) {
	t.Helper()
	result, err := service.Save(ctx, actor, editing.SaveCommand{
		ProjectID: projectID,
		Pages:     []editing.PageEdits{{PageID: pageID, Entries: []editing.EntryEdits{entry}}},
	})
	if err != nil {
		return editing.SavedPage{}, err
	}
	if len(result.Pages) != 1 {
		t.Fatalf("save returned %d pages", len(result.Pages))
	}
	return result.Pages[0], nil
}

func saveTestTranslation(t *testing.T, ctx context.Context, service *editing.Service, actor biz.Actor, projectID, pageID, sourceID int64, content string) (editing.Translation, error) {
	t.Helper()
	saved, err := saveTestEntry(t, ctx, service, actor, projectID, pageID, editing.EntryEdits{
		SourceID: sourceID, Translation: &editing.TranslationEdit{Content: content},
	})
	if err != nil {
		return editing.Translation{}, err
	}
	return saved.Translations[0], nil
}

func saveTestProof(t *testing.T, ctx context.Context, service *editing.Service, actor biz.Actor, projectID, pageID, sourceID int64, content string) (editing.Proof, error) {
	t.Helper()
	saved, err := saveTestEntry(t, ctx, service, actor, projectID, pageID, editing.EntryEdits{
		SourceID: sourceID, Proof: &editing.ProofEdit{Content: content},
	})
	if err != nil {
		return editing.Proof{}, err
	}
	return saved.Proofs[0], nil
}

func saveTestSource(t *testing.T, ctx context.Context, service *editing.Service, actor biz.Actor, projectID, pageID, sourceID int64, patch editing.SourcePatch) (editing.Source, error) {
	t.Helper()
	saved, err := saveTestEntry(t, ctx, service, actor, projectID, pageID, editing.EntryEdits{SourceID: sourceID, Source: &patch})
	if err != nil {
		return editing.Source{}, err
	}
	for _, value := range saved.Sources {
		if value.ID == sourceID {
			return value, nil
		}
	}
	t.Fatalf("saved page does not contain source %d", sourceID)
	return editing.Source{}, nil
}

func termFixture(t *testing.T, ctx context.Context, pool *pgxpool.Pool, actorID int64) (int64, int64, int64, *river.Client[pgx.Tx], *pgxpool.Pool) {
	t.Helper()
	set, team, project := fixtureID(), fixtureID(), fixtureID()
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, q, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO app.team(id,name) VALUES($1,'term team')`, team)
	if err := postgres.InTx(ctx, pool, func(tx postgres.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO app.project_set(id,team_id,name,source_language,target_language) VALUES($1,$2,'term work','ja','zh-CN')`, set, team); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `INSERT INTO app.term_base(id,project_set_id) VALUES($1,$2)`, fixtureID(), set)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	exec(`INSERT INTO app.project(id,project_set_id,name) VALUES($1,$2,'term chapter')`, project, set)
	queue, err := river.NewClient(riverpgxv5.New(pool), &river.Config{Schema: "app"})
	if err != nil {
		t.Fatal(err)
	}
	cfg := pool.Config().Copy()
	if cfg.MaxConns < 4 {
		cfg.MaxConns = 4
	}
	termPool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	return set, team, project, queue, termPool
}

func termGroup(t *testing.T, ctx context.Context, pool *pgxpool.Pool, actorID, set, project int64, statuses ...string) int64 {
	t.Helper()
	var groupID int64
	err := postgres.InTx(ctx, pool, func(tx postgres.Tx) error {
		drafts := make([]tasks.Draft, len(statuses))
		for i := range drafts {
			drafts[i] = tasks.Draft{ProjectID: project}
		}
		var receipts []tasks.Metadata
		var err error
		groupID, receipts, err = tasksdata.Admit(ctx, tx, tasks.Admission{Kind: "terms", Scope: "project_set", ProjectSetID: set, ActorID: actorID, Drafts: drafts})
		if err != nil {
			return err
		}
		for i, receipt := range receipts {
			if statuses[i] == tasks.StatusQueued {
				continue
			}
			if statuses[i] == tasks.StatusRunning {
				_, _, err = tasksdata.ClaimMetadata(ctx, tx, receipt.ID)
			} else {
				_, err = tasksdata.FinishMetadata(ctx, tx, receipt.ID, statuses[i], 0)
			}
			if err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return groupID
}

func verifyTermTaskLifecycle(t *testing.T, ctx context.Context, pool *pgxpool.Pool, actorID int64) {
	t.Helper()
	set, _, project, queue, termPool := termFixture(t, ctx, pool, actorID)
	t.Cleanup(termPool.Close)
	groupID := termGroup(t, ctx, pool, actorID, set, project, "queued")
	repo, err := automationdata.NewTermTaskRepository(termPool, queue, termResultFixture(t))
	if err != nil {
		t.Fatal(err)
	}
	err = repo.Within(ctx, func(w automation.TermTaskWriter) error {
		group, err := w.LockGroup(ctx, groupID)
		if err != nil || group.ProjectSetID != set {
			t.Fatalf("term group read %+v %v", group, err)
		}
		if err = w.QueueTermGroup(ctx, groupID); err != nil {
			return err
		}
		_, tasksInGroup, err := repo.Group(ctx, groupID)
		if err != nil || len(tasksInGroup) != 1 {
			t.Fatalf("term group children %v %v", tasksInGroup, err)
		}
		task, err := w.LockTermTask(ctx, tasksInGroup[0].ID)
		if err != nil {
			return err
		}
		claimed, err := w.ClaimTermTask(ctx, task)
		if err != nil || claimed.Status != "running" {
			t.Fatalf("claim %+v %v", claimed, err)
		}
		result := &automation.TermExtractionResult{BaseID: 1}
		if changed, err := w.FinishTermTask(ctx, claimed, result, ""); err != nil || !changed {
			if err == nil {
				t.Fatal("running term task did not change")
			}
			return err
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, tasksInGroup, err := repo.Group(ctx, groupID); err != nil || len(tasksInGroup) != 1 || tasksInGroup[0].Status != "succeeded" || tasksInGroup[0].Result == nil {
		t.Fatalf("term lifecycle did not finish: %+v %v", tasksInGroup, err)
	}
	var pending int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM app.task WHERE run_id=$1 AND status IN ('queued','running')`, groupID).Scan(&pending); err != nil || pending != 0 {
		t.Fatalf("term group left active tasks after finish: %d %v", pending, err)
	}
}

func verifyTermProjectSetExclusive(t *testing.T, ctx context.Context, pool *pgxpool.Pool, actorID int64) {
	t.Helper()
	set, _, project, queue, termPool := termFixture(t, ctx, pool, actorID)
	emptyGroup := func() int64 {
		t.Helper()
		var id int64
		if err := postgres.InTx(ctx, pool, func(tx postgres.Tx) error {
			var err error
			id, _, err = tasksdata.Admit(ctx, tx, tasks.Admission{Kind: "terms", Scope: "project_set", ProjectSetID: set, ActorID: actorID,
				Drafts: []tasks.Draft{{ProjectID: project, SkipReason: biz.ReasonNoSavedOriginalText}}})
			return err
		}); err != nil {
			t.Fatal(err)
		}
		return id
	}
	first, second := emptyGroup(), emptyGroup()
	repo, err := automationdata.NewTermTaskRepository(termPool, queue, termResultFixture(t))
	if err != nil {
		t.Fatal(err)
	}
	var nested error
	err = repo.Execution(ctx, first, func(inner automation.TermTaskRepository) error {
		nested = repo.Execution(ctx, second, func(automation.TermTaskRepository) error { return nil })
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if nested != automation.ErrTermTaskYield {
		t.Fatalf("same project set acquired twice: %v", nested)
	}
}

func verifyTermCancelRemaining(t *testing.T, ctx context.Context, pool *pgxpool.Pool, actorID int64) {
	t.Helper()
	set, team, project, _, _ := termFixture(t, ctx, pool, actorID)
	groupID := termGroup(t, ctx, pool, actorID, set, project, "queued", "running", "succeeded")
	repo, err := tasksdata.NewTaskRepository(pool, nil, taskFactory)
	if err != nil {
		t.Fatal(err)
	}
	access := tasks.Access{Actor: biz.Actor{ID: actorID}, TeamID: team,
		Projects: map[int64]tasks.Permissions{project: {Read: true, Manage: true}}}
	if err = repo.CancelGroup(ctx, access, groupID); err != nil {
		t.Fatal(err)
	}
	var queued, running, succeeded int
	if err = pool.QueryRow(ctx, `SELECT count(*) FILTER(WHERE status='queued'),count(*) FILTER(WHERE status='running'),count(*) FILTER(WHERE status='succeeded')
 FROM app.task WHERE run_id=$1`, groupID).Scan(&queued, &running, &succeeded); err != nil {
		t.Fatal(err)
	}
	if queued != 0 || running != 0 || succeeded != 1 {
		t.Fatalf("cancel left unfinished pages: %d/%d/%d", queued, running, succeeded)
	}
	var cancelled bool
	if err = pool.QueryRow(ctx, `SELECT cancelled FROM app.work_run WHERE id=$1`, groupID).Scan(&cancelled); err != nil || !cancelled {
		t.Fatalf("term group cancel state %v %v", cancelled, err)
	}
}

func verifyTermDeleteQueuedJobs(t *testing.T, ctx context.Context, pool *pgxpool.Pool, actorID int64) {
	t.Helper()
	set, team, project, queue, termPool := termFixture(t, ctx, pool, actorID)
	defer termPool.Close()
	groupID := termGroup(t, ctx, pool, actorID, set, project, "queued")
	termRepo, err := automationdata.NewTermTaskRepository(termPool, queue, termResultFixture(t))
	if err != nil {
		t.Fatal(err)
	}
	if err = termRepo.Within(ctx, func(w automation.TermTaskWriter) error {
		return w.QueueTermGroup(ctx, groupID)
	}); err != nil {
		t.Fatal(err)
	}
	repo, err := tasksdata.NewTaskRepository(pool, nil, taskFactory)
	if err != nil {
		t.Fatal(err)
	}
	var admitted int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM app.river_job WHERE kind='term_tasks' AND (args->>'group_id')::bigint=$1`, groupID).Scan(&admitted); err != nil || admitted != 1 {
		t.Fatal("missing actual queued term job", admitted, err)
	}
	access := tasks.Access{Actor: biz.Actor{ID: actorID}, TeamID: team,
		Projects: map[int64]tasks.Permissions{project: {Read: true, Manage: true}}}
	if err = repo.DeleteGroup(ctx, access, groupID); err != nil {
		t.Fatal(err)
	}
	var groups, tasksLeft, jobs int
	if err = pool.QueryRow(ctx, `SELECT
 (SELECT count(*) FROM app.work_run WHERE id=$1),
 (SELECT count(*) FROM app.task WHERE run_id=$1),
 (SELECT count(*) FROM app.river_job WHERE kind='term_tasks' AND (args->>'group_id')::bigint=$1)`,
		groupID).Scan(&groups, &tasksLeft, &jobs); err != nil {
		t.Fatal(err)
	}
	if groups != 0 || tasksLeft != 0 || jobs != 0 {
		t.Fatalf("term group delete left rows/jobs: %d/%d/%d", groups, tasksLeft, jobs)
	}
}

func verifyTermRetryControls(t *testing.T, ctx context.Context, pool *pgxpool.Pool, actorID int64) {
	t.Helper()
	set, team, project, _, termPool := termFixture(t, ctx, pool, actorID)
	defer termPool.Close()
	group := termGroup(t, ctx, pool, actorID, set, project, "failed", "running")
	repo, _ := tasksdata.NewTaskRepository(pool, nil, taskFactory)
	access := tasks.Access{Actor: biz.Actor{ID: actorID}, TeamID: team, Projects: map[int64]tasks.Permissions{project: {Read: true, Manage: true}}}
	detail, err := repo.Detail(ctx, access, group, tasks.Filter{})
	if err != nil || detail.Group.CanRetry {
		t.Fatal("active terminology group offered retry", detail, err)
	}
	for _, item := range detail.Items {
		if item.CanRetry {
			t.Fatal("active terminology child offered retry", item)
		}
	}
	if _, err = pool.Exec(ctx, `UPDATE app.task SET status='succeeded',finished_at=app.now_ms() WHERE run_id=$1 AND status='running'`, group); err != nil {
		t.Fatal(err)
	}
	detail, err = repo.Detail(ctx, access, group, tasks.Filter{})
	if err != nil || !detail.Group.CanRetry {
		t.Fatal("finished terminology group lost retry", detail, err)
	}
	found := false
	for _, item := range detail.Items {
		if item.Status == "failed" {
			found = item.CanRetry
		}
	}
	if !found {
		t.Fatal("failed child lost retry after group finished")
	}
}

func termResultFixture(t *testing.T) *redisdata.TaskResults[automation.TermTask] {
	t.Helper()
	value, err := redisdata.NewTermResults(resultTestStore(t), 10*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	return value
}
