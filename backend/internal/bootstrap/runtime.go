// Package bootstrap is the composition root; it assembles process dependencies from configuration.
package bootstrap

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"time"

	"poncis/backend/internal/biz/automation"
	"poncis/backend/internal/biz/delivery"
	"poncis/backend/internal/conf"
	"poncis/backend/internal/data"
	"poncis/backend/internal/data/llm"
	"poncis/backend/internal/data/postgres"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"
)

type Runtime struct {
	db             *pgxpool.Pool
	config         conf.Config
	queue          *river.Client[pgx.Tx]
	assets         *delivery.AssetService
	automation     *automation.Service
	termExtraction *automation.TermExtractionService
	textChecks     *automation.CheckService
	exports        *delivery.ExportService
	events         *postgres.Bus
	store          delivery.ObjectStore
}

func New(db *pgxpool.Pool, cfg conf.Config, store delivery.ObjectStore, model *llm.OpenAIClient, worker bool) (*Runtime, error) {
	if db == nil {
		return nil, errors.New("runtime requires a database pool")
	}
	workers := river.NewWorkers()
	prefillWorker := &data.PrefillWorker{}
	analysisWorker := &data.AnalysisWorker{}
	analysisBatchWorker := &data.AnalysisBatchWorker{}
	prefillBatchWorker := &data.PrefillBatchWorker{}
	exportWorker := &data.ExportWorker{}
	exportCleanupWorker := &data.ExportCleanupWorker{}
	river.AddWorker(workers, prefillWorker)
	river.AddWorker(workers, analysisWorker)
	river.AddWorker(workers, analysisBatchWorker)
	river.AddWorker(workers, prefillBatchWorker)
	river.AddWorker(workers, exportWorker)
	river.AddWorker(workers, exportCleanupWorker)
	queueConfig := &river.Config{Schema: cfg.DBSchema, Workers: workers, Logger: slog.Default(), JobTimeout: 5 * time.Minute, RescueStuckJobsAfter: 10 * time.Minute, SoftStopTimeout: 90 * time.Second, ReindexerIndexNames: []string{}}
	if worker {
		queueConfig.Queues = map[string]river.QueueConfig{river.QueueDefault: {MaxWorkers: cfg.WorkerConcurrency}}
	}
	queue, err := river.NewClient(riverpgxv5.New(db), queueConfig)
	if err != nil {
		return nil, err
	}
	assetRecords, err := data.NewDeliveryRepository(db, queue)
	if err != nil {
		return nil, err
	}
	location := delivery.ObjectRef{Region: cfg.OSSRegion, Bucket: cfg.OSSBucket}
	if cfg.StorageProvider == "local" {
		location = delivery.ObjectRef{Region: "local", Bucket: "local"}
	}
	options := delivery.AssetOptions{Location: location, FilePrefix: cfg.FilePrefix, OutputPrefix: cfg.OutputPrefix, CoverStyle: cfg.CoverStyle, UploadLimit: cfg.UploadLimit, URLTTL: time.Duration(cfg.URLTTL) * time.Second}
	assets, err := delivery.NewAssetService(assetRecords, store, options)
	if err != nil {
		return nil, err
	}
	exports, err := delivery.NewExportService(assetRecords, store, options)
	if err != nil {
		return nil, err
	}
	automationRecords, err := data.NewAutomationRepository(db, queue)
	if err != nil {
		return nil, err
	}
	var analyzer automation.PageAnalyzer
	var generator automation.TranslationGenerator
	var extractor automation.TermExtractor
	var checker automation.TextChecker
	if model != nil {
		analyzer = model
		generator = model
		extractor = model
		checker = model
	}
	assisted, err := automation.NewService(automationRecords, store, analyzer, generator)
	if err != nil {
		return nil, err
	}
	termExtraction, err := automation.NewTermExtractionService(automationRecords, extractor)
	if err != nil {
		return nil, err
	}
	checkRecords, err := data.NewCheckRepository(db)
	if err != nil {
		return nil, err
	}
	checks, err := automation.NewCheckService(checkRecords, checker)
	if err != nil {
		return nil, err
	}
	prefillWorker.Service = assisted
	analysisWorker.Service = assisted
	analysisBatchWorker.Service = assisted
	prefillBatchWorker.Service = assisted
	exportWorker.Service = exports
	exportCleanupWorker.Service = exports
	return &Runtime{
		db: db, config: cfg, queue: queue, store: store,
		assets: assets, exports: exports, events: postgres.NewBus(),
		automation: assisted, termExtraction: termExtraction, textChecks: checks,
	}, nil
}
func (r *Runtime) ServeEvents(ctx context.Context) {
	go func() {
		if err := r.events.Run(ctx, r.db); err != nil && ctx.Err() == nil {
			slog.Error("notification listener stopped", "error", err)
		}
	}()
	postgres.EventDispatcher(ctx, r.db)
}

type Heartbeat struct {
	UpdatedAt time.Time `json:"updated_at"`
	Healthy   bool      `json:"healthy"`
}

func (r *Runtime) Worker(ctx context.Context) error {
	if err := r.queue.Start(ctx); err != nil {
		return err
	}
	ticker := time.NewTicker(10 * time.Second)
	defer ticker.Stop()
	beat := func() error {
		pingCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
		defer cancel()
		if err := postgres.Ready(pingCtx, r.db, r.config.DBSchema); err != nil {
			return err
		}
		return writeHeartbeat(r.config.HeartbeatFile)
	}
	if err := beat(); err != nil {
		_ = r.stopQueue(true)
		return err
	}
	for {
		select {
		case <-ctx.Done():
			return r.stopQueue(false)
		case <-r.queue.Stopped():
			return nil
		case <-ticker.C:
			if err := beat(); err != nil && ctx.Err() == nil {
				slog.Error("worker heartbeat failed", "error", err)
			}
		}
	}
}

// stopQueue always bounds shutdown, including failure before the first heartbeat.
func (r *Runtime) stopQueue(immediate bool) error {
	if !immediate {
		ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
		err := r.queue.Stop(ctx)
		cancel()
		if err == nil {
			return nil
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	return r.queue.StopAndCancel(ctx)
}

func writeHeartbeat(path string) error {
	raw, err := json.Marshal(Heartbeat{UpdatedAt: time.Now().UTC(), Healthy: true})
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".poncis-heartbeat-*")
	if err != nil {
		return err
	}
	defer func() { _ = f.Close(); _ = os.Remove(f.Name()) }()
	if _, err = f.Write(raw); err != nil {
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}
func CheckHeartbeat(path string, maxAge time.Duration) error {
	raw, e := os.ReadFile(path)
	if e != nil {
		return e
	}
	var beat Heartbeat
	if e = json.Unmarshal(raw, &beat); e != nil {
		return e
	}
	age := time.Since(beat.UpdatedAt)
	if !beat.Healthy || age < 0 || age > maxAge {
		return errors.New("worker heartbeat stale or unhealthy")
	}
	return nil
}
