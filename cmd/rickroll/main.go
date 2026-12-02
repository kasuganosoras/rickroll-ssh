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
	"strings"
	"syscall"

	"github.com/akkariin/rickroll/internal/config"
	"github.com/akkariin/rickroll/internal/logging"
	"github.com/akkariin/rickroll/internal/sshserver"
)

var version = "dev"

const usage = `Usage:
  rickroll                              start the fake SSH server
  rickroll view [flags]                 show visitor statistics
  rickroll convert [flags] <video>      generate a character-art asset from a video

Server flags:
  -config <file>   path to YAML config (default config.yaml)
  -listen <addr>   override server.listen (e.g. 0.0.0.0:2222)
  -version         print version and exit
  -debug           enable debug logging

Run "rickroll convert -h" for conversion flags.
`

func main() {
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "view":
			if err := runView(os.Args[2:]); err != nil {
				fmt.Fprintln(os.Stderr, "rickroll view:", err)
				os.Exit(1)
			}
			return
		case "convert":
			if err := runConvert(os.Args[2:]); err != nil {
				fmt.Fprintln(os.Stderr, "rickroll convert:", err)
				os.Exit(1)
			}
			return
		case "help", "usage":
			fmt.Fprint(os.Stdout, usage)
			return
		}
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
	bootstrap := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: level}))

	cfg, err := config.Load(*configPath)
	if err != nil {
		bootstrap.Error("cannot load configuration", "error", err)
		os.Exit(1)
	}
	rotate, err := cfg.Logging.Rotation()
	if err != nil {
		bootstrap.Error("invalid logging.rotate", "error", err)
		os.Exit(1)
	}
	logger, logCloser, err := logging.New(logging.Options{
		Path:   cfg.Logging.File,
		Rotate: rotate,
		Keep:   cfg.Logging.Keep,
		Stderr: cfg.Logging.Stderr,
		Level:  level,
	})
	if err != nil {
		bootstrap.Error("cannot initialize logging", "error", err)
		os.Exit(1)
	}
	if logCloser != nil {
		defer logCloser.Close()
	}
	slog.SetDefault(logger)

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
		"accounts", strings.Join(cfg.Auth.Usernames(), ","),
		"accept_any_account", cfg.Auth.AcceptAnyAccount,
		"config", *configPath)
	if err := srv.Serve(ctx); err != nil {
		logger.Error("server stopped with error", "error", err)
		os.Exit(1)
	}
	logger.Info("server stopped")
}
