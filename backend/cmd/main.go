package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"poncis/backend/internal/biz"
	biziam "poncis/backend/internal/biz/iam"
	"poncis/backend/internal/bootstrap"
	"poncis/backend/internal/conf"
)

// The packaging command injects these values with -ldflags; runtime environment cannot override them.
var version = "dev"
var revision = "unknown"

func main() {
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stderr, nil)))
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, os.Args[1:]); err != nil {
		slog.Error("command failed", "error", err)
		os.Exit(1)
	}
}
func flags(name string) *flag.FlagSet { return flag.NewFlagSet(name, flag.ContinueOnError) }
func run(ctx context.Context, args []string) error {
	if len(args) == 0 {
		args = []string{"server"}
	}
	if args[0] == "version" {
		if len(args) != 1 {
			return errors.New("version takes no arguments")
		}
		return json.NewEncoder(os.Stdout).Encode(map[string]string{"version": version, "revision": revision})
	}
	cfg, err := conf.Load()
	if err != nil {
		return err
	}
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stderr, &slog.HandlerOptions{Level: cfg.LogLevel})))
	switch args[0] {
	case "healthcheck":
		return healthcheck(ctx, cfg, args[1:])
	case "storage":
		return checkStorage(ctx, cfg, args[1:])
	case "user":
		return createUser(ctx, cfg, args[1:])
	case "server":
		f := flags("server")
		listen := f.String("listen", ":8080", "HTTP listen address")
		if err := f.Parse(args[1:]); err != nil {
			return err
		}
		if f.NArg() != 0 {
			return errors.New("server takes only flags")
		}
		return runRuntime(ctx, cfg, false, *listen)
	case "worker":
		if len(args) != 1 {
			return errors.New("worker takes no arguments")
		}
		return runRuntime(ctx, cfg, true, "")
	default:
		return fmt.Errorf("unknown command %q", args[0])
	}
}

func healthcheck(ctx context.Context, cfg conf.Config, args []string) error {
	if len(args) == 0 || (args[0] != "server" && args[0] != "worker") {
		return errors.New("healthcheck server|worker required")
	}
	f := flags("healthcheck")
	address := f.String("url", "http://localhost:8080/readyz", "server readiness URL")
	age := f.Duration("max-heartbeat-age", 60*time.Second, "worker heartbeat maximum age")
	pidFile := f.String("pid-file", "", "optional managed worker instance record")
	if err := f.Parse(args[1:]); err != nil {
		return err
	}
	if f.NArg() != 0 || *age <= 0 {
		return errors.New("healthcheck takes only flags and requires a positive heartbeat age")
	}
	if args[0] == "worker" {
		if *pidFile != "" {
			raw, err := os.ReadFile(*pidFile)
			fields := strings.Fields(string(raw))
			if err != nil || len(fields) != 4 || fields[3] != "worker" {
				return errors.New("invalid managed worker record")
			}
			pid, err := strconv.Atoi(fields[0])
			if err != nil {
				return err
			}
			return bootstrap.CheckHeartbeat(cfg.HeartbeatFile, *age, bootstrap.Heartbeat{PID: pid, Started: fields[1], Boot: fields[2]})
		}
		return bootstrap.CheckHeartbeat(cfg.HeartbeatFile, *age)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, *address, nil)
	if err != nil {
		return err
	}
	client := &http.Client{Timeout: 3 * time.Second}
	response, err := client.Do(req)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("server readiness returned %d", response.StatusCode)
	}
	return nil
}

