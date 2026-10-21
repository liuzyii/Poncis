package bootstrap

import (
	"github.com/jackc/pgx/v5/pgxpool"

	"poncis/backend/internal/biz/iam"
	iamdata "poncis/backend/internal/data/postgres/iam"
	redisdata "poncis/backend/internal/data/redis"
)

// NewIdentity composes the account use cases without exposing storage to HTTP or CLI.
func NewIdentity(db *pgxpool.Pool, secret []byte, memory *redisdata.Store) (*iam.IdentityService, error) {
	repository, err := iamdata.NewIdentityRepository(db, memory)
	if err != nil {
		return nil, err
	}
	passwords, err := iamdata.NewPasswordCodec()
	if err != nil {
		return nil, err
	}
	sessions, err := iamdata.NewSessionCodec(secret)
	if err != nil {
		return nil, err
	}
	return iam.NewIdentityService(repository, passwords, sessions)
}
