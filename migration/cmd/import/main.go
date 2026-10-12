// import is an offline, one-time migration tool. It is never linked into the backend.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	"github.com/jackc/pgx/v5/pgxpool"

	"poncis/migration/internal/importer"
)

func main() {
	if e := run(); e != nil {
		fmt.Fprintln(os.Stderr, e)
		os.Exit(1)
	}
}
func run() error {
	directory := flag.String("input", "", "read-only Mongo JSON snapshot directory")
	manifest := flag.String("manifest", "", "migration manifest")
	reportDir := flag.String("report-dir", "", "new private archive/report directory")
	apply := flag.Bool("apply", false, "apply the verified plan atomically (default: dry run)")
	flag.Parse()
	if *directory == "" || *manifest == "" || *reportDir == "" {
		return fmt.Errorf("--input, --manifest and --report-dir are required")
	}
	if os.Getenv("MIGRATION_DATABASE_URL") == "" {
		return fmt.Errorf("MIGRATION_DATABASE_URL is required; pass credentials through the environment")
	}
	data, m, e := importer.Load(*directory, *manifest)
	if e != nil {
		return e
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	conf, e := pgxpool.ParseConfig(os.Getenv("MIGRATION_DATABASE_URL"))
	if e != nil {
		return fmt.Errorf("invalid database configuration")
	}
	conf.ConnConfig.RuntimeParams["search_path"] = "app,public"
	conf.MaxConns = 2
	db, e := pgxpool.NewWithConfig(ctx, conf)
	if e != nil {
		return e
	}
	defer db.Close()
	if e = db.Ping(ctx); e != nil {
		return fmt.Errorf("target database unavailable")
	}
	// Archive before any write. Raw password hashes and messages must never enter runtime APIs.
	if e = importer.Archive(*directory, *manifest, *reportDir); e != nil {
		return e
	}
	p, e := importer.Build(ctx, db, data, m)
	if e != nil {
		return e
	}
	if *apply {
		e = p.Apply(ctx)
	} else {
		e = p.Validate(ctx)
	}
	raw, encodeErr := json.MarshalIndent(p.Report, "", "  ")
	if encodeErr != nil {
		return encodeErr
	}
	if writeErr := os.WriteFile(filepath.Join(*reportDir, "report.json"), raw, 0600); writeErr != nil {
		return writeErr
	}
	if e != nil {
		return e
	}
	if p.Blocked() {
		return fmt.Errorf("blocking issues found; inspect report.json")
	}
	fmt.Printf("applied=%t; report=%s\n", p.Report.Applied, filepath.Join(*reportDir, "report.json"))
	return nil
}