func checkStorage(ctx context.Context, cfg conf.Config, args []string) error {
	if len(args) == 0 || args[0] != "check" {
		return errors.New("storage check required")
	}
	f := flags("storage check")
	optional := f.Bool("optional", false, "allow entirely unconfigured OSS for API development")
	provider := f.String("provider", cfg.StorageProvider, "storage provider: local or oss")
	timeout := f.Duration("timeout", 30*time.Second, "check timeout")
	if err := f.Parse(args[1:]); err != nil {
		return err
	}
	if f.NArg() != 0 || *timeout <= 0 {
		return errors.New("storage check takes only flags and requires a positive timeout")
	}
	cfg.StorageProvider = *provider
	store, err := bootstrap.NewStorage(cfg, *optional)
	if err != nil {
		return err
	}
	if store == nil {
		slog.Info("Storage unconfigured; upload and export endpoints will return unavailable")
		return nil
	}
	checkCtx, cancel := context.WithTimeout(ctx, *timeout)
	defer cancel()
	if err := store.Check(checkCtx); err != nil {
		return err
	}
	slog.Info("Storage check passed", "provider", *provider)
	return nil
}

func createUser(ctx context.Context, cfg conf.Config, args []string) error {
	if len(args) == 0 || args[0] != "create" {
		return errors.New("user create required")
	}
	f := flags("user create")
	name := f.String("name", "", "display name")
	email := f.String("email", "", "email")
	admin := f.Bool("admin", false, "platform administrator")
	if err := f.Parse(args[1:]); err != nil {
		return err
	}
	if f.NArg() != 0 {
		return errors.New("user create takes only flags")
	}
	password := os.Getenv("PONCIS_USER_PASSWORD")
	if password == "" {
		return errors.New("PONCIS_USER_PASSWORD required; password is never accepted as a command argument")
	}
	identity, close, err := bootstrap.OpenIdentity(ctx, cfg)
	if err != nil {
		return err
	}
	defer close()
	// The local administration CLI is an authorized entry, never a client-supplied actor.
	account, err := identity.CreateAccount(ctx, biz.Actor{Admin: true}, biziam.CreateAccountCommand{Name: *name, Email: *email, Password: password, Admin: *admin})
	if err != nil {
		return err
	}
	return json.NewEncoder(os.Stdout).Encode(struct {
		ID            int64  `json:"id,string"`
		Name          string `json:"name"`
		Email         string `json:"email"`
		Disabled      bool   `json:"disabled"`
		Admin         bool   `json:"admin"`
		IsPlaceholder bool   `json:"is_placeholder"`
	}{account.ID, account.Name, account.Email, account.Disabled, account.Admin, account.IsPlaceholder})
}

func runRuntime(ctx context.Context, cfg conf.Config, worker bool, listen string) error {
	slog.Info("application starting", "version", version, "revision", revision, "worker", worker)
	runtime, close, err := bootstrap.OpenRuntime(ctx, cfg, worker)
	if err != nil {
		return err
	}
	defer close()
	if worker {
		return runtime.Worker(ctx)
	}
	return serveHTTP(ctx, runtime, listen)
}

func serveHTTP(ctx context.Context, runtime *bootstrap.Runtime, listen string) error {
	httpAPI, err := runtime.API(version, revision)
	if err != nil {
		return err
	}
	// Keep listeners alive until HTTP and hijacked WebSockets have drained.
	eventsCtx, eventStop := context.WithCancel(context.Background())
	var listeners sync.WaitGroup
	for _, serve := range []func(context.Context){runtime.ServeEvents, runtime.ServeResults} {
		listeners.Add(1)
		go func() { defer listeners.Done(); serve(eventsCtx) }()
	}
	defer func() { httpAPI.CloseStreams(); eventStop(); listeners.Wait() }()
	server := &http.Server{Addr: listen, Handler: httpAPI.Handler(), ReadHeaderTimeout: 5 * time.Second, IdleTimeout: 60 * time.Second, MaxHeaderBytes: 32 * 1024}
	defer func() { _ = server.Close() }()
	done := make(chan error, 1)
	go func() { done <- server.ListenAndServe() }()
	slog.Info("backend listening", "address", listen)
	select {
	case err := <-done:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
		defer cancel()
		httpAPI.CloseStreams()
		return server.Shutdown(shutdownCtx)
	}
}
