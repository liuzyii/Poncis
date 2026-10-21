package data_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"

	"poncis/backend/internal/biz"
	"poncis/backend/internal/biz/automation"
	"poncis/backend/internal/biz/iam"
	"poncis/backend/internal/biz/project"
	"poncis/backend/internal/biz/terminology"
	"poncis/backend/internal/data/postgres"
	automationdata "poncis/backend/internal/data/postgres/automation"
	iamdata "poncis/backend/internal/data/postgres/iam"
	projectdata "poncis/backend/internal/data/postgres/project"
	terminologydata "poncis/backend/internal/data/postgres/terminology"
	redisdata "poncis/backend/internal/data/redis"
)

func verifyTermInputIndependentProof(t *testing.T, ctx context.Context, pool *pgxpool.Pool) {
	t.Helper()
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, query, args...); err != nil {
			t.Fatal(err)
		}
	}
	team, set, chapter, pageID := fixtureID(), fixtureID(), fixtureID(), fixtureID()
	exec(`INSERT INTO team(id,name) VALUES($1,'term proof team')`, team)
	seedWork(t, ctx, pool, set, team, "term proof work", "ja", "zh-CN")
	exec(`INSERT INTO project(id,project_set_id,name) VALUES($1,$2,'term proof chapter')`, chapter, set)
	exec(`INSERT INTO page(id,project_id,name,display_name,kind) VALUES($1,$2,'terms.png','terms','image')`, pageID, chapter)
	both, cleared, sourceOnly, proofOnly, blank := fixtureID(), fixtureID(), fixtureID(), fixtureID(), fixtureID()
	exec(`INSERT INTO source(id,page_id,"order",raw) VALUES
($1,$6,1,'Tokyo'),($2,$6,2,'Kyoto'),($3,$6,3,'Nara'),($4,$6,4,'Osaka'),($5,$6,5,'')`, both, cleared, sourceOnly, proofOnly, blank, pageID)
	exec(`INSERT INTO translation(id,source_id,content) VALUES
($1,$4,'东京译文'),($2,$5,'京都译文'),($3,$6,'无原文译文')`, fixtureID(), fixtureID(), fixtureID(), both, cleared, blank)
	oldProof, latestProof := fixtureID(), fixtureID()
	exec(`INSERT INTO proof(id,source_id,content) VALUES
($1,$6,'东京校对'),($2,$7,'旧京都校对'),($3,$7,''),($4,$8,'大阪校对'),($5,$9,'无原文校对')`, fixtureID(), oldProof, latestProof, fixtureID(), fixtureID(), both, cleared, proofOnly, blank)
	var input automation.TermExtractionInput
	queue, err := river.NewClient(riverpgxv5.New(pool), &river.Config{Schema: "app"})
	if err != nil {
		t.Fatal(err)
	}
	// This input read never contacts the output cache; the repository still uses its real constructor.
	memory := redisdata.New("127.0.0.1:56380", "")
	t.Cleanup(func() { _ = memory.Close() })
	outputs, err := redisdata.NewTermResults(memory, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	repository, err := automationdata.NewTermTaskRepository(pool, queue, outputs)
	if err != nil {
		t.Fatal(err)
	}
	err = repository.Within(ctx, func(w automation.TermTaskWriter) error {
		var err error
		input, err = w.TermInput(ctx, chapter)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	want := []automation.TermPair{
		{Source: "Tokyo", Target: "东京译文", Proof: "东京校对"},
		{Source: "Kyoto", Target: "京都译文"},
		{Source: "Nara"},
		{Source: "Osaka", Proof: "大阪校对"},
	}
	if !slices.Equal(input.Pairs, want) || input.Existing.BaseID == 0 {
		t.Fatalf("term evidence lost independent current texts, revived an old proof, or omitted a saved original: %+v", input)
	}
}

func verifyTerminology(t *testing.T, ctx context.Context, pool *pgxpool.Pool) {
	t.Helper()
	repo, err := terminologydata.NewTermRepository(pool)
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
	exec(`INSERT INTO usr(id,name,email,password_hash) VALUES($1,'term author','term-author@example.invalid','synthetic')`, user)
	exec(`INSERT INTO team(id,name) VALUES($1,'term team'),($2,'foreign term team')`, team, foreignTeam)
	// A work and its single term base are created together; the deferred trigger refuses a work
	// that is committed without one.
	if err := postgres.InTx(ctx, pool, func(tx postgres.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO project_set(id,team_id,name,source_language,target_language) VALUES($1,$2,'term work','ja','zh-CN'),($3,$4,'foreign work','ja','zh-TW')`, set, team, foreignSet, foreignTeam); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `INSERT INTO term_base(id,project_set_id) VALUES($1,$2),($3,$4)`, fixtureID(), set, fixtureID(), foreignSet)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	exec(`INSERT INTO project(id,project_set_id,name) VALUES($1,$3,'chapter one'),($2,$3,'chapter two')`, chapter, otherChapter, set)
	exec(`INSERT INTO role(id,team_id,name,management_level) VALUES($1,$2,'term reader',20)`, role, team)
	exec(`INSERT INTO membership(id,user_id,team_id,role_id) VALUES($1,$2,$3,$4)`, member, user, team, role)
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
	readVersion := func() int64 {
		t.Helper()
		var version int64
		if err := pool.QueryRow(ctx, `SELECT version FROM term_base WHERE id=$1`, base.ID).Scan(&version); err != nil {
			t.Fatal(err)
		}
		return version
	}
	initial := readVersion()
	one, err := service.Add(ctx, actor, terminology.AddCommand{BaseID: base.ID, SourceProjectID: chapter, Draft: terminology.Draft{Source: "東京", Target: "东京", Tip: "human", Type: 999}})
	if err != nil || one.CreatedBy == nil || *one.CreatedBy != user || one.CreatorName != actor.Name || one.CreatedAt.IsZero() || one.SourceProjectName != "chapter one" {
		t.Fatal("defaults or real creator missing", err, one)
	}
	if version := readVersion(); version != initial+1 {
		t.Fatal("manual command did not advance the bank once")
	}
	_, err = service.Add(ctx, actor, terminology.AddCommand{BaseID: base.ID, Draft: terminology.Draft{Source: "東京", Target: "東京都", Type: 999}})
	deny(err, biz.CodeConflict)
	if version := readVersion(); version != initial+1 {
		t.Fatal("duplicate committed a partial revision")
	}
	// Saving the same natural key appends a new record instead of rewriting the old one.
	stored, err := service.Edit(ctx, biz.Actor{ID: user, Name: "new byline"}, terminology.EditCommand{ID: one.ID, Draft: terminology.Draft{Source: "東京", Target: "東京", Tip: "updated", Type: 999}})
	if err != nil || stored.ID == one.ID || stored.CreatedBy == nil || *stored.CreatedBy != user || stored.CreatorName != "new byline" || stored.SourceProjectName != one.SourceProjectName || stored.CreatedAt.Before(one.CreatedAt) {
		t.Fatal("append did not keep immutable metadata", err, stored)
	}
	// The previous identifier is no longer the current token, and its body was never rewritten.
	_, err = repo.Term(ctx, one.ID)
	deny(err, biz.CodeNotFound)
	_, err = service.Edit(ctx, actor, terminology.EditCommand{ID: one.ID, Draft: terminology.Draft{Source: "東京", Target: "stale", Type: 999}})
	deny(err, biz.CodeNotFound)
	var previousTarget string
	if err := pool.QueryRow(ctx, `SELECT target FROM term WHERE id=$1`, one.ID).Scan(&previousTarget); err != nil || previousTarget != one.Target {
		t.Fatal("append rewrote the previous record", previousTarget, err)
	}
	var groupRows int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM term WHERE term_base_id=$1 AND source='東京'`, base.ID).Scan(&groupRows); err != nil || groupRows != 2 {
		t.Fatal("append did not keep both saved records", groupRows, err)
	}
	storedHistory, err := service.History(ctx, stored.ID)
	if err != nil || len(storedHistory) != 2 || storedHistory[0].ID != one.ID || storedHistory[1].ID != stored.ID {
		t.Fatal("history did not return the natural group oldest first", err, storedHistory)
	}
	var merged terminology.MergeResult
	err = repo.Within(ctx, base.ID, actor.ID, func(w terminology.Writer) error {
		var err error
		merged, err = terminology.Merge(ctx, w, []terminology.Draft{{Source: "東京", Target: "东京", Type: 999}, {Source: "大阪", Target: "大阪", Type: 999}, {Source: "大阪", Target: "大阪", Type: 999}}, otherChapter)
		return err
	})
	if err != nil || len(merged.Added) != 1 || len(merged.Conflicts) != 1 || merged.Existed != 1 || merged.Added[0].SourceProjectName != "chapter two" {
		t.Fatal("atomic merge contract", err)
	}
	aiHistory, err := service.History(ctx, merged.Added[0].ID)
	if err != nil || len(aiHistory) != 1 || aiHistory[0].CreatorName != "AI" || aiHistory[0].CreatedBy == nil || *aiHistory[0].CreatedBy != user {
		t.Fatal("automation did not use the shared record path or lost its actor", err, aiHistory)
	}
	if version := readVersion(); version != initial+3 {
		t.Fatal("merge emitted per-term revisions")
	}
	err = repo.Within(ctx, base.ID, actor.ID, func(w terminology.Writer) error {
		_, err := terminology.Merge(ctx, w, []terminology.Draft{{Source: "京都", Target: "京都", Type: 999}, {Source: "", Target: "invalid", Type: 999}}, chapter)
		return err
	})
	deny(err, biz.CodeInvalid)
	all, err := service.Terms(ctx, base.ID, terminology.Query{Limit: 500})
	if err != nil || len(all) != 2 {
		t.Fatal("invalid merge did not roll back additions", err)
	}
	if version := readVersion(); version != initial+3 {
		t.Fatal("failed merge advanced the bank")
	}
	stamp := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	// Equal creation times are provided at INSERT: creation times are immutable saved values.
	exec(`INSERT INTO term(id,term_base_id,source,target,created_by,creator_name,created_at,type) VALUES($1,$3,'游标甲','甲',$5,'fixture',$4,999),($2,$3,'游标乙','乙',$5,'fixture',$4,999)`, fixtureID(), fixtureID(), base.ID, stamp.AddDate(10, 0, 0).UnixMilli(), user)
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
	contextValue, err := service.Context(ctx, chapter)
	if err != nil || contextValue.Base.ID != base.ID || contextValue.Terms == nil || len(contextValue.Terms) == 0 {
		t.Fatal("shared bank context did not return the current bank and terms", err)
	}
	_, err = service.Context(ctx, fixtureID())
	deny(err, biz.CodeNotFound)
	accessRepo, err := iamdata.NewAccessRepository(pool)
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
	deny(access.RequireTeamMember(ctx, actor, scope, iam.ReadPage), biz.CodeForbidden)
	exec(`INSERT INTO role_permission(role_id,permission) VALUES($1,$2)`, role, iam.ReadPage)
	if err := access.RequireTeamMember(ctx, actor, scope, iam.ReadPage); err != nil {
		t.Fatal(err)
	}
	exec(`UPDATE membership SET active=false WHERE id=$1`, member)
	deny(access.RequireTeamMember(ctx, actor, iam.Scope{Kind: "team", ID: team}, ""), biz.CodeForbidden)
	foreignBase, err := repo.BaseForSet(ctx, foreignSet)
	if err != nil {
		t.Fatal(err)
	}
	// The same source in another bank is a different natural group and must survive a delete here.
	twin, err := service.Add(ctx, actor, terminology.AddCommand{BaseID: foreignBase.ID, Draft: terminology.Draft{Source: "東京", Target: "同文异组", Type: 999}})
	if err != nil {
		t.Fatal(err)
	}
	removed, err := service.Edit(ctx, actor, terminology.EditCommand{ID: stored.ID, Remove: true})
	if err != nil || removed.ID != stored.ID {
		t.Fatal("delete response lost removed term identity", err)
	}
	_, err = repo.Term(ctx, stored.ID)
	deny(err, biz.CodeNotFound)
	_, err = service.History(ctx, stored.ID)
	deny(err, biz.CodeNotFound)
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM term WHERE term_base_id=$1 AND source='東京'`, base.ID).Scan(&groupRows); err != nil || groupRows != 0 {
		t.Fatal("term deletion left records of the natural group behind", groupRows, err)
	}
	if retained, err := repo.Term(ctx, twin.ID); err != nil || retained.ID != twin.ID || retained.Target != "同文异组" {
		t.Fatal("deleting one bank's group changed another bank's same source", retained, err)
	}
	verifyTermHistory(t, ctx, pool, repo, service, base.ID, actor)
	verifyTermLatestFive(t, ctx, pool, repo, service, base.ID, foreignBase.ID, actor)
	t.Run("a changed source replaces the whole natural group", func(t *testing.T) {
		original, err := service.Add(ctx, actor, terminology.AddCommand{BaseID: base.ID, Draft: terminology.Draft{Source: "旧原文", Target: "旧译", Type: 999}})
		if err != nil {
			t.Fatal(err)
		}
		renamed, err := service.Edit(ctx, actor, terminology.EditCommand{ID: original.ID, Draft: terminology.Draft{Source: "新原文", Target: "新译", Type: 999}})
		if err != nil || renamed.ID == original.ID || renamed.Source != "新原文" || renamed.Target != "新译" {
			t.Fatal("renaming did not append the new natural group", err, renamed)
		}
		var oldRows int
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM term WHERE term_base_id=$1 AND source='旧原文'`, base.ID).Scan(&oldRows); err != nil || oldRows != 0 {
			t.Fatal("renaming left the old natural group behind", oldRows, err)
		}
		history, err := service.History(ctx, renamed.ID)
		if err != nil || len(history) != 1 || history[0].Source != "新原文" {
			t.Fatal("new natural group did not start a clean history", err, history)
		}
		// A source that is already current in the bank can never be taken over silently.
		_, err = service.Edit(ctx, actor, terminology.EditCommand{ID: renamed.ID, Draft: terminology.Draft{Source: "游标甲", Target: "冒名", Type: 999}})
		deny(err, biz.CodeConflict)
		_, err = repo.Term(ctx, renamed.ID)
		if err != nil {
			t.Fatal("conflicting rename changed the current record", err)
		}
	})
	unspecified, err := service.Add(ctx, actor, terminology.AddCommand{BaseID: foreignBase.ID, Draft: terminology.Draft{Source: " 語 ", Target: " 字 ", Type: 999}})
	if err != nil || unspecified.SourceProjectName != "" {
		t.Fatal("zero-chapter base should remain editable", err)
	}
	t.Run("chapter provenance is scoped and survives chapter changes", func(t *testing.T) {
		exec := func(query string, args ...any) {
			t.Helper()
			if _, err := pool.Exec(ctx, query, args...); err != nil {
				t.Fatal(err)
			}
		}
		for _, source := range []int64{chapter, fixtureID()} {
			_, err := service.Add(ctx, actor, terminology.AddCommand{BaseID: foreignBase.ID, SourceProjectID: source, Draft: terminology.Draft{Source: "出典", Type: 999}})
			deny(err, biz.CodeInvalid)
		}
		chapterID := fixtureID()
		exec(`INSERT INTO project(id,project_set_id,name) VALUES($1,$2,'第 40 话')`, chapterID, set)
		term, err := service.Add(ctx, actor, terminology.AddCommand{BaseID: base.ID, SourceProjectID: chapterID, Draft: terminology.Draft{Source: "出典", Target: "出处", Type: 999}})
		if err != nil || term.SourceProjectName != "第 40 话" {
			t.Fatal("manual creation did not capture the selected chapter", term, err)
		}
		exec(`UPDATE project SET name='renamed chapter' WHERE id=$1`, chapterID)
		// A stored term keeps its captured provenance even after the chapter identity disappears.
		exec(`DELETE FROM project WHERE id=$1`, chapterID)
		retained, err := repo.Term(ctx, term.ID)
		if err != nil || retained.ID != term.ID || retained.Source != term.Source || retained.Target != term.Target || retained.SourceProjectName != term.SourceProjectName || !retained.CreatedAt.Equal(term.CreatedAt) {
			t.Fatal("renaming or deleting a chapter changed its shared term provenance", retained, err)
		}
	})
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
	projects, err := projectdata.NewProjectRepository(pool)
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
	terms, err := terminologydata.NewTermRepository(pool)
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
			writeTerm := func(paused bool) error {
				return terms.Within(ctx, base.ID, 0, func(w terminology.Writer) error {
					if _, err := w.Add(ctx, terminology.Draft{Source: "Tokyo", Target: "东京", Type: 999}, "synthetic", ""); err != nil {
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
			if err := observer.QueryRow(ctx, `SELECT source_language,(SELECT count(*) FROM term WHERE term_base_id=$2) FROM project_set WHERE id=$1`, work.ID, base.ID).Scan(&language, &count); err != nil || language != wantLanguage || count != 1 {
				t.Fatal("work language changed past the first saved term or the first term was lost", language, count, err)
			}
		})
	}
}

// verifyTermLatestFive saves one natural group seven times. The contract keeps only the newest
// five records, and the latest saved value (here an intentionally empty target) must remain the
// current term. The same source in another bank is a different natural group and must survive the
// pruning statement unchanged.
func verifyTermLatestFive(t *testing.T, ctx context.Context, pool *pgxpool.Pool, repo *terminologydata.TermRepository, service *terminology.Service, baseID, foreignBaseID int64, actor biz.Actor) {
	t.Helper()
	const source = "剪枝七"
	twin, err := service.Add(ctx, actor, terminology.AddCommand{BaseID: foreignBaseID, Draft: terminology.Draft{Source: source, Target: "外部保留", Type: 999}})
	if err != nil {
		t.Fatal(err)
	}
	current, err := service.Add(ctx, actor, terminology.AddCommand{BaseID: baseID, Draft: terminology.Draft{Source: source, Target: "初版", Type: 999}})
	if err != nil {
		t.Fatal(err)
	}
	for save, target := range []string{"二版", "三版", "四版", "五版", "六版", ""} {
		next, err := service.Edit(ctx, actor, terminology.EditCommand{
			ID:    current.ID,
			Draft: terminology.Draft{Source: source, Target: target, Tip: fmt.Sprintf("save %d", save+2), Type: 999},
		})
		if err != nil || next.ID == current.ID || next.Source != source || next.Target != target {
			t.Fatalf("save %d did not append a new record of the natural group: %+v %v", save+2, next, err)
		}
		current = next
	}
	var count int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM term WHERE term_base_id=$1 AND source=$2`, baseID, source).Scan(&count); err != nil || count != 5 {
		t.Fatal("seven saves did not retain exactly five records of the natural group", count, err)
	}
	var twinCount int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM term WHERE term_base_id=$1 AND source=$2`, foreignBaseID, source).Scan(&twinCount); err != nil || twinCount != 1 {
		t.Fatal("pruning one bank changed another bank's same source", twinCount, err)
	}
	stored, err := repo.Term(ctx, current.ID)
	if err != nil || stored.ID != current.ID || stored.Source != source || stored.Target != "" {
		t.Fatal("empty latest target is not the current term", stored, err)
	}
	terms, err := service.Terms(ctx, baseID, terminology.Query{Limit: 500})
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, term := range terms {
		if term.Source != source {
			continue
		}
		found = true
		if term.ID != current.ID || term.Target != "" {
			t.Fatal("current list fell back to an older non-empty target", term)
		}
	}
	if !found {
		t.Fatal("current term missing from the shared bank list")
	}
	history, err := service.History(ctx, current.ID)
	if err != nil || len(history) != 5 || history[len(history)-1].ID != current.ID || history[len(history)-1].Target != "" {
		t.Fatal("pruned history does not end with the empty current record", history, err)
	}
	retained, err := repo.Term(ctx, twin.ID)
	if err != nil || retained.ID != twin.ID || retained.Target != "外部保留" {
		t.Fatal("pruning one bank deleted the other bank's same source", retained, err)
	}
}
