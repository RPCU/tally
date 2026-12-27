// Package cmd implements the tally command line: `serve` (the default)
// and `version`.
package cmd

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"github.com/RPCU/tally/internal/auth"
	"github.com/RPCU/tally/internal/bill"
	"github.com/RPCU/tally/internal/config"
	"github.com/RPCU/tally/internal/demo"
	"github.com/RPCU/tally/internal/discord"
	"github.com/RPCU/tally/internal/server"
)

// Version and Commit are set at build time with -ldflags -X.
var (
	Version = "dev"
	Commit  = "unknown"
)

// Execute runs the command named by args and returns the process exit code.
func Execute(args []string) int {
	command := "serve"
	if len(args) > 0 {
		command = args[0]
	}
	switch command {
	case "serve":
		log := slog.New(slog.NewJSONHandler(os.Stdout, nil))
		if err := serve(log); err != nil {
			log.Error("stopped", "error", err)
			return 1
		}
		return 0
	case "version":
		fmt.Printf("tally %s (%s)\n", Version, Commit)
		return 0
	default:
		fmt.Fprintln(os.Stderr, "Usage: tally [serve|version]\n\nSettings are TALLY_* environment variables, see the README.")
		return 2
	}
}

// lockTimeout is longer than what Kubernetes leaves an old pod to stop.
const lockTimeout = 45 * time.Second

func newServer(ctx context.Context, cfg config.Config, log *slog.Logger, background *sync.WaitGroup) (*server.Server, error) {
	if cfg.Demo {
		store, chat := demo.Store(), demo.Chat{Log: log}
		return server.New(cfg, log, store, chat, &bill.Reminders{Store: store, Sender: chat, Location: cfg.Location, Log: log}, nil)
	}
	wait, cancel := context.WithTimeout(ctx, lockTimeout)
	defer cancel()
	if err := bill.Lock(wait, cfg.DataFile); err != nil {
		return nil, err
	}
	store, err := bill.Open(cfg.DataFile)
	if err != nil {
		return nil, err
	}
	a, err := auth.New(cfg, log)
	if err != nil {
		return nil, err
	}
	bot, err := discord.New(cfg.DiscordToken, cfg.PublicURL, store, log)
	if err != nil {
		return nil, err
	}
	background.Go(func() { bot.Run(ctx) })
	reminders := &bill.Reminders{Store: store, Sender: bot, Location: cfg.Location, Log: log}
	background.Go(func() { reminders.Run(ctx) })
	return server.New(cfg, log, store, bot, reminders, a)
}

func serve(log *slog.Logger) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	cfg, err := config.Load(os.Getenv)
	if err != nil {
		return err
	}
	var background sync.WaitGroup
	srv, err := newServer(ctx, cfg, log, &background)
	if err != nil {
		return err
	}
	h := &http.Server{
		Addr:              ":" + cfg.Port,
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       time.Minute,
		ErrorLog:          slog.NewLogLogger(log.Handler(), slog.LevelWarn),
	}
	errCh := make(chan error, 1)
	go func() { errCh <- h.ListenAndServe() }()
	log.Info("serving", "addr", h.Addr, "demo", cfg.Demo, "version", Version, "commit", Commit)
	select {
	case err := <-errCh:
		return err
	case <-ctx.Done():
	}
	log.Info("shutting down")
	shutdown, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	err = h.Shutdown(shutdown)
	// A message on its way out has to be saved, or it goes out twice.
	done := make(chan struct{})
	go func() { background.Wait(); close(done) }()
	select {
	case <-done:
	case <-shutdown.Done():
	}
	return err
}
