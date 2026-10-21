package editing

import "context"

// Repository owns one atomic editing write. The implementation resolves the actor once, commits
// once on success, and rolls back on error or panic. It never reauthorizes the actor.
type Repository interface {
	Reader
	SaveRepository
	Within(context.Context, int64, func(Writer) error) error
}

// Writer is valid only inside Within. Loading serializes page and source changes in that order.
// Store appends a saved record and writes the project notification together with it; an earlier
// record is never rewritten. No driver, query, or transaction handle escapes this interface.
type Writer interface {
	SourceWriter
	TextWriter
	TranslationRecord(context.Context, int64, int64) (Translation, error)
	ProofRecord(context.Context, int64, int64) (Proof, error)
}

// TextWriter appends independent saved translation and proofreading records.
type TextWriter interface {
	Store(context.Context, Translation) (Translation, error)
	StoreProof(context.Context, Proof) (Proof, error)
}

// SourceWriter reads and stores original attributes inside one transaction. The business command
// settles the complete page layout through SetSourceOrder after insertion, deletion or reordering.
type SourceWriter interface {
	PageSources(context.Context, int64) ([]Source, error)
	SetSourceOrder(context.Context, int64, []int64) error
	LoadSource(context.Context, int64) (SourcePage, error)
	StoreSource(context.Context, Source) (Source, error)
	DeleteSource(context.Context, Source) error
}
