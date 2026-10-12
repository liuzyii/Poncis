package editing

import "context"

// Repository owns one atomic editing write. The implementation binds actor attribution,
// commits once on success, and rolls back on error or panic. It never reauthorizes the actor.
type Repository interface {
	Reader
	Within(context.Context, int64, func(Writer) error) error
}

// Writer is valid only inside Within. Loading serializes page/version/source/current-row
// changes in that order. Store writes current text, immutable history and outbox atomically.
// No driver, query, or transaction handle escapes this interface.
type Writer interface {
	SourceWriter
	CurrentWriter
	LoadForTranslation(context.Context, int64) (Pair, error)
	StoreProofreading(context.Context, Translation) (Translation, error)
	HistoryContent(context.Context, int64, int64) (string, error)
}

// CurrentWriter is the shared current-translation command port.
type CurrentWriter interface {
	LoadForSource(context.Context, int64, int64) (Pair, error)
	Store(context.Context, Translation) (Translation, error)
}

// SourceWriter stores the original, its history, affected proofreading and page structure
// atomically. CompactOrder renumbers surviving rows and records each changed row's history.
type SourceWriter interface {
	LoadSource(context.Context, int64) (SourcePage, error)
	StoreSource(context.Context, SourceChange) (Source, error)
}
