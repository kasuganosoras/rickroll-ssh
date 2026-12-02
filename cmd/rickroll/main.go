// Command rickroll runs a fake SSH server. Every successfully authenticated
// command triggers a terminal Rick Roll.
package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/akkariin/rickroll/internal/config"
	"github.com/akkariin/rickroll/internal/sshserver"
)

var version = "dev"

func main() {
	if len(os.Args) > 1 && os.Args[1] == "view" {
		if err := runView(os.Args[2:]); err != nil {
			fmt.Fprintln(os.Stderr, "rickroll view:", err)
			os.Exit(1)
		}
		return
	}
	runServer()
}

func runServer() {
	var (
		configPath  = flag.String("config", config.DefaultPath, "path to YAML config")
		listen      = flag.String("listen", "", "override server.listen (e.g. 0.0.0.0:2222)")
		showVersion = flag.Bool("version", false, "print version and exit")
		debug       = flag.Bool("debug", false, "enable debug logging")
	)
	flag.Parse()

	if *showVersion {
		os.Stdout.WriteString("rickroll " + version + "\n")
		return
	}

	level := slog.LevelInfo
	if *debug {
		level = slog.LevelDebug
	}
	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: level}))
	slog.SetDefault(logger)

	cfg, err := config.Load(*configPath)
	if err != nil {
		logger.Error("cannot load configuration", "error", err)
		os.Exit(1)
	}
	if *listen != "" {
		cfg.Server.Listen = *listen
		if err := cfg.Validate(); err != nil {
			logger.Error("invalid listen override", "error", err)
			os.Exit(1)
		}
	}

	srv, err := sshserver.New(cfg, logger)
	if err != nil {
		logger.Error("cannot start server", "error", err)
		os.Exit(1)
	}
	defer srv.Close()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	logger.Info("rickroll ssh ready",
		"version", version,
		"user", cfg.Auth.Username,
		"config", *configPath)
	if err := srv.Serve(ctx); err != nil {
		logger.Error("server stopped with error", "error", err)
		os.Exit(1)
	}
	logger.Info("server stopped")
}
