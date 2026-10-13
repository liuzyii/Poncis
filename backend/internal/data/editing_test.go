package data

import (
	"context"
	"errors"
	"os"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"poncis/backend/internal/biz"
	"poncis/backend/internal/biz/editing"
	biziam "poncis/backend/internal/biz/iam"
	"poncis/backend/internal/data/ent/membershiprequestdetail"
	"poncis/backend/internal/data/ent/projectdetail"
	"poncis/backend/internal/data/ent/roledetail"
	"poncis/backend/internal/data/ent/targetdetail"
	"poncis/backend/internal/data/ent/termbasedetail"
	"poncis/backend/internal/data/postgres"
)

var fixtureSequence atomic.Int64

func fixtureID() int64 { return 1<<54 + fixtureSequence.Add(1) }

// This test never connects to the configured development database. The separate DSN and
// database-name guard require an explicitly created disposable database.
func TestSharedTranslationPostgresAtomicity(t *testing.T) {
	dsn := os.Getenv("PONCIS_EDITING_TEST_DSN")
	if dsn == "" {
		t.Skip("requires a disposable PONCIS_EDITING_TEST_DSN")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatal("invalid disposable database configuration")
	}
	if cfg.ConnConfig.Database != "poncis_ddd_editing_test" {
		t.Fatal("refusing to use a non-disposable database")
	}
	cfg.ConnConfig.RuntimeParams["search_path"] = "app,public"
	cfg.MaxConns = 1
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	var tables int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM pg_tables WHERE schemaname='app'`).Scan(&tables); err != nil {
		t.Fatal(err)
	}
	if tables != 0 {
		t.Fatal("requires a fresh disposable app schema")
	}
	if _, err = pool.Exec(ctx, `CREATE SCHEMA IF NOT EXISTS app`); err != nil {
		t.Fatal(err)
	}
	if err := postgres.Initialize(ctx, pool, postgres.Options{Schema: "app"}); err != nil {
		t.Fatalf("initialize Poncis and River with one pooled connection: %v", err)
	}
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	first, second, team, set, project, otherProject, file, version, source := fixtureID(), fixtureID(), fixtureID(), fixtureID(), fixtureID(), fixtureID(), fixtureID(), fixtureID(), fixtureID()
	exec(`INSERT INTO users(id,name,email,password_hash) VALUES($1,'first','first@example.invalid','synthetic'),($2,'second','second@example.invalid','synthetic')`, first, second)
	exec(`INSERT INTO teams(id,name) VALUES($1,'test team')`, team)
	exec(`INSERT INTO project_sets(id,team_id,name,source_language,target_language) VALUES($1,$2,'test work','ja','zh-CN')`, set, team)
	exec(`INSERT INTO projects(id,project_set_id,name) VALUES($1,$3,'test chapter'),($2,$3,'other chapter')`, project, otherProject, set)
	var target, otherTarget int64
	if err := pool.QueryRow(ctx, `SELECT id FROM targets WHERE project_id=$1`, project).Scan(&target); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `SELECT id FROM targets WHERE project_id=$1`, otherProject).Scan(&otherTarget); err != nil {
		t.Fatal(err)
	}
	exec(`INSERT INTO files(id,project_id,name,display_name,kind) VALUES($1,$2,'page.jpg','page','image')`, file, project)
	exec(`INSERT INTO file_versions(id,file_id,project_id,version_no) VALUES($1,$2,$3,1)`, version, file, project)
	exec(`UPDATE files SET active_version_id=$1 WHERE id=$2`, version, file)
	exec(`INSERT INTO sources(id,file_version_id,project_id,content) VALUES($1,$2,$3,'原文')`, source, version, project)
	if err := postgres.Initialize(ctx, pool, postgres.Options{Schema: "app"}); err != nil {
		t.Fatalf("repeated initialization: %v", err)
	}
	var retained int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM sources WHERE id=$1`, source).Scan(&retained); err != nil || retained != 1 {
		t.Fatal("repeated initialization changed existing data")
	}
	if err := postgres.Ready(ctx, pool, "app"); err != nil {
		t.Fatalf("initialized schema not ready: %v", err)
	}
	t.Run("view-nullability", func(t *testing.T) { verifyViewNullability(t, ctx, pool, first, second, team, set, project, target) })
	repo, err := NewEditingRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	service, err := editing.NewService(repo)
	if err != nil {
		t.Fatal(err)
	}
	save := func(actor int64, content string) editing.Translation {
		t.Helper()
		value, err := service.SaveTranslation(ctx, biz.Actor{ID: actor}, editing.SaveTranslationCommand{SourceID: source, TargetID: target, Content: content})
		if err != nil {
			t.Fatal(err)
		}
		return value
	}
	created := save(first, "first text")
	if created.ID == 0 || created.Version != 1 || created.CreatedAt == nil || created.UpdatedAt == nil {
		t.Fatalf("database defaults missing: %+v", created)
	}
	exec(`UPDATE translations SET selected=true,selector_id=$2,selected_at=now() WHERE id=$1`, created.ID, first)
	same := save(second, "first text")
	if same.ID != created.ID || same.Version != 2 || !same.Selected || same.SelectorID == nil {
		t.Fatalf("identical save lost current identity/proofreading: %+v", same)
	}
	changed, err := service.EditTranslation(ctx, biz.Actor{ID: second}, editing.EditTranslationCommand{ID: created.ID, Content: "changed text"})
	if err != nil {
		t.Fatal(err)
	}
	if changed.Version != 3 || changed.Selected || changed.SelectorID != nil || changed.ContributorID != first || changed.UpdatedBy == nil || *changed.UpdatedBy != second {
		t.Fatalf("incorrect shared edit: %+v", changed)
	}
	exec(`UPDATE translations SET selected=true,selector_id=$2,selected_at=now() WHERE id=$1`, created.ID, first)
	exec(`UPDATE sources SET text_version=text_version+1 WHERE id=$1`, source)
	newOriginal := save(second, "changed text")
	if newOriginal.Selected || newOriginal.SourceTextVersion != 2 || newOriginal.Version != 4 {
		t.Fatalf("changed original kept stale proofreading: %+v", newOriginal)
	}
	cleared := save(second, "")
	if cleared.Content != "" || cleared.Version != 5 {
		t.Fatalf("clear rejected or became another row: %+v", cleared)
	}
	counts := func() (int, int, int) {
		t.Helper()
		var current, history, notifications int
		if err := pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM translations WHERE source_id=$1),(SELECT count(*) FROM translation_history WHERE translation_id=$2),(SELECT count(*) FROM outbox WHERE object_id=$2)`, source, created.ID).Scan(&current, &history, &notifications); err != nil {
			t.Fatal(err)
		}
		return current, history, notifications
	}
	if current, history, notifications := counts(); current != 1 || history != 5 || notifications != 5 {
		t.Fatalf("current/history/outbox = %d/%d/%d", current, history, notifications)
	}
	var credited int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM project_user_edits WHERE project_id=$1 AND user_id=ANY($2::bigint[])`, project, []int64{first, second}).Scan(&credited); err != nil || credited != 2 {
		t.Fatalf("recent editing attribution missing: %d, %v", credited, err)
	}
	_, err = service.SaveTranslation(ctx, biz.Actor{ID: second}, editing.SaveTranslationCommand{SourceID: source, TargetID: otherTarget, Content: "foreign target"})
	var failure *biz.Error
	if !errors.As(err, &failure) || failure.Code != biz.CodeInvalid {
		t.Fatalf("foreign target accepted or misclassified: %v", err)
	}
	exec(`CREATE FUNCTION app.test_reject_translation_history() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN IF NEW.content='__reject_history__' THEN RAISE EXCEPTION 'synthetic history failure' USING ERRCODE='23514'; END IF; RETURN NEW; END $$`)
	exec(`CREATE TRIGGER test_reject_history BEFORE INSERT ON translation_history FOR EACH ROW EXECUTE FUNCTION app.test_reject_translation_history()`)
	_, err = service.EditTranslation(ctx, biz.Actor{ID: first}, editing.EditTranslationCommand{ID: created.ID, Content: "__reject_history__"})
	if err == nil {
		t.Fatal("history failure did not abort the transaction")
	}
	var body string
	var revision int64
	if err := pool.QueryRow(ctx, `SELECT content,version FROM translations WHERE id=$1`, created.ID).Scan(&body, &revision); err != nil {
		t.Fatal(err)
	}
	if body != "" || revision != 5 {
		t.Fatal("current text leaked from a failed transaction")
	}
	if current, history, notifications := counts(); current != 1 || history != 5 || notifications != 5 {
		t.Fatal("failed transaction left history or notifications")
	}
	// Two first writers must create one shared row rather than competing contributor rows.
	concurrentSource := fixtureID()
	exec(`INSERT INTO sources(id,file_version_id,project_id,content) VALUES($1,$2,$3,'another original')`, concurrentSource, version, project)
	type saveResult struct {
		value editing.Translation
		err   error
	}
	parallelConfig := cfg.Copy()
	parallelConfig.MaxConns = 2
	parallelPool, err := pgxpool.NewWithConfig(ctx, parallelConfig)
	if err != nil {
		t.Fatal(err)
	}
	defer parallelPool.Close()
	parallelRepository, err := NewEditingRepository(parallelPool)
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
			value, err := parallelService.SaveTranslation(ctx, biz.Actor{ID: actor}, editing.SaveTranslationCommand{SourceID: concurrentSource, TargetID: target, Content: strconv.FormatInt(actor, 10)})
			results <- saveResult{value, err}
		}(byline)
	}
	close(startSaves)
	var last editing.Translation
	for i := 0; i < 2; i++ {
		result := <-results
		if result.err != nil {
			t.Fatal(result.err)
		}
		if result.value.Version > last.Version {
			last = result.value
		}
	}
	var concurrentRows int
	if err := pool.QueryRow(ctx, `SELECT count(*),max(content) FROM translations WHERE source_id=$1`, concurrentSource).Scan(&concurrentRows, &body); err != nil {
		t.Fatal(err)
	}
	if concurrentRows != 1 || last.Version != 2 || body != last.Content {
		t.Fatal("concurrent saves did not retain exactly the last shared current text")
	}
	t.Run("original-proofreading-and-restore", func(t *testing.T) { verifyOriginalEditing(t, ctx, pool, service, first, second, project, target) })
	t.Run("source-insertion-and-moving", func(t *testing.T) { verifySourceOrdering(t, ctx, pool, service, first, project, target) })
	t.Run("entry-grants-and-isolation", func(t *testing.T) {
		verifyAccessGrants(t, ctx, pool, first, second, team, set, project, source, created.ID)
	})
	exec(`UPDATE files SET active_version_id=NULL WHERE id=$1`, file)
	t.Run("accounts-and-sessions", func(t *testing.T) { verifyIdentitySessions(t, ctx, pool) })
	t.Run("shared-work-terminology", func(t *testing.T) { verifyTerminology(t, ctx, pool) })
	t.Run("teams-and-default-roles", func(t *testing.T) { verifyTeams(t, ctx, pool, first) })
	t.Run("scoped-management-commands", func(t *testing.T) { verifyManagementCommands(t, ctx, pool, first, second) })
	t.Run("project-visibility-and-personal-recent", func(t *testing.T) { verifyProjectRead(t, ctx, pool, first, second) })
	t.Run("project-statistics", func(t *testing.T) { verifyProjectStatistics(t, ctx, pool, first) })
	t.Run("join-settings-and-request-inbox", func(t *testing.T) { verifyRequestRead(t, ctx, pool, first, second) })
	t.Run("invitation-and-application-lifecycle", func(t *testing.T) { verifyRequestCommands(t, ctx, pool) })
	t.Run("complete-project-writes", func(t *testing.T) { verifyProjectCommands(t, ctx, pool, first, team) })
	t.Run("complete-document-lifecycle", func(t *testing.T) { verifyDocuments(t, ctx, pool, first, otherProject, otherTarget) })
	t.Run("complete-delivery-lifecycle", func(t *testing.T) { verifyDelivery(t, ctx, pool, first, second, set) })
	t.Run("upload-and-export-admission", func(t *testing.T) { verifyUploadExportAdmission(t, ctx, pool, first, second, set) })
	t.Run("editing-history-retention", func(t *testing.T) { verifyEditingHistorySnapshotsAndRetention(t, ctx, pool) })
	_, err = service.SaveTranslation(ctx, biz.Actor{ID: first}, editing.SaveTranslationCommand{SourceID: source, TargetID: target, Content: "historical page"})
	if !errors.As(err, &failure) || failure.Code != biz.CodeConflict {
		t.Fatalf("historical page writable: %v", err)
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
	repository, err := NewAccessRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	service, err := biziam.NewAccessService(repository)
	if err != nil {
		t.Fatal(err)
	}
	for _, resource := range []biziam.Resource{{Kind: biziam.ResourceSource, ID: source}, {Kind: biziam.ResourceTranslation, ID: translation}} {
		scope, err := service.Resolve(ctx, resource)
		if err != nil || scope != (biziam.Scope{Kind: "project", ID: project}) {
			t.Fatalf("resource ownership: %+v %v", scope, err)
		}
	}
	scope, err := service.Resolve(ctx, biziam.Resource{Kind: biziam.ResourceProjectSet, ID: set})
	if err != nil || scope != (biziam.Scope{Kind: "team", ID: team}) {
		t.Fatalf("work ownership: %+v %v", scope, err)
	}
	var failure *biz.Error
	if _, err := service.Resolve(ctx, biziam.Resource{Kind: biziam.ResourceSource, ID: fixtureID()}); !errors.As(err, &failure) || failure.Code != biz.CodeNotFound {
		t.Fatal("unknown resource did not report not found")
	}
	teamRole, teamMember := fixtureID(), fixtureID()
	exec(`INSERT INTO roles(id,scope,team_id,name,management_level) VALUES($1,'team',$2,'project administrator',400)`, teamRole, team)
	for _, permission := range biziam.DefaultPermissions("team") {
		exec(`INSERT INTO role_permissions(role_id,permission) VALUES($1,$2)`, teamRole, permission)
	}
	exec(`INSERT INTO memberships(id,user_id,team_id,role_id) VALUES($1,$2,$3,$4)`, teamMember, first, team, teamRole)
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
	exec(`UPDATE memberships SET active=false WHERE id=$1`, teamMember)
	if err := service.Authorize(ctx, actor, chapter, biziam.EditSource); !errors.As(err, &failure) || failure.Code != biz.CodeForbidden {
		t.Fatal("revoked team grant remained cached")
	}
	exec(`UPDATE memberships SET active=true WHERE id=$1`, teamMember)
	projectRole, projectMember := fixtureID(), fixtureID()
	exec(`INSERT INTO roles(id,scope,project_id,name,management_level) VALUES($1,'project',$2,'translator',50)`, projectRole, project)
	exec(`INSERT INTO role_permissions(role_id,permission) VALUES($1,$2)`, projectRole, biziam.EditTranslation)
	exec(`INSERT INTO memberships(id,user_id,project_id,role_id,active) VALUES($1,$2,$3,$4,false)`, projectMember, first, project, projectRole)
	if err := service.Authorize(ctx, actor, chapter, biziam.EditSource); !errors.As(err, &failure) || failure.Code != biz.CodeForbidden {
		t.Fatal("inactive explicit role fell back to project administration")
	}
	if err := service.Authorize(ctx, actor, chapter, biziam.ReadFile); !errors.As(err, &failure) || failure.Code != biz.CodeForbidden {
		t.Fatal("inactive explicit role retained team file visibility")
	}
	exec(`UPDATE memberships SET active=true WHERE id=$1`, projectMember)
	if err := service.Authorize(ctx, actor, chapter, biziam.EditTranslation); err != nil {
		t.Fatal(err)
	}
	if err := service.Authorize(ctx, actor, chapter, biziam.EditSource); !errors.As(err, &failure) || failure.Code != biz.CodeForbidden {
		t.Fatal("explicit translator role gained source editing")
	}
	exec(`UPDATE memberships SET active=false WHERE id=$1`, teamMember)
	if err := service.Authorize(ctx, actor, chapter, biziam.EditTranslation); !errors.As(err, &failure) || failure.Code != biz.CodeForbidden {
		t.Fatal("revoked team retained active project override")
	}
	exec(`UPDATE memberships SET active=true WHERE id=$1`, teamMember)
	foreignTeam, foreignSet, foreignProject := fixtureID(), fixtureID(), fixtureID()
	exec(`INSERT INTO teams(id,name) VALUES($1,'foreign team')`, foreignTeam)
	exec(`INSERT INTO project_sets(id,team_id,name,source_language,target_language) VALUES($1,$2,'foreign work','ja','zh-CN')`, foreignSet, foreignTeam)
	exec(`INSERT INTO projects(id,project_set_id,name) VALUES($1,$2,'foreign chapter')`, foreignProject, foreignSet)
	if err := service.Authorize(ctx, actor, biziam.Scope{Kind: "project", ID: foreignProject}, biziam.ReadFile); !errors.As(err, &failure) || failure.Code != biz.CodeForbidden {
		t.Fatal("team grant leaked to another team")
	}
}

