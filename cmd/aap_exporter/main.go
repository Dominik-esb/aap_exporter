// Command aap_exporter exports Ansible Automation Platform metrics over OTLP.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"os"
	"os/signal"
	"slices"
	"syscall"
	"time"

	"github.com/alecthomas/kingpin/v2"

	"github.com/Dominik-esb/aap_exporter/internal/app"
	"github.com/Dominik-esb/aap_exporter/internal/config"
	"github.com/Dominik-esb/aap_exporter/internal/mock"
)

// version is set with -ldflags "-X main.version=...".
var version = "dev"

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	run, args := export, os.Args[1:]
	if len(args) > 0 && args[0] == "mock" {
		run, args = serveMock, args[1:]
	}
	if err := run(ctx, args); err != nil {
		fmt.Fprintln(os.Stderr, "aap_exporter:", err)
		os.Exit(1)
	}
}

func export(ctx context.Context, args []string) error {
	cfg, err := config.Parse(args, version)
	if err != nil {
		return err
	}
	opts := &slog.HandlerOptions{Level: cfg.LogLevel}
	var h slog.Handler = slog.NewJSONHandler(os.Stdout, opts)
	if cfg.LogFormat == "text" {
		h = slog.NewTextHandler(os.Stdout, opts)
	}
	log := slog.New(h)
	a, err := app.New(ctx, cfg, log)
	if err != nil {
		return err
	}
	log.Info("starting", "version", version, "cluster", cfg.OTLP.Cluster,
		"collectors", slices.Sorted(maps.Keys(cfg.Collectors)), "otlp_protocol", cfg.OTLP.Protocol)
	return a.Serve(ctx)
}

// serveMock runs a synthetic AAP API over plain HTTP.
func serveMock(ctx context.Context, args []string) error {
	cli := kingpin.New("aap_exporter mock", "Synthetic AAP controller API.")
	listen := cli.Flag("web.listen-address", "Address to listen on.").Default(":8080").String()
	token := cli.Flag("token", "Accepted bearer token.").Default("mock-token").String()
	templates := cli.Flag("templates-per-org", "Job templates per organization.").Default("6").Int()
	if _, err := cli.Parse(args); err != nil {
		return err
	}
	srv := &http.Server{Addr: *listen, Handler: mock.New(mock.Options{Token: *token, TemplatesPerOrg: *templates}), ReadHeaderTimeout: 5 * time.Second}
	stop := context.AfterFunc(ctx, func() { _ = srv.Close() })
	defer stop()
	slog.Info("mock AAP listening (synthetic data)", "addr", *listen)
	if err := srv.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}
