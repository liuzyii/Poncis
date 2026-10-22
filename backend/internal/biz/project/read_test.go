package project

import (
	"context"
	"testing"

	"poncis/backend/internal/biz"
)

type readFixture struct {
	works      []Work
	chapters   []Chapter
	work       Work
	chapter    Chapter
	worksQuery ListQuery
	recent     []RecentChapter
}

func (f *readFixture) Works(_ context.Context, query ListQuery) ([]Work, error) {
	f.worksQuery = query
	return f.works, nil
}
func (f *readFixture) Work(context.Context, int64) (Work, error) { return f.work, nil }
func (f *readFixture) Chapters(context.Context, ListQuery) ([]Chapter, error) {
	return f.chapters, nil
}
func (f *readFixture) Chapter(context.Context, int64) (Chapter, error) { return f.chapter, nil }
func (f *readFixture) Recent(context.Context, RecentQuery) ([]RecentChapter, error) {
	return f.recent, nil
}
func (f *readFixture) Statistics(context.Context, int64) (Statistics, error) {
	return Statistics{PageCount: 2}, nil
}

func TestProjectReadsRequireAViewerAndValidatePaging(t *testing.T) {
	service, err := NewService(&readFixture{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.Works(context.Background(), biz.Actor{}, 0, biz.Page{Limit: 10}); err == nil {
		t.Fatal("anonymous work list accepted")
	}
	if _, err := service.Chapters(context.Background(), biz.Actor{}, 0, biz.Page{Limit: 10}); err == nil {
		t.Fatal("anonymous chapter list accepted")
	}
	if _, err := service.Works(context.Background(), biz.Actor{ID: 7}, 0, biz.Page{}); err == nil {
		t.Fatal("invalid page accepted")
	}
}

func TestProjectReadsRequestOneExtraRowAndComposeChapterDetails(t *testing.T) {
	fixture := &readFixture{
		works:    []Work{{ID: 1}, {ID: 2}},
		chapters: []Chapter{{ID: 3}, {ID: 4}},
		chapter:  Chapter{ID: 3, ProjectSetID: 9},
		work:     Work{ID: 9, Name: "work"},
	}
	service, err := NewService(fixture)
	if err != nil {
		t.Fatal(err)
	}
	page := biz.Page{Limit: 1}
	if result, err := service.Works(context.Background(), biz.Actor{ID: 7}, 5, page); err != nil || len(result.Items) != 1 || fixture.worksQuery.Page.Limit != 2 {
		t.Fatal("work page did not request the extra row", result, fixture.worksQuery, err)
	}
	if result, err := service.Chapters(context.Background(), biz.Actor{ID: 7}, 5, page); err != nil || len(result.Items) != 1 {
		t.Fatal("chapter page", result, err)
	}
	details, err := service.Chapter(context.Background(), 3)
	if err != nil || details.Chapter.ID != 3 || details.Work.ID != 9 {
		t.Fatal("chapter details lost its work", details, err)
	}
	if _, err := service.Recent(context.Background(), biz.Actor{}, 5); err == nil {
		t.Fatal("anonymous recent list accepted")
	}
	if _, err := service.Recent(context.Background(), biz.Actor{ID: 7}, 0); err == nil {
		t.Fatal("recent list without a team accepted")
	}
}

var _ Reader = (*readFixture)(nil)
