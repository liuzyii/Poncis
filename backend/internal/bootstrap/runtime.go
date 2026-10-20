// Package bootstrap is the composition root; it assembles process dependencies from configuration.
package bootstrap

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"poncis/backend/internal/biz/automation"
	"poncis/backend/internal/biz/delivery"
	"poncis/backend/internal/biz/tasks"
	"poncis/backend/internal/conf"
	"poncis/backend/internal/data"
	"poncis/backend/internal/data/llm"
	"poncis/backend/internal/data/postgres"
	"poncis/backend/internal/data/redisstore"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"
	// Register the optional standard image decoders at process assembly.
	_ "golang.org/x/image/bmp"
	_ "golang.org/x/image/webp"
)

type Runtime struct {
	db              *pgxpool.Pool
	memory          *redisstore.Store
	config          conf.Config
	queue           *river.Client[pgx.Tx]
	assets          *delivery.AssetService
	automation      *automation.Service
	termExtraction  *automation.TermExtractionService
	termTasks       *automation.TermTaskService
	tasks           *tasks.Service
	textChecks      *automation.CheckService
	exports         *delivery.ExportService
	events          *postgres.Bus
	prefillResults  *data.PrefillResults
	analysisResults *data.TaskResults[automation.AnalysisTask]
	store           delivery.ObjectStore
}

func New(db *pgxpool.Pool, cfg conf.Config, store delivery.ObjectStore, model *llm.OpenAIClient, worker bool, memory *redisstore.Store) (*Runtime, error) {
	if db == nil || memory == nil {
		return nil, errors.New("runtime requires database and shared memory adapters")
	}
	workers := river.NewWorkers()
	prefillWorker := &data.PrefillWorker{}
	analysisWorker := &data.AnalysisWorker{}
	exportWorker := &data.ExportWorker{}
	termWorker := &data.TermTasksWorker{}
	exportCleanupWorker := &data.ExportCleanupWorker{}
	taskWorker := &data.TaskWorker{DB: db}
	river.AddWorker(workers, prefillWorker)
	river.AddWorker(workers, analysisWorker)
	river.AddWorker(workers, exportWorker)
	river.AddWorker(workers, exportCleanupWorker)
	river.AddWorker(workers, termWorker)
	river.AddWorker(workers, taskWorker)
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
	options := delivery.AssetOptions{FilePrefix: cfg.FilePrefix, OutputPrefix: cfg.OutputPrefix, UploadLimit: cfg.UploadLimit, URLTTL: time.Duration(cfg.URLTTL) * time.Second}
	assets, err := delivery.NewAssetService(assetRecords, store, options)
	if err != nil {
		return nil, err
	}
	exports, err := delivery.NewExportService(assetRecords, store, data.NewExportBuffer, options)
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
	results, err := data.NewPrefillResults(memory, cfg.TaskResultTTL)
	if err != nil {
		return nil, err
	}
	analysisResults, err := data.NewAnalysisResults(memory, cfg.TaskResultTTL)
	if err != nil {
		return nil, err
	}
	assisted, err := automation.NewService(automationRecords, store, analyzer, generator, automation.ResultStores{Analysis: analysisResults, Prefill: results})
	if err != nil {
		return nil, err
	}
	termExtraction, err := automation.NewTermExtractionService(automationRecords, extractor)
	if err != nil {
		return nil, err
	}
	termResults, err := data.NewTermResults(memory, cfg.TaskResultTTL)
	if err != nil {
		return nil, err
	}
	termRecords, err := data.NewTermTaskRepository(db, queue, termResults)
	if err != nil {
		return nil, err
	}
	termTasks, err := automation.NewTermTaskService(termRecords, termExtraction)
	if err != nil {
		return nil, err
	}
	taskRecords, err := data.NewTaskRepository(db, queue)
	if err != nil {
		return nil, err
	}
	taskService, err := tasks.NewService(taskRecords, taskControls{automation: assisted, exports: exports, terms: termTasks},
		tasks.ResultSource{Kind: tasks.KindAnalysis, Availability: analysisResults},
		tasks.ResultSource{Kind: tasks.KindPrefill, Availability: results},
		tasks.ResultSource{Kind: tasks.KindTerms, Availability: termResults})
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
	prefillWorker.Results = results
	analysisWorker.Results = analysisResults
	analysisWorker.Service = assisted
	exportWorker.Service = exports
	termWorker.Service = termTasks
	exportCleanupWorker.Service = exports
	taskWorker.Prefill = prefillWorker
	taskWorker.Analysis = analysisWorker
	taskWorker.Export = exportWorker
	return &Runtime{
		db: db, memory: memory, config: cfg, queue: queue, store: store,
		assets: assets, exports: exports, events: postgres.NewBus(), prefillResults: results, analysisResults: analysisResults,
		automation: assisted, termExtraction: termExtraction, termTasks: termTasks, tasks: taskService, textChecks: checks,
	}, nil
}

func (r *Runtime) ServeEvents(ctx context.Context) {
	if err := r.events.Run(ctx, r.db); err != nil && ctx.Err() == nil {
		slog.Error("notification listener stopped", "error", err)
	}
}

