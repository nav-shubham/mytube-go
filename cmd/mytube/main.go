package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/nav-shubham/mytube-go/internal/config"
	"github.com/nav-shubham/mytube-go/internal/db"
	"github.com/nav-shubham/mytube-go/internal/httpapi"
	"github.com/nav-shubham/mytube-go/internal/importer"
	"github.com/nav-shubham/mytube-go/internal/search"
	syncmgr "github.com/nav-shubham/mytube-go/internal/sync"
	"github.com/nav-shubham/mytube-go/internal/youtube"
	"github.com/nav-shubham/mytube-go/web"
)

var version = "dev"

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	cmd := "serve"
	if len(args) > 0 && len(args[0]) > 0 && args[0][0] != '-' {
		cmd = args[0]
		args = args[1:]
	}

	switch cmd {
	case "serve":
		return runServe(args)
	case "init":
		return runInit(args)
	case "import":
		return runImport(args)
	case "version":
		fmt.Println(version)
		return nil
	case "help", "-h", "--help":
		printUsage()
		return nil
	default:
		printUsage()
		return fmt.Errorf("unknown command %q", cmd)
	}
}

func printUsage() {
	fmt.Print(`MyTube — personal local YouTube feed

Usage:
  mytube [serve] [--data-dir PATH] [--port PORT]   Start server on 127.0.0.1
  mytube init [--data-dir PATH]                    Create data directory & empty database
  mytube import --from OLD.DB [--data-dir PATH]    Import legacy Python mytube.db (read-only)
  mytube version                                   Print version
`)
}

func runServe(args []string) error {
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	dataDir := fs.String("data-dir", "", "override MYTUBE_DATA_DIR")
	port := fs.Int("port", 0, "override PORT")
	if err := fs.Parse(args); err != nil {
		return err
	}

	cfg := config.Load(*dataDir)
	if *port > 0 {
		cfg.Port = *port
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	database, err := db.OpenExisting(ctx, cfg.DataDir, cfg.DBPath())
	if err != nil {
		return err
	}
	defer func() {
		log.Println("Checkpointing WAL and closing database...")
		if err := database.Close(); err != nil {
			log.Printf("database close error: %v", err)
		}
	}()

	ytClient := youtube.NewClient(cfg.YouTubeAPIKey, func(units int64) {
		_ = database.RecordQuotaUsage(context.Background(), units)
	})
	searchMgr := search.NewManager(database)
	syncMgr := syncmgr.NewSyncManager(database, ytClient, cfg.RefreshMinutes, int64(cfg.ShortsMaxSeconds), func() {
		searchMgr.TriggerIndex()
	})
	backfillMgr := syncmgr.NewBackfillManager(database, ytClient, syncmgr.BackfillConfig{
		Enabled:           cfg.BackfillEnabled,
		PagesPerBatch:     cfg.BackfillPagesPerBatch,
		DelaySeconds:      cfg.BackfillDelaySeconds,
		BatchPauseSeconds: cfg.BackfillBatchPauseSeconds,
		DailyQuota:        int64(cfg.BackfillDailyQuota),
		ShortsMaxSeconds:  int64(cfg.ShortsMaxSeconds),
	}, func() {
		searchMgr.TriggerIndex()
	})

	searchMgr.Start(ctx)
	syncMgr.Start(ctx)
	backfillMgr.Start(ctx)

	staticFS, err := web.Dist()
	if err != nil {
		return fmt.Errorf("load embedded frontend: %w", err)
	}

	srv := &http.Server{
		Addr: cfg.ListenAddr(),
		Handler: httpapi.New(httpapi.Deps{
			Config:   cfg,
			DB:       database,
			Static:   staticFS,
			YouTube:  ytClient,
			Sync:     syncMgr,
			Backfill: backfillMgr,
			Search:   searchMgr,
		}),
		ReadHeaderTimeout: 10 * time.Second,
	}

	errCh := make(chan error, 1)
	go func() {
		log.Printf("MyTube %s listening on http://%s (data: %s)", version, cfg.ListenAddr(), cfg.DBPath())
		if !cfg.HasAPIKey() {
			log.Println("note: YOUTUBE_API_KEY is not set; reading cached SQLite library only.")
		}
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
		close(errCh)
	}()

	select {
	case err := <-errCh:
		return err
	case <-ctx.Done():
		log.Println("Shutting down HTTP server...")
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		return srv.Shutdown(shutdownCtx)
	}
}

func runInit(args []string) error {
	fs := flag.NewFlagSet("init", flag.ContinueOnError)
	dataDir := fs.String("data-dir", "", "override MYTUBE_DATA_DIR")
	if err := fs.Parse(args); err != nil {
		return err
	}

	cfg := config.Load(*dataDir)
	database, err := db.InitNew(context.Background(), cfg.DataDir, cfg.DBPath())
	if err != nil {
		return err
	}
	if err := database.Close(); err != nil {
		return err
	}
	fmt.Printf("Initialized database at %s\n", cfg.DBPath())
	return nil
}

func runImport(args []string) error {
	fs := flag.NewFlagSet("import", flag.ContinueOnError)
	from := fs.String("from", "", "path to legacy Python mytube.db (opened read-only)")
	dataDir := fs.String("data-dir", "", "override MYTUBE_DATA_DIR")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *from == "" {
		return errors.New("--from path is required")
	}

	cfg := config.Load(*dataDir)
	ctx := context.Background()
	database, err := db.InitNew(ctx, cfg.DataDir, cfg.DBPath())
	if err != nil {
		return err
	}
	defer func() {
		if err := database.Close(); err != nil {
			log.Printf("database close error: %v", err)
		}
	}()

	report, err := importer.Run(ctx, *from, database)
	if err != nil {
		return err
	}
	report.Print(os.Stdout)
	return nil
}
