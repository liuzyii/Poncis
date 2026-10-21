package tasks

import (
	entsql "entgo.io/ent/dialect/sql"

	"poncis/backend/internal/data/postgres"
)

// Lifecycle times use one database clock and are stored as Unix milliseconds.
// A recovered delivery must retain its original start, and terminal transitions
// never update a finished receipt.
func taskStarted(update *entsql.UpdateBuilder) {
	update.Set("started_at", postgres.Call(postgres.Coalesce, postgres.Column("started_at"), postgres.Call(postgres.NowMillis)))
}
func MarkFinished(update *entsql.UpdateBuilder) {
	update.Set("finished_at", postgres.Call(postgres.NowMillis))
}
