package data

import (
	"context"
	"errors"
	"testing"
	"time"

	"poncis/backend/internal/biz"
	"poncis/backend/internal/biz/iam"
	"poncis/backend/internal/biz/project"
	"poncis/backend/internal/biz/terminology"

	"github.com/jackc/pgx/v5/pgxpool"
)

func verifyTerminology(t *testing.T, ctx context.Context, pool *pgxpool.Pool) {
	t.Helper()
	repo, err := NewTermRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	service, err := terminology.NewService(repo)
	if err != nil {
		t.Fatal(err)
	}
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, query, args...); err != nil {
			t.Fatal(err)
		}
	}
	deny := func(err error, code biz.Code) {
		t.Helper()
		var failure *biz.Error
		if !errors.As(err, &failure) || failure.Code != code {
			t.Fatalf("expected %s: %v", code, err)
		}
	}
	user, team, foreignTeam, set, foreignSet, chapter, otherChapter, role, member := fixtureID(), fixtureID(), fixtureID(), fixtureID(), fixtureID(), fixtureID(), fixtureID(), fixtureID(), fixtureID()
	exec(`INSERT INTO users(id,name,email,password_hash) VALUES($1,'term author','term-author@example.invalid','synthetic')`, user)
	exec(`INSERT INTO teams(id,name) VALUES($1,'term team'),($2,'foreign term team')`, team, foreignTeam)
	exec(`INSERT INTO project_sets(id,team_id,name,source_language,target_language) VALUES($1,$2,'term work','ja','zh-CN'),($3,$4,'foreign work','ja','zh-TW')`, set, team, foreignSet, foreignTeam)
	exec(`INSERT INTO projects(id,project_set_id,name) VALUES($1,$3,'chapter one'),($2,$3,'chapter two')`, chapter, otherChapter, set)
	exec(`INSERT INTO roles(id,scope,team_id,name,management_level) VALUES($1,'team',$2,'term reader',20)`, role, team)
	exec(`INSERT INTO memberships(id,user_id,team_id,role_id) VALUES($1,$2,$3,$4)`, member, user, team, role)
	actor := biz.Actor{ID: user, Name: "term author"}
	base, err := service.BaseForSet(ctx, set)
	if err != nil || base.SourceLanguage != "ja" || base.TargetLanguage != "zh-CN" {
		t.Fatal("automatic base contract", err)
	}
	page, err := service.Bases(ctx, actor, 0, biz.Page{Limit: 500})
	if err != nil || len(page.Items) != 1 || page.Items[0].ID != base.ID {
		t.Fatal("base list leaked another team", err)
	}
	foreign, err := service.Bases(ctx, actor, foreignTeam, biz.Page{Limit: 10})
	if err != nil || len(foreign.Items) != 0 {
		t.Fatal("filter bypassed membership", err)
	}
	readCount := func() (int64, int) {
		t.Helper()
		var version int64
		var notices int
		if err := pool.QueryRow(ctx, `SELECT version FROM term_bases WHERE id=$1`, base.ID).Scan(&version); err != nil {
			t.Fatal(err)
		}
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM outbox WHERE kind='glossary' AND object_id=$1`, base.ID).Scan(&notices); err != nil {
			t.Fatal(err)
		}
		return version, notices
	}
	initial, initialNotices := readCount()
	one, err := service.Add(ctx, actor, terminology.AddCommand{BaseID: base.ID, Draft: terminology.Draft{Source: "東京", Target: "东京", Tip: "human"}})
	if err != nil || one.Version != 1 || one.CreatedAt.IsZero() || one.Origin != 0 || one.LastEditorName != actor.Name {
		t.Fatal("defaults or author missing", err)
	}
	version, notices := readCount()
	if version != initial+1 || notices != initialNotices+2 {
		t.Fatal("manual command did not notify each chapter once")
	}
	_, err = service.Add(ctx, actor, terminology.AddCommand{BaseID: base.ID, Draft: terminology.Draft{Source: "東京", Target: "東京都"}})
	deny(err, biz.CodeConflict)
	afterFailed, afterNotices := readCount()
	if afterFailed != version || afterNotices != notices {
		t.Fatal("duplicate committed partial revision")
	}
	_, err = service.Edit(ctx, actor, terminology.EditCommand{ID: one.ID, ExpectedVersion: one.Version + 1, Draft: terminology.Draft{Source: "東京", Target: "changed"}})
	deny(err, biz.CodeConflict)
	stored, err := service.Edit(ctx, biz.Actor{ID: user, Name: "new byline"}, terminology.EditCommand{ID: one.ID, ExpectedVersion: one.Version, Draft: terminology.Draft{Source: "東京", Target: "東京", Tip: "updated"}})
	if err != nil || stored.Version != 2 || stored.Origin != 0 || !stored.CreatedAt.Equal(one.CreatedAt) || stored.LastEditorName != "new byline" {
		t.Fatal("edit changed immutable metadata", err)
	}
	var merged terminology.MergeResult
	err = repo.Within(ctx, base.ID, func(w terminology.Writer) error {
		var err error
		merged, err = terminology.Merge(ctx, w, []terminology.Draft{{Source: "東京", Target: "东京"}, {Source: "大阪", Target: "大阪"}, {Source: "大阪", Target: "大阪"}})
		return err
	})
	if err != nil || len(merged.Added) != 1 || len(merged.Conflicts) != 1 || merged.Existed != 1 {
		t.Fatal("atomic merge contract", err)
	}
	aiHistory, err := service.History(ctx, merged.Added[0].ID)
	if err != nil || len(aiHistory) != 1 || aiHistory[0].EditorName != "AI" || aiHistory[0].Version != merged.Added[0].Version {
		t.Fatal("automation did not use the shared history path", err)
	}
	version, notices = readCount()
	if version != initial+3 || notices != initialNotices+6 {
		t.Fatal("merge emitted per-term revisions")
	}
	err = repo.Within(ctx, base.ID, func(w terminology.Writer) error {
		_, err := terminology.Merge(ctx, w, []terminology.Draft{{Source: "京都", Target: "京都"}, {Source: "", Target: "invalid"}})
		return err
	})
	deny(err, biz.CodeInvalid)
	all, err := repo.All(ctx, base.ID)
	if err != nil || len(all) != 2 {
		t.Fatal("invalid merge did not roll back additions", err)
	}
	afterFailed, afterNotices = readCount()
	if afterFailed != version || afterNotices != notices {
		t.Fatal("failed merge committed outbox")
	}
	stamp := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	// Equal creation times are provided at INSERT: existing creation times are immutable.
	exec(`INSERT INTO terms(id,term_base_id,source,target,last_editor_name,created_at) VALUES($1,$3,'游标甲','甲','fixture',$4),($2,$3,'游标乙','乙','fixture',$4)`, fixtureID(), fixtureID(), base.ID, stamp.AddDate(10, 0, 0))
	firstPage, err := service.Terms(ctx, base.ID, terminology.Query{Limit: 1})
	if err != nil || len(firstPage) != 2 || firstPage[0].ID < firstPage[1].ID {
		t.Fatal("same-time cursor order unstable", err)
	}
	secondPage, err := service.Terms(ctx, base.ID, terminology.Query{Limit: 1, After: &terminology.Cursor{CreatedAt: firstPage[0].CreatedAt, ID: firstPage[0].ID}})
	if err != nil || len(secondPage) != 2 || secondPage[0].ID != firstPage[1].ID {
		t.Fatal("cursor skipped or duplicated record", err)
	}
	_, err = service.Terms(ctx, fixtureID(), terminology.Query{Limit: 20})
	deny(err, biz.CodeNotFound)
	file, emptyFile, otherFile, live := fixtureID(), fixtureID(), fixtureID(), fixtureID()
	exec(`INSERT INTO files(id,project_id,name,display_name,kind) VALUES($1,$4,'live.jpg','live','image'),($2,$4,'empty.jpg','empty','image'),($3,$5,'other.jpg','other','image')`, file, emptyFile, otherFile, chapter, otherChapter)
	exec(`INSERT INTO file_versions(id,file_id,project_id,version_no) VALUES($1,$2,$3,1)`, live, file, chapter)
	exec(`UPDATE files SET active_version_id=$2 WHERE id=$1`, file, live)
	exec(`INSERT INTO sources(id,file_version_id,project_id,content) VALUES($1,$2,$3,'東京から来た')`, fixtureID(), live, chapter)
	var target, otherTarget int64
	if err := pool.QueryRow(ctx, `SELECT id FROM targets WHERE project_id=$1`, chapter).Scan(&target); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `SELECT id FROM targets WHERE project_id=$1`, otherChapter).Scan(&otherTarget); err != nil {
		t.Fatal(err)
	}
	contextValue, err := service.Context(ctx, chapter, target, file)
	if err != nil || len(contextValue.Terms) != 1 || contextValue.Terms[0].Source != "東京" || len(contextValue.Bases) != 1 {
		t.Fatal("page context did not use live original", err)
	}
	contextValue, err = service.Context(ctx, chapter, target, emptyFile)
	if err != nil || contextValue.Terms == nil || len(contextValue.Terms) != 0 {
		t.Fatal("empty original page did not return []", err)
	}
	_, err = service.Context(ctx, chapter, otherTarget, 0)
	deny(err, biz.CodeNotFound)
	_, err = service.Context(ctx, chapter, target, otherFile)
	deny(err, biz.CodeInvalid)
	accessRepo, err := NewAccessRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	access, err := iam.NewAccessService(accessRepo)
	if err != nil {
		t.Fatal(err)
	}
	for _, resource := range []iam.Resource{{Kind: iam.ResourceTeam, ID: team}, {Kind: iam.ResourceTermBase, ID: base.ID}, {Kind: iam.ResourceTerm, ID: one.ID}, {Kind: iam.ResourceProjectSet, ID: set}} {
		scope, err := access.Resolve(ctx, resource)
		if err != nil || scope != (iam.Scope{Kind: "team", ID: team}) {
			t.Fatal("term resource detached from real team", err)
		}
		if err := access.RequireTeamMember(ctx, actor, scope, ""); err != nil {
			t.Fatal(err)
		}
	}
	scope, err := access.Resolve(ctx, iam.Resource{Kind: iam.ResourceProject, ID: chapter})
	if err != nil || scope != (iam.Scope{Kind: "project", ID: chapter}) {
		t.Fatal("project resource scope", err)
	}
	deny(access.RequireTeamMember(ctx, actor, scope, iam.ReadFile), biz.CodeForbidden)
	exec(`INSERT INTO role_permissions(role_id,permission) VALUES($1,$2)`, role, iam.ReadFile)
	if err := access.RequireTeamMember(ctx, actor, scope, iam.ReadFile); err != nil {
		t.Fatal(err)
	}
	exec(`UPDATE memberships SET active=false WHERE id=$1`, member)
	deny(access.RequireTeamMember(ctx, actor, iam.Scope{Kind: "team", ID: team}, ""), biz.CodeForbidden)
	removed, err := service.Edit(ctx, actor, terminology.EditCommand{ID: stored.ID, ExpectedVersion: stored.Version, Remove: true})
	if err != nil || removed.ID != stored.ID {
		t.Fatal("delete response lost removed term identity", err)
	}
	_, err = repo.Term(ctx, stored.ID)
	deny(err, biz.CodeNotFound)
	var retainedHistory int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM term_history WHERE term_id=$1`, stored.ID).Scan(&retainedHistory); err != nil || retainedHistory != 0 {
		t.Fatal("term deletion did not cascade to history", err)
	}
	verifyTermHistory(t, ctx, pool, repo, service, base.ID, actor)
	foreignBase, err := repo.BaseForSet(ctx, foreignSet)
	if err != nil {
		t.Fatal(err)
	}
	_, err = service.Add(ctx, actor, terminology.AddCommand{BaseID: foreignBase.ID, Draft: terminology.Draft{Source: " 語 ", Target: " 字 "}})
	if err != nil {
		t.Fatal("zero-chapter base should remain editable", err)
	}
	t.Run("first term and work language serialize", func(t *testing.T) {
		verifyTermLanguageLocking(t, ctx, pool, foreignTeam)
	})
}

