package data_test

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
	iamdata "poncis/backend/internal/data/postgres/iam"
	projectdata "poncis/backend/internal/data/postgres/project"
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
	exec(`INSERT INTO team(id,name) VALUES($1,'project read')`, team)
	seedWork(t, ctx, pool, work, team, "readable work", "ja", "zh-CN")
	exec(`INSERT INTO project(id,project_set_id,name) VALUES($1,$2,'readable chapter')`, chapter, work)
	exec(`INSERT INTO role(id,team_id,name,management_level) VALUES($1,$2,'team access',100)`, teamRole, team)
	exec(`INSERT INTO role(id,project_id,name,management_level) VALUES($1,$2,'project access',100)`, projectRole, chapter)
	repo, err := projectdata.NewProjectRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	service, err := bizproject.NewService(repo)
	if err != nil {
		t.Fatal(err)
	}
	accessRepo, err := iamdata.NewAccessRepository(pool)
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
		{name: "file reader does not gain project reading", teamExists: true, teamActive: true, teamPermission: iam.ReadPage},
		{name: "revoked team reader", teamExists: true, teamPermission: iam.ReadProject},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			exec(`DELETE FROM membership WHERE id IN ($1,$2)`, teamMember, projectMember)
			exec(`DELETE FROM role_permission WHERE role_id IN ($1,$2)`, teamRole, projectRole)
			if tc.teamExists {
				exec(`INSERT INTO membership(id,user_id,team_id,role_id,active) VALUES($1,$2,$3,$4,$5)`, teamMember, first, team, teamRole, tc.teamActive)
			}
			if tc.directExists {
				exec(`INSERT INTO membership(id,user_id,project_id,role_id,active) VALUES($1,$2,$3,$4,$5)`, projectMember, first, chapter, projectRole, tc.directActive)
			}
			if tc.teamPermission != "" {
				exec(`INSERT INTO role_permission(role_id,permission) VALUES($1,$2)`, teamRole, tc.teamPermission)
			}
			if tc.directPermission != "" {
				exec(`INSERT INTO role_permission(role_id,permission) VALUES($1,$2)`, projectRole, tc.directPermission)
			}
			allowed := access.Authorize(ctx, actor, scope, iam.ReadProject) == nil
			page, err := service.Chapters(ctx, actor, team, biz.Page{Limit: 500})
			if err != nil {
				t.Fatal(err)
			}
			if allowed != tc.allowed || (len(page.Items) == 1) != tc.allowed {
				t.Fatalf("IAM/list visibility differ: IAM=%v count=%d expected=%v", allowed, len(page.Items), tc.allowed)
			}
			for _, item := range page.Items {
				if item.SourceLanguage != "ja" || item.TargetLanguage != "zh-CN" {
					t.Fatal("chapter list lost inherited language pair", item)
				}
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
	exec(`DELETE FROM membership WHERE id IN ($1,$2)`, teamMember, projectMember)
	exec(`INSERT INTO membership(id,user_id,team_id,role_id,active) VALUES($1,$2,$3,$4,true)`, teamMember, first, team, teamRole)
	exec(`DELETE FROM role_permission WHERE role_id=$1`, teamRole)
	exec(`INSERT INTO role_permission(role_id,permission) VALUES($1,$2)`, teamRole, iam.ReadProject)
	ids := []int64{chapter}
	base := time.Date(2026, 10, 10, 0, 0, 0, 0, time.UTC)
	for i := 1; i < 14; i++ {
		id := fixtureID()
		ids = append(ids, id)
		exec(`INSERT INTO project(id,project_set_id,name) VALUES($1,$2,'recent chapter')`, id, work)
	}
	for i, id := range ids {
		exec(`INSERT INTO project_user_edit(user_id,project_id,last_edited_at) VALUES($1,$2,$3)`, first, id, base.Add(time.Duration(i)*time.Minute).UnixMilli())
	}
	exec(`UPDATE project SET status='archived' WHERE id=$1`, ids[12])
	// Another user's newer edit must not influence this user's order.
	exec(`INSERT INTO project_user_edit(user_id,project_id,last_edited_at) VALUES($1,$2,$3)`, second, ids[0], base.Add(24*time.Hour).UnixMilli())
	otherTeam, otherWork, otherChapter := fixtureID(), fixtureID(), fixtureID()
	exec(`INSERT INTO team(id,name) VALUES($1,'foreign recent')`, otherTeam)
	seedWork(t, ctx, pool, otherWork, otherTeam, "foreign work", "ja", "zh-TW")
	exec(`INSERT INTO project(id,project_set_id,name) VALUES($1,$2,'foreign recent chapter')`, otherChapter, otherWork)
	exec(`INSERT INTO project_user_edit(user_id,project_id,last_edited_at) VALUES($1,$2,$3)`, first, otherChapter, base.Add(48*time.Hour).UnixMilli())
	recent, err := service.Recent(ctx, actor, team)
	if err != nil || len(recent) != 10 {
		t.Fatal("recent cap/filter/projection", err, len(recent))
	}
	for i, item := range recent {
		expected := 13 - i
		if i > 0 {
			expected-- // The one archived chapter is not a recent candidate.
		}
		if item.Chapter.ID != ids[expected] || item.ProjectSetName != "readable work" || item.Chapter.SourceLanguage != "ja" || item.Chapter.TargetLanguage != "zh-CN" {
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
	if err != nil || details.Work.ID != work || details.Chapter.TargetLanguage != details.Work.TargetLanguage {
		t.Fatal("chapter work inheritance", err)
	}
	var missing *biz.Error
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
	exec(`INSERT INTO team(id,name) VALUES($1,'statistics fixture')`, team)
	seedWork(t, ctx, pool, work, team, "statistics work", "ja", "zh-CN")
	exec(`INSERT INTO project(id,project_set_id,name) VALUES($1,$4,'statistics chapter'),($2,$4,'empty chapter'),($3,$4,'foreign chapter')`, chapter, emptyChapter, foreignChapter, work)
	asset := func(projectID int64, purpose, status string, size any) int64 {
		t.Helper()
		id := fixtureID()
		exec(`INSERT INTO asset(id,project_id,purpose,name,path,status,size_bytes)
VALUES($1,$2,$3,'statistics asset',$4,$5,$6)`, id, projectID, purpose, "stats/"+strconv.FormatInt(id, 10), status, size)
		return id
	}
	sharedAsset := asset(chapter, "page", "ready", int64(100))
	unknownAsset := asset(chapter, "page", "ready", nil)
	exportAsset := asset(chapter, "export", "ready", int64(1000))
	pendingAsset := asset(chapter, "page", "pending", int64(2000))
	registeredAsset := asset(chapter, "page", "registered", int64(4000))
	_ = asset(chapter, "page", "ready", int64(8000)) // Unreferenced uploads are outside stored page storage.
	foreignAsset := asset(foreignChapter, "page", "ready", int64(16000))
	page := func(projectID, assetID int64, name string) int64 {
		t.Helper()
		id := fixtureID()
		exec(`INSERT INTO page(id,project_id,name,display_name,kind,asset_id) VALUES($1,$2,$3,$3,'image',$4)`, id, projectID, name, assetID)
		return id
	}
	textPage := func(projectID, assetID int64, name string) int64 {
		t.Helper()
		id := fixtureID()
		exec(`INSERT INTO page(id,project_id,name,display_name,kind,asset_id) VALUES($1,$2,$3,$3,'text',$4)`, id, projectID, name, assetID)
		return id
	}
	// One asset shared by two live pages is counted once; an asset keeps counting only while a
	// live page still points at it. Generators, incomplete uploads and unreferenced objects do not
	// occupy stored page storage, and pages without an asset contribute no storage.
	firstPage := page(chapter, sharedAsset, "stats-image")
	secondPage := textPage(chapter, sharedAsset, "stats-text")
	page(chapter, pendingAsset, "stats-pending")
	page(chapter, registeredAsset, "stats-registered")
	page(chapter, exportAsset, "stats-export")
	page(chapter, unknownAsset, "stats-unknown")
	foreignPage := page(foreignChapter, foreignAsset, "stats-foreign")
	orders := map[int64]int64{}
	source := func(pageID int64, content string) int64 {
		t.Helper()
		id := fixtureID()
		orders[pageID]++
		exec(`INSERT INTO source(id,page_id,"order",raw) VALUES($1,$2,$3,$4)`, id, pageID, orders[pageID], content)
		return id
	}
	// A save appends one record; only the newest record of each source is its current value.
	translation := func(sourceID int64, content string) int64 {
		t.Helper()
		id := fixtureID()
		exec(`INSERT INTO translation(id,source_id,content) VALUES($1,$2,$3)`, id, sourceID, content)
		return id
	}
	proof := func(sourceID int64, content string) int64 {
		t.Helper()
		id := fixtureID()
		exec(`INSERT INTO proof(id,source_id,content) VALUES($1,$2,$3)`, id, sourceID, content)
		return id
	}
	first := source(firstPage, "\u00a0甲\u2003乙\u202f\u3000\t\n ")
	translation(first, "\u00a0中\u2003文\u202f\u3000 A\nB\t ")
	proof(first, "校")
	translation(source(firstPage, "新 本"), "舊 譯")
	translation(source(secondPage, "丙"), "")
	// A text page's blank raw values are derived separators and count neither as progress nor as
	// characters, even when they carry a nonempty draft.
	translation(source(secondPage, "\t\n　 "), "\t\n　 ")
	source(secondPage, "")
	foreignSource := fixtureID()
	exec(`INSERT INTO source(id,page_id,"order",raw) VALUES($1,$2,1,'外章')`, foreignSource, foreignPage)
	translation(foreignSource, "外譯")
	repository, err := projectdata.NewProjectRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	service, err := bizproject.NewService(repository)
	if err != nil {
		t.Fatal(err)
	}
	want := bizproject.Statistics{PageCount: 6, SourceCount: 3, TranslatedCount: 2, ProofreadCount: 1,
		SourceCharacters: 5, TranslationCharacters: 6, StorageBytes: 100, UnmeasuredAssets: 1}
	read := func() bizproject.Statistics {
		t.Helper()
		value, err := service.Statistics(ctx, chapter)
		if err != nil {
			t.Fatal(err)
		}
		return value
	}
	t.Run("required text, derived separators and independent proofreading", func(t *testing.T) {
		// Blank raw values of a text page are separators: neither their sources nor their drafts
		// count. Proofreading is stored independently of the translation, so only a nonempty proof
		// contributes here.
		if got := read(); got != want {
			t.Fatalf("statistics = %+v, want %+v", got, want)
		}
	})
	t.Run("newest save decides emptiness without double counting", func(t *testing.T) {
		// Repeated saves stay one current draft: only the newest record is counted, every time.
		translation(first, "aa")
		translation(first, "bb")
		if got := read(); got.TranslatedCount != 2 || got.TranslationCharacters != 4 {
			t.Fatalf("older saves were counted again: %+v", got)
		}
		// The newest save is empty, so the older nonempty records must not resurface.
		translation(first, "")
		if got := read(); got.TranslatedCount != 1 || got.TranslationCharacters != 2 {
			t.Fatalf("latest empty save was replaced by older text: %+v", got)
		}
		// A later nonempty save restores progress exactly once.
		translation(first, "ccc")
		if got := read(); got.TranslatedCount != 2 || got.TranslationCharacters != 5 {
			t.Fatalf("restored save duplicated progress: %+v", got)
		}
		// Proofreading follows the same newest-first rule.
		proof(first, "")
		if got := read(); got.ProofreadCount != 0 {
			t.Fatalf("latest empty proof was replaced by older text: %+v", got)
		}
		proof(first, "校二")
		if got := read(); got.ProofreadCount != 1 {
			t.Fatalf("restored proof was counted more than once: %+v", got)
		}
	})
	t.Run("stored page assets are deduplicated and generated or incomplete uploads excluded", func(t *testing.T) {
		got := read()
		if got.StorageBytes != 100 || got.UnmeasuredAssets != 1 {
			t.Fatalf("stored page storage: %+v", got)
		}
		// The shared original is counted once for both live pages, then only while a live
		// page still references it; an orphaned ready upload occupies no page storage.
		exec(`UPDATE page SET asset_id=NULL WHERE id=$1`, secondPage)
		if got = read(); got.StorageBytes != 100 {
			t.Fatalf("second live reference changed deduplicated storage: %+v", got)
		}
		exec(`UPDATE page SET asset_id=NULL WHERE id=$1`, firstPage)
		if got = read(); got.StorageBytes != 0 {
			t.Fatalf("unreferenced upload retained page storage: %+v", got)
		}
		exec(`UPDATE page SET asset_id=$2 WHERE id=$1`, firstPage, sharedAsset)
		exec(`UPDATE page SET asset_id=$2 WHERE id=$1`, secondPage, sharedAsset)
	})
	t.Run("unknown and measured zero asset sizes", func(t *testing.T) {
		exec(`UPDATE asset SET size_bytes=0 WHERE id=$1`, unknownAsset)
		got := read()
		if got.StorageBytes != 100 || got.UnmeasuredAssets != 0 {
			t.Fatalf("measured zero mistaken for unknown: %+v", got)
		}
		exec(`UPDATE asset SET size_bytes=NULL WHERE id=$1`, unknownAsset)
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
