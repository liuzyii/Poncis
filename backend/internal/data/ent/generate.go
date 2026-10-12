package ent

// Keep only the row locks and SQL modifiers used by the persistence adapters.
// Database initialization stays in backend/db; generation never applies that schema.
//go:generate go run -mod=mod entgo.io/ent/cmd/ent generate --feature sql/lock,sql/modifier ./schema
