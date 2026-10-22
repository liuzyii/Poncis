package project

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"poncis/backend/internal/biz"
)

type creationWriterFixture struct {
	events  []string
	chapter Chapter
	err     error
}

func (f *creationWriterFixture) Create(_ context.Context, in ChapterDraft) (Chapter, error) {
	f.events = append(f.events, "create")
	f.chapter = Chapter{ID: 31, ProjectSetID: in.ProjectSetID, Name: in.Name, Description: in.Description, Status: "active"}
	return f.chapter, nil
}
func (f *creationWriterFixture) InitializeCreator(context.Context, int64, int64) error {
	f.events = append(f.events, "creator")
	return f.err
}
func (f *creationWriterFixture) Notify(context.Context, int64) error {
	f.events = append(f.events, "notify")
	return f.err
}

type creationRepositoryFixture struct {
	writer    *creationWriterFixture
	work      Work
	workCalls int
	scope     int64
	actor     int64
}

func (f *creationRepositoryFixture) CreateWork(_ context.Context, in WorkDraft) (Work, error) {
	f.workCalls++
	f.work = Work{ID: 41, TeamID: in.TeamID, Name: in.Name, Description: in.Description, SourceLanguage: in.SourceLanguage, TargetLanguage: in.TargetLanguage}
	return f.work, nil
}
func (f *creationRepositoryFixture) WithinCreation(_ context.Context, scope, actor int64, run func(CreationWriter) error) error {
	f.scope, f.actor = scope, actor
	return run(f.writer)
}

func TestCreationServiceValidatesBeforeWriting(t *testing.T) {
	repository := &creationRepositoryFixture{writer: &creationWriterFixture{}}
	service, err := NewCreationService(repository)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.CreateWork(context.Background(), WorkDraft{Name: "work"}); err == nil || repository.workCalls != 0 {
		t.Fatal("invalid work reached the repository")
	}
	work, err := service.CreateWork(context.Background(), WorkDraft{
		TeamID: 7, Name: "work", SourceLanguage: "ja", TargetLanguage: "zh-CN",
	})
	if err != nil || work.ID != 41 || repository.workCalls != 1 {
		t.Fatal("valid work was not created once", work, repository.workCalls, err)
	}
	if _, err := service.CreateChapter(context.Background(), biz.Actor{ID: 9}, ChapterDraft{}); err == nil || len(repository.writer.events) != 0 {
		t.Fatal("invalid chapter reached the transaction")
	}
}

func TestCreationServiceInitializesCreatorAndNotifiesInsideOneTransaction(t *testing.T) {
	writer := &creationWriterFixture{}
	repository := &creationRepositoryFixture{writer: writer}
	service, err := NewCreationService(repository)
	if err != nil {
		t.Fatal(err)
	}
	chapter, err := service.CreateChapter(context.Background(), biz.Actor{ID: 9}, ChapterDraft{ProjectSetID: 5, Name: "chapter"})
	if err != nil || chapter.ID != 31 || repository.scope != 5 || repository.actor != 9 ||
		!reflect.DeepEqual(writer.events, []string{"create", "creator", "notify"}) {
		t.Fatal("chapter creation ordering", chapter, repository.scope, repository.actor, writer.events, err)
	}

	writer.events, writer.err = nil, errors.New("creator write failed")
	if _, err := service.CreateChapter(context.Background(), biz.Actor{ID: 9}, ChapterDraft{ProjectSetID: 5, Name: "chapter"}); !errors.Is(err, writer.err) || !reflect.DeepEqual(writer.events, []string{"create", "creator"}) {
		t.Fatal("failed transaction continued after creator write", writer.events, err)
	}
}
