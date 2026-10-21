package editing

import "context"

// Repository owns one atomic editing write. The implementation resolves the actor once, commits
// once on success, and rolls back on error or panic. It never reauthorizes the actor.
type Repository interface {
	Reader
	Within(context.Context, int64, func(Writer) error) error
	// A save verifies the complete click's ownership before locking client-selected pages.
	WithinSave(context.Context, int64, SaveCommand, func(SaveWriter) (SaveResult, error)) (SaveResult, error)
}

// Writer is valid only inside Within. Loading serializes page and source changes in that order.
// Store appends a saved record and writes the project notification together with it; an earlier
// record is never rewritten. No driver, query, or transaction handle escapes this interface.
type Writer interface {
	SourceWriter
	TextWriter
	TranslationRecord(context.Context, int64, int64) (Translation, error)
	ProofRecord(context.Context, int64, int64) (Proof, error)
	LockChapter(context.Context, int64) (bool, error)
	Asset(context.Context, int64, int64) (AssetReference, error)
	PageCount(context.Context, int64) (int, error)
	CreatePage(context.Context, PageDraft) (Page, error)
	StorePage(context.Context, Page) (Page, error)
	DeletePage(context.Context, Page) error
	ReplacePageAsset(context.Context, PageState, AssetReference) (Page, error)
	LockComment(context.Context, int64) (Comment, error)
	CreateComment(context.Context, Source, string, int64) (Comment, error)
	StoreComment(context.Context, Comment, bool) (Comment, error)
}

// TextWriter appends independent saved translation and proofreading records.
type TextWriter interface {
	Store(context.Context, Translation) (Translation, error)
	StoreProof(context.Context, Proof) (Proof, error)
}

// SourceWriter reads and stores original attributes inside one transaction. The business command
// settles the complete page layout through SetSourceOrder after insertion, deletion or reordering.
type SourceWriter interface {
	SourceCreator
	LoadSource(context.Context, int64) (SourcePage, error)
	StoreSource(context.Context, Source) (Source, error)
	DeleteSource(context.Context, Source) error
}
