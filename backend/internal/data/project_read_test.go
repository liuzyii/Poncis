package data

import (
	"context"
	"errors"
	"strconv"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"poncis/backend/internal/biz"
	"poncis/backend/internal/biz/iam"
	bizproject "poncis/backend/internal/biz/project"
)

func verifyProjectRead(t *testing.T, ctx context.Context, pool *pgxpool.Pool, first int64, second int64) {
	t.Helper()
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	team, work, chapter := fixtureID(), fixtureID(), fixtureID()
	teamRole, projectRole, teamMember, projectMember := fixtureID(), fixtureID(), fixtureID(), fixtureID()
	exec(`INSERT INTO teams(id,name) VALUES($1,'project read')`, team)
	exec(`INSERT INTO project_sets(id,team_id,name,source_language,target_language) VALUES($1,$2,'readable work','ja','zh-CN')`, work, team)
	exec(`INSERT INTO projects(id,project_set_id,name) VALUES($1,$2,'readable chapter')`, chapter, work)
	exec(`INSERT INTO roles(id,scope,team_id,name,management_level) VALUES($1,'team',$2,'team access',100)`, teamRole, team)
	exec(`INSERT INTO roles(id,scope,project_id,name,management_level) VALUES($1,'project',$2,'project access',100)`, projectRole, chapter)
	repo, err := NewProjectRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	service, err := bizproject.NewService(repo)
	if err != nil {
		t.Fatal(err)
	}
	accessRepo, err := NewAccessRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	access, err := iam.NewAccessService(accessRepo)
	if err != nil {
		t.Fatal(err)
	}
	actor := biz.Actor{ID: first}
	scope := iam.Scope{Kind: "project", ID: chapter}
	cases := []struct {
		name             string
		teamExists       bool
		teamActive       bool
		directExists     bool
		directActive     bool
		teamPermission   string
		directPermission string
		allowed          bool
	}{
		{name: "unrelated"},
		{name: "inherited team reader", teamExists: true, teamActive: true, teamPermission: iam.ReadProject, allowed: true},
		{name: "revoked direct blocks inheritance", teamExists: true, teamActive: true, directExists: true, teamPermission: iam.ReadProject, directPermission: iam.ReadProject},
		{name: "explicit reader", teamExists: true, teamActive: true, directExists: true, directActive: true, directPermission: iam.ReadProject, allowed: true},
		{name: "explicit reader without team", directExists: true, directActive: true, directPermission: iam.ReadProject},
		{name: "revoked team blocks explicit reader", teamExists: true, directExists: true, directActive: true, directPermission: iam.ReadProject},
		{name: "explicit empty blocks team reader", teamExists: true, teamActive: true, directExists: true, directActive: true, teamPermission: iam.ReadProject},
		{name: "file reader does not gain project reading", teamExists: true, teamActive: true, teamPermission: iam.ReadFile},
		{name: "revoked team reader", teamExists: true, teamPermission: iam.ReadProject},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			exec(`DELETE FROM memberships WHERE id IN ($1,$2)`, teamMember, projectMember)
			exec(`DELETE FROM role_permissions WHERE role_id IN ($1,$2)`, teamRole, projectRole)
			if tc.teamExists {
				exec(`INSERT INTO memberships(id,user_id,team_id,role_id,active) VALUES($1,$2,$3,$4,$5)`, teamMember, first, team, teamRole, tc.teamActive)
			}
			if tc.directExists {
				exec(`INSERT INTO memberships(id,user_id,project_id,role_id,active) VALUES($1,$2,$3,$4,$5)`, projectMember, first, chapter, projectRole, tc.directActive)
			}
			if tc.teamPermission != "" {
				exec(`INSERT INTO role_permissions(role_id,permission) VALUES($1,$2)`, teamRole, tc.teamPermission)
			}
			if tc.directPermission != "" {
				exec(`INSERT INTO role_permissions(role_id,permission) VALUES($1,$2)`, projectRole, tc.directPermission)
			}
			allowed := access.Authorize(ctx, actor, scope, iam.ReadProject) == nil
			page, err := service.Chapters(ctx, actor, team, biz.Page{Limit: 500})
			if err != nil {
				t.Fatal(err)
			}
			if allowed != tc.allowed || (len(page.Items) == 1) != tc.allowed {
				t.Fatalf("IAM/list visibility differ: IAM=%v count=%d expected=%v", allowed, len(page.Items), tc.allowed)
			}
			works, err := service.Works(ctx, actor, team, biz.Page{Limit: 500})
			if err != nil {
				t.Fatal(err)
			}
			if (len(works.Items) == 1) != (tc.teamExists && tc.teamActive) {
				t.Fatal("work list invented a ReadProject requirement or leaked membership")
			}
		})
	}
	// Give the viewer standard project reading and clear direct overrides for pagination/recent.
	exec(`DELETE FROM memberships WHERE id IN ($1,$2)`, teamMember, projectMember)
	exec(`INSERT INTO memberships(id,user_id,team_id,role_id,active) VALUES($1,$2,$3,$4,true)`, teamMember, first, team, teamRole)
	exec(`DELETE FROM role_permissions WHERE role_id=$1`, teamRole)
	exec(`INSERT INTO role_permissions(role_id,permission) VALUES($1,$2)`, teamRole, iam.ReadProject)
	ids := []int64{chapter}
	base := time.Date(2026, 10, 10, 0, 0, 0, 0, time.UTC)
	for i := 1; i < 14; i++ {
		id := fixtureID()
		ids = append(ids, id)
		exec(`INSERT INTO projects(id,project_set_id,name) VALUES($1,$2,'recent chapter')`, id, work)
	}
	for i, id := range ids {
		exec(`INSERT INTO project_user_edits(user_id,project_id,last_edited_at) VALUES($1,$2,$3)`, first, id, base.Add(time.Duration(i)*time.Minute))
	}
	exec(`UPDATE projects SET status='archived' WHERE id=$1`, ids[12])
	// Another user's newer edit must not influence this user's order.
	exec(`INSERT INTO project_user_edits(user_id,project_id,last_edited_at) VALUES($1,$2,$3)`, second, ids[0], base.Add(24*time.Hour))
	otherTeam, otherWork, otherChapter := fixtureID(), fixtureID(), fixtureID()
	exec(`INSERT INTO teams(id,name) VALUES($1,'foreign recent')`, otherTeam)
	exec(`INSERT INTO project_sets(id,team_id,name,source_language,target_language) VALUES($1,$2,'foreign work','ja','zh-TW')`, otherWork, otherTeam)
	exec(`INSERT INTO projects(id,project_set_id,name) VALUES($1,$2,'foreign recent chapter')`, otherChapter, otherWork)
	exec(`INSERT INTO project_user_edits(user_id,project_id,last_edited_at) VALUES($1,$2,$3)`, first, otherChapter, base.Add(48*time.Hour))
	recent, err := service.Recent(ctx, actor, team)
	if err != nil || len(recent) != 10 {
		t.Fatal("recent cap/filter/projection", err, len(recent))
	}
	for i, item := range recent {
		expected := 13 - i
		if i > 0 {
			expected-- // The one archived chapter is not a recent candidate.
		}
		if item.Chapter.ID != ids[expected] || item.ProjectSetName != "readable work" || item.Chapter.SourceLanguage != "ja" || item.Chapter.Tags == nil {
			t.Fatal("recent order or required values changed", i, item)
		}
	}
	recent, err = service.Recent(ctx, biz.Actor{ID: second, Admin: true}, team)
	if err != nil || len(recent) != 1 || recent[0].Chapter.ID != ids[0] {
		t.Fatal("admin recent lost personal identity", err)
	}
	seen := map[int64]bool{}
	var cursor int64
	for {
		page, err := service.Chapters(ctx, actor, team, biz.Page{After: cursor, Limit: 3})
		if err != nil {
			t.Fatal(err)
		}
		for _, item := range page.Items {
			if seen[item.ID] || item.TeamID != team || item.CollectionLabel != "readable work" {
				t.Fatal("cursor duplicate/foreign/inherited name")
			}
			seen[item.ID] = true
		}
		if page.NextCursor == 0 {
			break
		}
		cursor = page.NextCursor
	}
	if len(seen) != 14 {
		t.Fatal("authorized page dropped items", len(seen))
	}
	details, err := service.Chapter(ctx, chapter)
	if err != nil || details.Work.ID != work || len(details.Targets) != 1 || details.Targets[0].LanguageCode != "zh-CN" {
		t.Fatal("chapter target/work inheritance", err)
	}
	var missing *biz.Error
	if _, err := service.Targets(ctx, fixtureID()); !errors.As(err, &missing) || missing.Code != biz.CodeNotFound {
		t.Fatal("nonexistent project returned empty targets", err)
	}
	if _, err := service.Work(ctx, fixtureID()); !errors.As(err, &missing) || missing.Code != biz.CodeNotFound {
		t.Fatal("nonexistent work succeeded", err)
	}
}