func verifyViewNullability(t *testing.T, ctx context.Context, pool *pgxpool.Pool, first int64, second int64, team int64, set int64, project int64, target int64) {
	t.Helper()
	client := postgres.ORM(pool)
	chapter, err := client.ProjectDetail.Query().Where(projectdetail.IDEQ(project)).Only(ctx)
	if err != nil || chapter.Name != "test chapter" || chapter.TeamID != team || chapter.ProjectSetID != set || chapter.SourceLanguage != "ja" || chapter.CreatedAt.IsZero() || len(chapter.Tags) != 0 || chapter.SourceTitle != nil || chapter.TargetTitle != nil {
		t.Fatalf("project view required/optional mapping: %+v %v", chapter, err)
	}
	language, err := client.TargetDetail.Query().Where(targetdetail.IDEQ(target)).Only(ctx)
	if err != nil || language.ProjectID != project || language.LanguageCode != "zh-CN" || language.Version != 1 {
		t.Fatalf("target view mapping: %+v %v", language, err)
	}
	base, err := client.TermBaseDetail.Query().Where(termbasedetail.ProjectSetIDEQ(set)).Only(ctx)
	if err != nil || base.ProjectSetID != set || base.SourceLanguage != "ja" || base.TargetLanguage != "zh-CN" || base.EditTime.IsZero() || base.Version != 1 {
		t.Fatalf("term base view mapping: %+v %v", base, err)
	}
	role, request := fixtureID(), fixtureID()
	if _, err := pool.Exec(ctx, `INSERT INTO roles(id,scope,team_id,name,management_level) VALUES($1,'team',$2,'reader',100)`, role, team); err != nil {
		t.Fatal(err)
	}
	grant, err := client.RoleDetail.Query().Where(roledetail.IDEQ(role)).Only(ctx)
	if err != nil || grant.Scope != "team" || grant.Name != "reader" || grant.ManagementLevel != 100 || grant.Version != 1 || len(grant.Permissions) != 0 || grant.ProjectID != nil || grant.TemplateCode != nil {
		t.Fatalf("role view mapping: %+v %v", grant, err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO membership_requests(id,kind,team_id,user_id,created_by,expires_at,status,decided_by,decided_at) VALUES($1,'invitation',$2,$3,$4,now()+interval '1 hour','rejected',$3,now())`, request, team, second, first); err != nil {
		t.Fatal(err)
	}
	invitation, err := client.MembershipRequestDetail.Query().Where(membershiprequestdetail.IDEQ(request)).Only(ctx)
	if err != nil || invitation.Kind != "invitation" || invitation.UserID != second || invitation.CreatedBy != first || invitation.ScopeName != "test team" || invitation.UserName != "second" || invitation.CreatorName != "first" || invitation.RoleID != nil || invitation.RoleName != nil || invitation.DecidedAt == nil {
		t.Fatalf("join view required/optional mapping: %+v %v", invitation, err)
	}
}

func verifyOriginalEditing(t *testing.T, ctx context.Context, pool *pgxpool.Pool, service *editing.Service, first int64, second int64, project int64, target int64) {
	t.Helper()
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, query, args...); err != nil {
			t.Fatal(err)
		}
	}
	page, version := fixtureID(), fixtureID()
	ids := []int64{fixtureID(), fixtureID(), fixtureID()}
	exec(`INSERT INTO files(id,project_id,name,display_name,kind) VALUES($1,$2,'closure.jpg','closure','image')`, page, project)
	exec(`INSERT INTO file_versions(id,file_id,project_id,version_no) VALUES($1,$2,$3,1)`, version, page, project)
	exec(`UPDATE files SET active_version_id=$1 WHERE id=$2`, version, page)
	for i, id := range ids {
		exec(`INSERT INTO sources(id,file_version_id,project_id,content,order_key,x,y) VALUES($1,$2,$3,'original',$4,0.2,0.3)`, id, version, project, (i+1)*10)
	}
	actor := biz.Actor{ID: second}
	current, err := service.SaveTranslation(ctx, biz.Actor{ID: first}, editing.SaveTranslationCommand{SourceID: ids[1], TargetID: target, Content: "translated"})
	if err != nil {
		t.Fatal(err)
	}
	var historyID int64
	if err := pool.QueryRow(ctx, `SELECT id FROM translation_history WHERE translation_id=$1`, current.ID).Scan(&historyID); err != nil {
		t.Fatal(err)
	}
	confirmed, err := service.Proofread(ctx, actor, editing.ProofreadCommand{ID: current.ID, Selected: true, ExpectedVersion: 1})
	if err != nil || !confirmed.Selected || confirmed.Version != 2 || confirmed.SelectorID == nil || *confirmed.SelectorID != second || confirmed.SelectedAt == nil || confirmed.UpdatedBy == nil || *confirmed.UpdatedBy != first || !confirmed.UpdatedAt.Equal(*current.UpdatedAt) {
		t.Fatalf("confirmation metadata changed: %+v %v", confirmed, err)
	}
	patch := func(expected int64, in editing.SourcePatch) editing.Source {
		t.Helper()
		in.ExpectedVersion = expected
		value, err := service.EditSource(ctx, actor, editing.EditSourceCommand{ID: ids[1], Patch: in})
		if err != nil {
			t.Fatal(err)
		}
		return value
	}
	body := "original"
	same := patch(1, editing.SourcePatch{Content: &body})
	if same.Version != 2 || same.TextVersion != 1 {
		t.Fatal("identical original advanced text version")
	}
	clear := patch(2, editing.SourcePatch{ClearPosition: true})
	if clear.Version != 3 || clear.X != nil || clear.Y != nil || clear.TextVersion != 1 {
		t.Fatal("marker clear did not preserve text version/nulls")
	}
	var selected bool
	var translationVersion int64
	if err := pool.QueryRow(ctx, `SELECT selected,version FROM translations WHERE id=$1`, current.ID).Scan(&selected, &translationVersion); err != nil || !selected || translationVersion != 2 {
		t.Fatal("original no-op/marker change invalidated proofreading")
	}
	body = "new original"
	changed := patch(3, editing.SourcePatch{Content: &body})
	if changed.Version != 4 || changed.TextVersion != 2 {
		t.Fatal("original text change did not advance correct versions")
	}
	var selector *int64
	var selectedAt *time.Time
	var originalVersion int64
	if err := pool.QueryRow(ctx, `SELECT selected,version,selector_id,selected_at,source_text_version FROM translations WHERE id=$1`, current.ID).Scan(&selected, &translationVersion, &selector, &selectedAt, &originalVersion); err != nil || selected || translationVersion != 3 || selector != nil || selectedAt != nil || originalVersion != 1 {
		t.Fatal("changed original did not invalidate current proofreading without falsifying its original version")
	}
	restored, err := service.RestoreTranslation(ctx, actor, editing.RestoreTranslationCommand{ID: current.ID, HistoryID: historyID})
	if err != nil || restored.ID != current.ID || restored.Content != "translated" || restored.ContributorID != first || restored.SourceTextVersion != 2 || restored.Version != 4 || restored.Selected {
		t.Fatalf("history restore did not reuse current human save: %+v %v", restored, err)
	}
	_, err = service.RestoreTranslation(ctx, actor, editing.RestoreTranslationCommand{ID: current.ID, HistoryID: fixtureID()})
	var business *biz.Error
	if !errors.As(err, &business) || business.Code != biz.CodeNotFound {
		t.Fatalf("unknown history accepted: %v", err)
	}
	var foreignHistory int64
	if err := pool.QueryRow(ctx, `SELECT id FROM translation_history WHERE translation_id<>$1 LIMIT 1`, current.ID).Scan(&foreignHistory); err != nil {
		t.Fatal(err)
	}
	_, err = service.RestoreTranslation(ctx, actor, editing.RestoreTranslationCommand{ID: current.ID, HistoryID: foreignHistory})
	if !errors.As(err, &business) || business.Code != biz.CodeNotFound {
		t.Fatalf("another translation's history accepted: %v", err)
	}
	_, err = service.Proofread(ctx, actor, editing.ProofreadCommand{ID: current.ID, Selected: true, ExpectedVersion: 3})
	if !errors.As(err, &business) || business.Code != biz.CodeConflict {
		t.Fatalf("stale confirmation accepted: %v", err)
	}
	_, err = service.Proofread(ctx, actor, editing.ProofreadCommand{ID: current.ID, Selected: true, ExpectedVersion: 4})
	if err != nil {
		t.Fatal(err)
	}
	cancelled, err := service.Proofread(ctx, actor, editing.ProofreadCommand{ID: current.ID, Selected: false, ExpectedVersion: 5})
	if err != nil || cancelled.Selected || cancelled.SelectorID != nil || cancelled.SelectedAt != nil || cancelled.Version != 6 {
		t.Fatal("confirmation cancellation did not clear metadata")
	}
	archive := true
	removed := patch(4, editing.SourcePatch{Archived: &archive})
	if !removed.Archived || removed.Version != 5 {
		t.Fatal("original deletion failed")
	}
	rows, err := pool.Query(ctx, `SELECT id,order_key,version FROM sources WHERE file_version_id=$1 AND NOT archived ORDER BY order_key,id`, version)
	if err != nil {
		t.Fatal(err)
	}
	index := 0
	for rows.Next() {
		var id int64
		var order, revision int64
		if err := rows.Scan(&id, &order, &revision); err != nil {
			t.Fatal(err)
		}
		expectedID := ids[0]
		if index == 1 {
			expectedID = ids[2]
		}
		if index > 1 || id != expectedID || order != int64(index+1) || revision != 2 {
			t.Fatal("remaining originals did not close numbering gap")
		}
		index++
	}
	rowErr := rows.Err()
	rows.Close()
	if rowErr != nil || index != 2 {
		t.Fatal("renumbering row set incomplete")
	}
	var sourceSet int64
	var sourceHistory int
	var sourceNotifications int
	if err := pool.QueryRow(ctx, `SELECT source_set_version,(SELECT count(*) FROM source_history WHERE source_id=ANY($2::bigint[])),(SELECT count(*) FROM outbox WHERE object_id=$3) FROM file_versions WHERE id=$1`, version, ids, ids[1]).Scan(&sourceSet, &sourceHistory, &sourceNotifications); err != nil || sourceSet != 2 || sourceHistory != 6 || sourceNotifications != 4 {
		t.Fatalf("structure/history/outbox mismatch: %d/%d/%d %v", sourceSet, sourceHistory, sourceNotifications, err)
	}
	// Reject the dependent translation history AFTER original and source history have been written.
	// The complete editing aggregate must roll back, including its marker and versions.
	exec(`UPDATE translations SET content='__reject_history__',selected=true,selector_id=$2,selected_at=now() WHERE id=$1`, current.ID, first)
	archive = false
	body = "must roll back"
	_, err = service.EditSource(ctx, actor, editing.EditSourceCommand{ID: ids[1], Patch: editing.SourcePatch{ExpectedVersion: 5, Content: &body, Archived: &archive}})
	if err == nil {
		t.Fatal("dependent history failure was swallowed")
	}
	var storedBody string
	var archived bool
	var storedVersion int64
	if err := pool.QueryRow(ctx, `SELECT content,archived,version FROM sources WHERE id=$1`, ids[1]).Scan(&storedBody, &archived, &storedVersion); err != nil || storedBody != "new original" || !archived || storedVersion != 5 {
		t.Fatal("failed original edit leaked current row")
	}
	if err := pool.QueryRow(ctx, `SELECT selected,version FROM translations WHERE id=$1`, current.ID).Scan(&selected, &translationVersion); err != nil || !selected || translationVersion != 6 {
		t.Fatal("failed original edit leaked proofreading")
	}
	if err := pool.QueryRow(ctx, `SELECT source_set_version,(SELECT count(*) FROM source_history WHERE source_id=ANY($2::bigint[])),(SELECT count(*) FROM outbox WHERE object_id=$3) FROM file_versions WHERE id=$1`, version, ids, ids[1]).Scan(&sourceSet, &sourceHistory, &sourceNotifications); err != nil || sourceSet != 2 || sourceHistory != 6 || sourceNotifications != 4 {
		t.Fatal("failed original edit leaked structure/history/outbox")
	}
	// Read projections must remain useful after archival and must retain real history attribution.
	readOriginal, err := service.Source(ctx, ids[1])
	if err != nil || !readOriginal.Archived || readOriginal.Content != "new original" || readOriginal.Version != 5 {
		t.Fatalf("archived original became unreadable: %+v %v", readOriginal, err)
	}
	readCurrent, err := service.Translation(ctx, current.ID)
	if err != nil || readCurrent.ID != current.ID || readCurrent.ContributorID != first {
		t.Fatalf("shared translation read lost identity: %+v %v", readCurrent, err)
	}
	values, err := service.Translations(ctx, ids[1], target)
	if err != nil || len(values) != 1 || values[0].ID != current.ID {
		t.Fatalf("shared current read became member candidates: %v %v", values, err)
	}
	originalHistory, err := service.SourceHistory(ctx, ids[1])
	if err != nil || len(originalHistory) != 4 {
		t.Fatalf("original history read incomplete: %d %v", len(originalHistory), err)
	}
	for _, entry := range originalHistory {
		if entry.EditorName != "second" || entry.OccurredAt == nil || entry.RecordedAt.IsZero() {
			t.Fatal("original history fabricated or lost actual attribution/time")
		}
	}
	textHistory, err := service.TranslationHistory(ctx, current.ID)
	if err != nil || len(textHistory) != 5 {
		t.Fatalf("translation history read incomplete: %d %v", len(textHistory), err)
	}
	for i, entry := range textHistory {
		if entry.TranslationID != current.ID || entry.EditorName != "second" || entry.OccurredAt == nil || entry.TranslationVersion == nil || *entry.TranslationVersion != int64(i+2) {
			t.Fatal("translation history order/metadata changed")
		}
	}
	_, err = service.SourceHistory(ctx, fixtureID())
	if !errors.As(err, &business) || business.Code != biz.CodeNotFound {
		t.Fatalf("unknown original history became empty success: %v", err)
	}
	_, err = service.TranslationHistory(ctx, fixtureID())
	if !errors.As(err, &business) || business.Code != biz.CodeNotFound {
		t.Fatalf("unknown translation history became empty success: %v", err)
	}
}
