package bootstrap

import (
	"context"
	"log/slog"
	"os"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"poncis/backend/internal/biz/delivery"
	"poncis/backend/internal/biz/iam"
	"poncis/backend/internal/conf"
	"poncis/backend/internal/data/llm"
	"poncis/backend/internal/data/postgres"
	"poncis/backend/internal/data/storage"
)

// OpenRuntime owns the process dependencies. Its caller closes them after HTTP
// requests or workers have drained; New still supports an injected, borrowed pool.
func OpenRuntime(ctx context.Context, cfg conf.Config, worker bool) (runtime *Runtime, close func(), err error) {
	// Only HTTP initializes an empty schema. Workers start after server readiness.
	if !worker && cfg.InitDBUser != "" {
		initCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
		owner, openErr := postgres.OpenInit(initCtx, DatabaseOptions(cfg))
		if openErr != nil {
			cancel()
			return nil, nil, openErr
		}
		err = postgres.Initialize(initCtx, owner, DatabaseOptions(cfg))
		owner.Close()
		cancel()
		if err != nil {
			return nil, nil, err
		}
		slog.Info("Poncis database initialized")
	}
	// Initialization credentials never enter application assembly.
	cfg.InitDBUser, cfg.InitDBPassword = "", ""
	os.Unsetenv("DB_INIT_USER")
	os.Unsetenv("DB_INIT_PASSWORD")
	db, err := openDatabase(ctx, cfg)
	if err != nil {
		return nil, nil, err
	}
	defer func() {
		// Close on every unsuccessful assembly, including a constructor panic.
		if runtime == nil {
			db.Close()
		}
	}()
	if err = postgres.Ready(ctx, db, cfg.DBSchema); err != nil {
		return nil, nil, err
	}
	store, err := NewStorage(cfg, true)
	if err != nil {
		return nil, nil, err
	}
	model, err := llm.NewClient(ModelOptions(cfg))
	if err != nil {
		return nil, nil, err
	}
	runtime, err = New(db, cfg, store, model, worker)
	if err != nil {
		return nil, nil, err
	}
	return runtime, db.Close, nil
}

// OpenIdentity composes only the dependencies required by the local account CLI.
func OpenIdentity(ctx context.Context, cfg conf.Config) (*iam.IdentityService, func(), error) {
	db, err := openDatabase(ctx, cfg)
	if err != nil {
		return nil, nil, err
	}
	identity, err := NewIdentity(db, []byte(cfg.SessionSecret))
	if err != nil {
		db.Close()
		return nil, nil, err
	}
	return identity, db.Close, nil
}

func openDatabase(ctx context.Context, cfg conf.Config) (*pgxpool.Pool, error) {
	dbCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	return postgres.Open(dbCtx, DatabaseOptions(cfg))
}

// NewStorage is shared by runtime assembly and the storage-check CLI.
func NewStorage(cfg conf.Config, optional bool) (delivery.ObjectStore, error) {
	return storage.NewStorage(StorageOptions(cfg), optional)
}
