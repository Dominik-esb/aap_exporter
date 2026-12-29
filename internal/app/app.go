// Package app wires the AAP client, the collectors and the OTLP pipeline.
package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"go.opentelemetry.io/otel"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"

	"github.com/Dominik-esb/aap_exporter/internal/client"
	"github.com/Dominik-esb/aap_exporter/internal/collector/instances"
	"github.com/Dominik-esb/aap_exporter/internal/collector/jobs"
	"github.com/Dominik-esb/aap_exporter/internal/collector/platform"
	"github.com/Dominik-esb/aap_exporter/internal/collector/queue"
	"github.com/Dominik-esb/aap_exporter/internal/config"
	"github.com/Dominik-esb/aap_exporter/internal/runner"
	"github.com/Dominik-esb/aap_exporter/internal/snapshot"
	"github.com/Dominik-esb/aap_exporter/internal/telemetry"
)

const shutdownTimeout = 10 * time.Second

// App is a wired exporter.
type App struct {
	listenAddress string
	log           *slog.Logger
	runner        *runner.Runner
	provider      *sdkmetric.MeterProvider
}

// New wires the exporter. Serve starts it.
func New(ctx context.Context, cfg *config.Config, log *slog.Logger) (*App, error) {
	// The SDK reports failed exports here.
	otel.SetErrorHandler(otel.ErrorHandlerFunc(func(err error) { log.Error("OpenTelemetry error", "err", err) }))

	store := snapshot.NewStore(cfg.OTLP.Version)
	provider, err := telemetry.NewMeterProvider(ctx, cfg.OTLP, store)
	if err != nil {
		return nil, err
	}
	meter := provider.Meter("github.com/Dominik-esb/aap_exporter")

	clientCfg := cfg.Client
	if clientCfg.Observer, err = telemetry.NewHTTPObserver(meter, clientCfg.BaseURL); err != nil {
		return nil, err
	}
	api, err := client.New(clientCfg)
	if err != nil {
		return nil, err
	}

	var scheduled []runner.Job
	for _, c := range []runner.Collector{
		queue.New(api), instances.New(api), platform.New(api, cfg.PlatformOrgs), jobs.New(api, cfg.Jobs),
	} {
		if interval, ok := cfg.Collectors[c.Name()]; ok {
			scheduled = append(scheduled, runner.Job{Collector: c, Interval: interval, Timeout: interval})
		}
	}
	r, err := runner.New(store, log, meter, scheduled)
	if err != nil {
		return nil, err
	}
	return &App{listenAddress: cfg.ListenAddress, log: log, runner: r, provider: provider}, nil
}

// Handler serves /healthz and /readyz.
func (a *App) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("ok\n"))
	})
	mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, _ *http.Request) {
		if !a.runner.Ready() {
			http.Error(w, "waiting for the first collector runs", http.StatusServiceUnavailable)
			return
		}
		_, _ = w.Write([]byte("ready\n"))
	})
	return mux
}

// Serve polls and pushes until ctx is done, then sends a final export.
func (a *App) Serve(parent context.Context) error {
	ctx, cancel := context.WithCancel(parent)
	defer cancel()

	srv := &http.Server{Addr: a.listenAddress, Handler: a.Handler(), ReadHeaderTimeout: 5 * time.Second}
	var srvErr error
	srvDone := make(chan struct{})
	go func() {
		defer close(srvDone)
		if a.listenAddress == "" {
			return
		}
		if err := srv.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
			srvErr = fmt.Errorf("health server: %w", err)
			cancel()
		}
	}()

	a.runner.Run(ctx) // until ctx is done

	shutdown, stop := context.WithTimeout(context.WithoutCancel(ctx), shutdownTimeout)
	defer stop()
	_ = srv.Shutdown(shutdown)
	<-srvDone
	if err := a.provider.Shutdown(shutdown); err != nil {
		a.log.Error("final export failed", "err", err)
	}
	return srvErr
}
