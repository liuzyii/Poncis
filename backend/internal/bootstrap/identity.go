package bootstrap

import (
	"github.com/jackc/pgx/v5/pgxpool"

	"poncis/backend/internal/biz/iam"
	"poncis/backend/internal/data"
	"poncis/backend/internal/data/redisstore"
)

// NewIdentity composes the account use cases without exposing storage to HTTP or CLI.
func NewIdentity(db *pgxpool.Pool, secret []byte, memory *redisstore.Store) (*iam.IdentityService, error) {
	repository, err := data.NewIdentityRepository(db, memory)
	if err != nil {
		return nil, err
	}
	passwords, err := data.NewPasswordCodec()
	if err != nil {
		return nil, err
	}
	sessions, err := data.NewSessionCodec(secret)
	if err != nil {
		return nil, err
	}
	return iam.NewIdentityService(repository, passwords, sessions)
}
