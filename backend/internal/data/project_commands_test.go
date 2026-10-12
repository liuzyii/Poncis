package data

import (
	"context"
	"errors"
	"poncis/backend/internal/biz"
	"poncis/backend/internal/biz/project"
	"slices"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
)

// One acceptance covers the complete project write domain, including the IAM initialization.
func verifyProjectCommands(t *testing.T, ctx context.Context, pool *pgxpool.Pool, userID int64, teamID int64) {
	t.Helper()
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	count := func(query string, args ...any) int {
		t.Helper()
		var value int
		if err := pool.QueryRow(ctx, query, args...).Scan(&value); err != nil {
			t.Fatal(err)
		}
		return value
	}
	expect := func(err error, code biz.Code) {
		t.Helper()
		var failure *biz.Error
		if !errors.As(err, &failure) || failure.Code != code {
			t.Fatalf("expected %s, got %v", code, err)
		}
	}
	repo, err := NewProjectRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	create, err := project.NewCreationService(repo)
	if err != nil {
		t.Fatal(err)
	}
	config, err := project.NewConfigService(repo)
	if err != nil {
		t.Fatal(err)
	}
	actor := biz.Actor{ID: userID}
	work, err := create.CreateWork(ctx, project.WorkDraft{TeamID: teamID, Name: "  project acceptance  ", SourceLanguage: "ja", TargetLanguage: "zh-CN"})
	if err != nil || work.Version != 1 || work.Name != "  project acceptance  " {
		t.Fatal("work defaults/literal name", work, err)
	}
	if count(`SELECT count(*) FROM term_bases WHERE project_set_id=$1`, work.ID) != 1 {
		t.Fatal("work requires exactly one automatic term base")
	}
	chapterInput := project.ChapterDraft{TeamID: teamID, ProjectSetID: work.ID, Name: "new chapter", SourceLanguage: "JA", Tags: []string{"b", "a", "b"}}
	wrong := chapterInput
	wrong.TeamID = fixtureID()
	_, err = create.CreateChapter(ctx, actor, wrong)
	expect(err, biz.CodeInvalid)
	wrong = chapterInput
	wrong.SourceLanguage = "en"
	_, err = create.CreateChapter(ctx, actor, wrong)
	expect(err, biz.CodeInvalid)
	chapter, err := create.CreateChapter(ctx, actor, chapterInput)
	if err != nil || chapter.Version != 1 || chapter.Status != "active" || chapter.CreatedAt.IsZero() || chapter.SourceLanguage != "ja" || !slices.Equal(chapter.Tags, []string{"a", "b"}) {
		t.Fatal("chapter atomic defaults", chapter, err)
	}
	if count(`SELECT count(*) FROM projects WHERE project_set_id=$1`, work.ID) != 1 || count(`SELECT count(*) FROM roles WHERE project_id=$1`, chapter.ID) != 6 || count(`SELECT count(*) FROM memberships m JOIN roles r ON r.id=m.role_id WHERE m.project_id=$1 AND m.user_id=$2 AND m.active AND r.template_code='creator'`, chapter.ID, userID) != 1 {
		t.Fatal("chapter/creator roles/membership atomicity")
	}
	if count(`SELECT count(*) FROM targets WHERE project_id=$1`, chapter.ID) != 1 {
		t.Fatal("chapter requires one automatic target")
	}
	newLang := "en"
	_, err = config.EditWork(ctx, project.WorkEdit{ID: work.ID, Name: work.Name, SourceLanguage: &newLang, ExpectedVersion: 1})
	expect(err, biz.CodeInvalid)
	caseLang := "JA"
	_, err = config.EditWork(ctx, project.WorkEdit{ID: work.ID, Name: work.Name, SourceLanguage: &caseLang, ExpectedVersion: 1})
	expect(err, biz.CodeInvalid)
	work, err = config.EditWork(ctx, project.WorkEdit{ID: work.ID, Name: "renamed work", Description: "metadata", ExpectedVersion: 1})
	if err != nil || work.Version != 2 || work.TeamID != teamID {
		t.Fatal("work metadata", work, err)
	}
	_, err = config.EditWork(ctx, project.WorkEdit{ID: work.ID, Name: "stale", ExpectedVersion: 1})
	expect(err, biz.CodeConflict)
	title := "changed chapter"
	chapter, err = config.EditChapter(ctx, actor, project.ChapterEdit{ID: chapter.ID, Name: &title, ExpectedVersion: 1})
	if err != nil || chapter.Version != 2 || !slices.Equal(chapter.Tags, []string{"a", "b"}) {
		t.Fatal("omitted tags lost", chapter, err)
	}
	createdAt := chapter.CreatedAt
	tags, status := []string{"z", "c", "c"}, "completed"
	chapter, err = config.EditChapter(ctx, actor, project.ChapterEdit{ID: chapter.ID, Tags: &tags, Status: &status, SourceLanguage: &caseLang, ExpectedVersion: 2})
	if err != nil || chapter.Version != 3 || chapter.SourceLanguage != "ja" || chapter.ProjectSetID != work.ID || !chapter.CreatedAt.Equal(createdAt) || !slices.Equal(chapter.Tags, []string{"c", "z"}) || chapter.Status != status {
		t.Fatal("partial config/immutable identity", chapter, err)
	}
	badStatus := "unknown"
	_, err = config.EditChapter(ctx, actor, project.ChapterEdit{ID: chapter.ID, Status: &badStatus, ExpectedVersion: 3})
	expect(err, biz.CodeInvalid)
	_, err = config.EditChapter(ctx, actor, project.ChapterEdit{ID: chapter.ID, ExpectedVersion: 2})
	expect(err, biz.CodeConflict)
	target, err := config.EnsureTarget(ctx, chapter.ID, "ZH-cn")
	if err != nil || target.LanguageCode != "zh-CN" || target.Version != 1 {
		t.Fatal("unique target compatibility", target, err)
	}
	_, err = config.EnsureTarget(ctx, chapter.ID, "en")
	expect(err, biz.CodeInvalid)
	target, err = config.EditTarget(ctx, actor, project.TargetEdit{ID: target.ID, Description: "target notes", ExpectedVersion: 1})
	if err != nil || target.Version != 2 || target.Description != "target notes" {
		t.Fatal("target description", target, err)
	}
	_, err = config.EditTarget(ctx, actor, project.TargetEdit{ID: target.ID, ExpectedVersion: 1})
	expect(err, biz.CodeConflict)
	if count(`SELECT count(*) FROM outbox WHERE project_id=$1 AND kind IN ('project','target')`, chapter.ID) != 4 || count(`SELECT count(*) FROM project_user_edits WHERE project_id=$1 AND user_id=$2`, chapter.ID, userID) != 1 {
		t.Fatal("notification/actual edit attribution missing or compatibility endpoint wrote")
	}
	empty, err := create.CreateWork(ctx, project.WorkDraft{TeamID: teamID, Name: "empty", SourceLanguage: "ja", TargetLanguage: "zh-CN"})
	if err != nil {
		t.Fatal(err)
	}
	empty, err = config.EditWork(ctx, project.WorkEdit{ID: empty.ID, Name: empty.Name, SourceLanguage: &newLang, ExpectedVersion: 1})
	if err != nil || empty.SourceLanguage != "en" {
		t.Fatal("empty work language edit", err)
	}
	exec(`INSERT INTO terms(id,term_base_id,source,target,last_editor_name) SELECT $1,id,'Tokyo','东京','synthetic' FROM term_bases WHERE project_set_id=$2`, fixtureID(), empty.ID)
	_, err = config.EditWork(ctx, project.WorkEdit{ID: empty.ID, Name: empty.Name, SourceLanguage: &caseLang, ExpectedVersion: 2})
	expect(err, biz.CodeInvalid)
	// Fail at the final outbox write, after the chapter, tags, target and roles have been stored.
	exec(`CREATE FUNCTION app.test_reject_project_notification() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN IF NEW.kind='project' AND EXISTS(SELECT 1 FROM projects WHERE id=NEW.project_id AND name='__reject_project__') THEN RAISE EXCEPTION 'synthetic final write failure' USING ERRCODE='23514'; END IF; RETURN NEW; END $$`)
	exec(`CREATE TRIGGER test_project_final_write BEFORE INSERT ON outbox FOR EACH ROW EXECUTE FUNCTION app.test_reject_project_notification()`)
	beforeProjects, beforeRoles, beforeTargets := count(`SELECT count(*) FROM projects`), count(`SELECT count(*) FROM roles`), count(`SELECT count(*) FROM targets`)
	wrong = chapterInput
	wrong.Name = "__reject_project__"
	_, err = create.CreateChapter(ctx, actor, wrong)
	if err == nil || count(`SELECT count(*) FROM projects`) != beforeProjects || count(`SELECT count(*) FROM roles`) != beforeRoles || count(`SELECT count(*) FROM targets`) != beforeTargets {
		t.Fatal("creation final write failure left partial aggregates", err)
	}
	title, tags = "__reject_project__", []string{"replacement"}
	_, err = config.EditChapter(ctx, actor, project.ChapterEdit{ID: chapter.ID, Name: &title, Tags: &tags, ExpectedVersion: 3})
	if err == nil {
		t.Fatal("final edit notification failure accepted")
	}
	retained, err := repo.Chapter(ctx, chapter.ID)
	if err != nil || retained.Version != 3 || retained.Name != chapter.Name || !slices.Equal(retained.Tags, chapter.Tags) {
		t.Fatal("failed metadata/tag edit leaked", retained, err)
	}
	exec(`DROP TRIGGER test_project_final_write ON outbox`)
	exec(`DROP FUNCTION app.test_reject_project_notification()`)
}
