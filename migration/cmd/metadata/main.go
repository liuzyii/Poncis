// metadata initializes the offline import evidence schema.
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"poncis/migration/internal/metadata"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run() error {
	if len(os.Args) < 2 || os.Args[1] != "init" {
		return fmt.Errorf("metadata init --runtime-role <role> required")
	}
	flags := flag.NewFlagSet("metadata", flag.ContinueOnError)
	role := flags.String("runtime-role", "", "online application role to exclude from evidence access")
	if err := flags.Parse(os.Args[2:]); err != nil {
		return err
	}
	if *role == "" {
		return fmt.Errorf("--runtime-role required")
	}
	dsn := os.Getenv("MIGRATION_DATABASE_URL")
	if dsn == "" {
		return fmt.Errorf("MIGRATION_DATABASE_URL required")
	}
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		return fmt.Errorf("invalid database configuration")
	}
	cfg.MaxConns = 1
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return err
	}
	defer pool.Close()
	return metadata.Initialize(ctx, pool, *role)
}