func verifyProjectStatistics(t *testing.T, ctx context.Context, pool *pgxpool.Pool, actorID int64) {
	t.Helper()
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, query, args...); err != nil {
			t.Fatal(err)
		}
	}
	team, work, chapter, emptyChapter, foreignChapter := fixtureID(), fixtureID(), fixtureID(), fixtureID(), fixtureID()
	exec(`INSERT INTO teams(id,name) VALUES($1,'statistics fixture')`, team)
	exec(`INSERT INTO project_sets(id,team_id,name,source_language,target_language) VALUES($1,$2,'statistics work','ja','zh-CN')`, work, team)
	exec(`INSERT INTO projects(id,project_set_id,name) VALUES($1,$4,'statistics chapter'),($2,$4,'empty chapter'),($3,$4,'foreign chapter')`, chapter, emptyChapter, foreignChapter, work)
	var target int64
	if err := pool.QueryRow(ctx, `SELECT id FROM targets WHERE project_id=$1`, chapter).Scan(&target); err != nil {
		t.Fatal(err)
	}
	asset := func(projectID int64, purpose, status string, size any) int64 {
		t.Helper()
		id := fixtureID()
		exec(`INSERT INTO assets(id,project_id,purpose,name,display_name,oss_region,oss_bucket,oss_key,status,size_bytes)
VALUES($1,$2,$3,'statistics asset','statistics asset','local','local',$4,$5,$6)`, id, projectID, purpose, "stats/"+strconv.FormatInt(id, 10), status, size)
		return id
	}
	sharedAsset := asset(chapter, "page", "ready", int64(10))
	historicalAsset := asset(chapter, "page", "ready", int64(20))
	unknownAsset := asset(chapter, "page", "ready", nil)
	archivedAsset := asset(chapter, "page", "ready", int64(30))
	nestedAsset := asset(chapter, "page", "ready", int64(40))
	exportAsset := asset(chapter, "export", "ready", int64(1000))
	pendingAsset := asset(chapter, "page", "pending", int64(2000))
	registeredAsset := asset(chapter, "page", "registered", int64(4000))
	_ = asset(chapter, "page", "ready", int64(8000)) // Unreferenced uploads are outside retained file storage.
	_ = asset(foreignChapter, "page", "ready", int64(16000))
	file := func(kind string, parentID *int64, archived bool) int64 {
		t.Helper()
		id := fixtureID()
		exec(`INSERT INTO files(id,project_id,name,display_name,kind,parent_id,archived) VALUES($1,$2,$3,$3,$4,$5,$6)`, id, chapter, "stats-"+strconv.FormatInt(id, 10), kind, parentID, archived)
		return id
	}
	version := func(fileID, assetID int64, number int, active bool) int64 {
		t.Helper()
		id := fixtureID()
		exec(`INSERT INTO file_versions(id,file_id,project_id,version_no,asset_id) VALUES($1,$2,$3,$4,$5)`, id, fileID, chapter, number, assetID)
		if active {
			exec(`UPDATE files SET active_version_id=$1 WHERE id=$2`, id, fileID)
		}
		return id
	}
	firstFile, secondFile := file("image", nil, false), file("text", nil, false)
	historicalVersion := version(firstFile, historicalAsset, 1, false)
	firstVersion := version(firstFile, sharedAsset, 2, true)
	secondVersion := version(secondFile, sharedAsset, 1, true)
	for _, id := range []int64{unknownAsset, exportAsset, pendingAsset, registeredAsset} {
		version(file("attachment", nil, false), id, 1, true)
	}
	archivedVersion := version(file("image", nil, true), archivedAsset, 1, true)
	folder := file("folder", nil, true)
	nestedVersion := version(file("image", &folder, false), nestedAsset, 1, true)
	source := func(versionID int64, content, requirement string, archived bool, textVersion int64) int64 {
		t.Helper()
		id := fixtureID()
		exec(`INSERT INTO sources(id,project_id,file_version_id,content,requirement,archived,text_version) VALUES($1,$2,$3,$4,$5,$6,$7)`, id, chapter, versionID, content, requirement, archived, textVersion)
		return id
	}
	translation := func(sourceID int64, content string, selected bool, sourceVersion int64) {
		t.Helper()
		exec(`INSERT INTO translations(id,project_id,source_id,target_id,contributor_id,content,selected,source_text_version)
VALUES($1,$2,$3,$4,$5,$6,$7,$8)`, fixtureID(), chapter, sourceID, target, actorID, content, selected, sourceVersion)
	}
	current := source(firstVersion, "\u00a0甲\u2003乙\u202f\u3000\t\n ", "required", false, 1)
	translation(current, "\u00a0中\u2003文\u202f\u3000 A\nB\t ", true, 1)
	stale := source(firstVersion, "新 本", "required", false, 2)
	translation(stale, "舊 譯", true, 1)
	translation(source(secondVersion, "丙", "required", false, 1), "", false, 1)
	translation(source(secondVersion, "\t\n　 ", "required", false, 1), "\t\n　 ", false, 1)
	source(secondVersion, "", "required", false, 1)
	for _, excluded := range []int64{
		source(firstVersion, "忽略", "ignored", false, 1),
		source(firstVersion, "分隔", "separator", false, 1),
		source(firstVersion, "封存", "required", true, 1),
		source(historicalVersion, "歷史", "required", false, 1),
		source(archivedVersion, "歸檔", "required", false, 1),
	} {
		translation(excluded, "不計入", true, 1)
	}
	nestedSource := source(nestedVersion, "歸檔目錄", "required", false, 1)
	translation(nestedSource, "隱藏譯文", true, 1)
	repository, err := NewProjectRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	service, err := bizproject.NewService(repository)
	if err != nil {
		t.Fatal(err)
	}
	want := bizproject.Statistics{PageCount: 2, SourceCount: 5, TranslatedCount: 3, SelectedCount: 1,
		SourceCharacters: 5, TranslationCharacters: 6, StorageBytes: 100, UnmeasuredAssets: 1}
	read := func() bizproject.Statistics {
		t.Helper()
		value, err := service.Statistics(ctx, chapter)
		if err != nil {
			t.Fatal(err)
		}
		return value
	}
	t.Run("active required text and current proofreading", func(t *testing.T) {
		// A nonempty whitespace-only draft retains the existing Progress count contract,
		// while its character count is zero. A stale selected draft contributes text but not proofreading.
		if got := read(); got != want {
			t.Fatalf("statistics = %+v, want %+v", got, want)
		}
	})
	t.Run("retained upload assets are deduplicated and exports and incomplete uploads excluded", func(t *testing.T) {
		got := read()
		if got.StorageBytes != 100 || got.UnmeasuredAssets != 1 {
			t.Fatalf("retained storage: %+v", got)
		}
		// Both archived files and archived-parent descendants retain their historical upload storage.
		exec(`UPDATE files SET archived=false WHERE id=$1`, folder)
		got = read()
		if got.PageCount != 3 || got.SourceCount != 6 || got.SelectedCount != 2 || got.StorageBytes != 100 {
			t.Fatalf("visible ancestor and retained storage: %+v", got)
		}
		exec(`UPDATE files SET archived=true WHERE id=$1`, folder)
	})
	t.Run("unknown and measured zero asset sizes", func(t *testing.T) {
		exec(`UPDATE assets SET size_bytes=0 WHERE id=$1`, unknownAsset)
		got := read()
		if got.StorageBytes != 100 || got.UnmeasuredAssets != 0 {
			t.Fatalf("measured zero mistaken for unknown: %+v", got)
		}
		exec(`UPDATE assets SET size_bytes=NULL WHERE id=$1`, unknownAsset)
	})
	t.Run("empty project and nonexistent project", func(t *testing.T) {
		if got, err := service.Statistics(ctx, emptyChapter); err != nil || got != (bizproject.Statistics{}) {
			t.Fatalf("empty project: %+v %v", got, err)
		}
		var missing *biz.Error
		if _, err := service.Statistics(ctx, fixtureID()); !errors.As(err, &missing) || missing.Code != biz.CodeNotFound {
			t.Fatal("nonexistent project returned empty statistics", err)
		}
	})
}
