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

func newServer(ctx context.Context, cfg config.Config, log *slog.Logger) (*server.Server, error) {
	if cfg.Demo {
		store, chat := demo.Store(), demo.Chat{Log: log}
		return server.New(cfg, log, store, chat, &bill.Reminders{Store: store, Sender: chat, Location: cfg.Location, Log: log}, nil)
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
	go bot.Run(ctx)
	reminders := &bill.Reminders{Store: store, Sender: bot, Location: cfg.Location, Log: log}
	go reminders.Run(ctx)
	return server.New(cfg, log, store, bot, reminders, a)
}

func serve(log *slog.Logger) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	cfg, err := config.Load(os.Getenv)
	if err != nil {
		return err
	}
	srv, err := newServer(ctx, cfg, log)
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
	return h.Shutdown(shutdown)
}