func verifyTermLanguageLocking(t *testing.T, parent context.Context, observer *pgxpool.Pool, teamID int64) {
	t.Helper()
	cfg := observer.Config().Copy()
	cfg.MaxConns = 2
	cfg.ConnConfig.RuntimeParams["application_name"] = "poncis-term-language-boundary"
	pool, err := pgxpool.NewWithConfig(parent, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	projects, err := NewProjectRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	creation, err := project.NewCreationService(projects)
	if err != nil {
		t.Fatal(err)
	}
	config, err := project.NewConfigService(projects)
	if err != nil {
		t.Fatal(err)
	}
	terms, err := NewTermRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	for _, termFirst := range []bool{true, false} {
		name := "term commit prevents language change"
		if !termFirst {
			name = "term writer sees committed language change"
		}
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(parent, 5*time.Second)
			defer cancel()
			work, err := creation.CreateWork(ctx, project.WorkDraft{TeamID: teamID, Name: name, SourceLanguage: "ja", TargetLanguage: "zh-CN"})
			if err != nil {
				t.Fatal(err)
			}
			base, err := terms.BaseForSet(ctx, work.ID)
			if err != nil {
				t.Fatal(err)
			}
			reached, release := make(chan struct{}), make(chan struct{})
			defer func() {
				select {
				case <-release:
				default:
					close(release)
				}
			}()
			pause := func() error {
				close(reached)
				select {
				case <-release:
					return nil
				case <-ctx.Done():
					return ctx.Err()
				}
			}
			termLanguage := ""
			writeTerm := func(paused bool) error {
				return terms.Within(ctx, base.ID, func(w terminology.Writer) error {
					termLanguage = w.Base().SourceLanguage
					if _, err := w.Add(ctx, terminology.Draft{Source: "Tokyo", Target: "东京"}, 0, "synthetic"); err != nil {
						return err
					}
					if err := w.Touch(ctx); err != nil {
						return err
					}
					if paused {
						return pause()
					}
					return nil
				})
			}
			firstDone, secondDone := make(chan error, 1), make(chan error, 1)
			go func() {
				if termFirst {
					firstDone <- writeTerm(true)
					return
				}
				firstDone <- projects.WithinWork(ctx, work.ID, func(w project.WorkWriter) error {
					value := w.Work()
					value.SourceLanguage = "en"
					if _, err := w.Store(ctx, value); err != nil {
						return err
					}
					return pause()
				})
			}()
			select {
			case <-reached:
			case err := <-firstDone:
				t.Fatal("first transaction did not reach its uncommitted write", err)
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
			go func() {
				if !termFirst {
					secondDone <- writeTerm(false)
					return
				}
				language := "en"
				_, err := config.EditWork(ctx, project.WorkEdit{ID: work.ID, Name: work.Name, SourceLanguage: &language, ExpectedVersion: work.Version})
				secondDone <- err
			}()
			// Observe an actual PostgreSQL lock wait, not a timing assumption about goroutines.
			for {
				select {
				case err := <-secondDone:
					t.Fatal("concurrent write bypassed the owning work lock", err)
				default:
				}
				var waiting bool
				if err := observer.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM pg_stat_activity WHERE datname=current_database() AND application_name='poncis-term-language-boundary' AND wait_event_type='Lock')`).Scan(&waiting); err != nil {
					t.Fatal(err)
				}
				if waiting {
					break
				}
				select {
				case <-ctx.Done():
					t.Fatal(ctx.Err())
				case <-time.After(5 * time.Millisecond):
				}
			}
			close(release)
			if err := <-firstDone; err != nil {
				t.Fatal("first transaction did not commit", err)
			}
			err = <-secondDone
			wantLanguage := "en"
			if termFirst {
				wantLanguage = "ja"
				var failure *biz.Error
				if !errors.As(err, &failure) || failure.Code != biz.CodeInvalid {
					t.Fatal("populated work accepted a concurrent language change", err)
				}
			} else if err != nil {
				t.Fatal("term write did not resume after language commit", err)
			}
			var language string
			var count int
			if err := observer.QueryRow(ctx, `SELECT source_language,(SELECT count(*) FROM terms WHERE term_base_id=$2) FROM project_sets WHERE id=$1`, work.ID, base.ID).Scan(&language, &count); err != nil || language != wantLanguage || termLanguage != wantLanguage || count != 1 {
				t.Fatal("term writer and work language disagree or first term was lost", language, termLanguage, count, err)
			}
		})
	}
}