type Heartbeat struct {
	UpdatedAt time.Time `json:"updated_at"`
	Healthy   bool      `json:"healthy"`
	PID       int       `json:"pid"`
	Started   string    `json:"started"`
	Boot      string    `json:"boot"`
}

func (r *Runtime) Worker(ctx context.Context) error {
	// A fresh process cannot inherit a previous instance's readiness.
	if err := os.Remove(r.config.HeartbeatFile); err != nil && !os.IsNotExist(err) {
		return err
	}
	defer removeHeartbeat(r.config.HeartbeatFile)
	if err := r.queue.Start(ctx); err != nil {
		return err
	}
	slog.Info("task engine started", "concurrency", r.config.WorkerConcurrency, "pg_max_connections", r.config.PGMaxConnections)
	ticker := time.NewTicker(10 * time.Second)
	defer ticker.Stop()
	beat := func() error {
		pingCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
		defer cancel()
		if err := r.Ready(pingCtx); err != nil {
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
			removeHeartbeat(r.config.HeartbeatFile)
			return r.stopQueue(false)
		case <-r.queue.Stopped():
			if ctx.Err() != nil {
				return r.stopQueue(false)
			}
			return errors.New("task engine stopped unexpectedly")
		case <-ticker.C:
			if err := beat(); err != nil && ctx.Err() == nil {
				removeHeartbeat(r.config.HeartbeatFile)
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
	started, boot, err := processIdentity(os.Getpid())
	if err != nil {
		return err
	}
	raw, err := json.Marshal(Heartbeat{UpdatedAt: time.Now().UTC(), Healthy: true, PID: os.Getpid(), Started: started, Boot: boot})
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
func CheckHeartbeat(path string, maxAge time.Duration, expected ...Heartbeat) error {
	raw, e := os.ReadFile(path)
	if e != nil {
		return e
	}
	var beat Heartbeat
	if e = json.Unmarshal(raw, &beat); e != nil {
		return e
	}
	if err := validateHeartbeat(beat, maxAge); err != nil {
		return err
	}
	if len(expected) > 0 && (beat.PID != expected[0].PID || beat.Started != expected[0].Started || beat.Boot != expected[0].Boot) {
		return errors.New("worker heartbeat belongs to another instance")
	}
	cmd, err := os.ReadFile(fmt.Sprintf("/proc/%d/cmdline", beat.PID))
	args := strings.Split(string(cmd), "\x00")
	if err != nil || len(args) < 2 || args[1] != "worker" {
		return errors.New("heartbeat process is not a worker")
	}
	return nil
}

func processIdentity(pid int) (string, string, error) {
	if pid <= 0 {
		return "", "", errors.New("invalid process id")
	}
	raw, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		return "", "", err
	}
	end := strings.LastIndexByte(string(raw), ')')
	if end < 0 {
		return "", "", errors.New("invalid process identity")
	}
	fields := strings.Fields(string(raw)[end+1:])
	if len(fields) < 20 {
		return "", "", errors.New("invalid process start time")
	}
	if _, err = strconv.ParseUint(fields[19], 10, 64); err != nil {
		return "", "", err
	}
	boot, err := os.ReadFile("/proc/sys/kernel/random/boot_id")
	return fields[19], strings.TrimSpace(string(boot)), err
}
func removeHeartbeat(path string) {
	raw, err := os.ReadFile(path)
	var beat Heartbeat
	if err != nil || json.Unmarshal(raw, &beat) != nil || beat.PID != os.Getpid() {
		return
	}
	started, boot, err := processIdentity(os.Getpid())
	if err == nil && started == beat.Started && boot == beat.Boot {
		_ = os.Remove(path)
	}
}

// The server listens; only the engine starts consumers. Result keys recover missed wake-ups.
func (r *Runtime) ServeResults(ctx context.Context) {
	var listeners sync.WaitGroup
	for _, serve := range []func(context.Context) error{r.prefillResults.Serve, r.analysisResults.Serve} {
		listeners.Add(1)
		go func() {
			defer listeners.Done()
			for ctx.Err() == nil {
				if err := serve(ctx); err != nil && ctx.Err() == nil {
					slog.Warn("result listener disconnected")
				}
				select {
				case <-ctx.Done():
					return
				case <-time.After(time.Second):
				}
			}
		}()
	}
	listeners.Wait()
}
func (r *Runtime) Ready(ctx context.Context) error {
	if err := postgres.Ready(ctx, r.db, r.config.DBSchema); err != nil {
		return err
	}
	return r.memory.Ping(ctx)
}

func validateHeartbeat(beat Heartbeat, maxAge time.Duration) error {
	age := time.Since(beat.UpdatedAt)
	if !beat.Healthy || age < 0 || age > maxAge {
		return errors.New("worker heartbeat stale or unhealthy")
	}
	started, boot, err := processIdentity(beat.PID)
	if err != nil || beat.Started != started || beat.Boot != boot {
		return errors.New("worker heartbeat instance no longer exists")
	}
	return nil
}
