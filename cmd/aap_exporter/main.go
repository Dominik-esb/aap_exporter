package main

import (
	"log/slog"
	"net/http"
	"os"
	"strings"

	"github.com/Dominik-esb/aap_exporter/internal/client"
	"github.com/Dominik-esb/aap_exporter/internal/collector"
	"github.com/Dominik-esb/aap_exporter/internal/collector/instances"
	"github.com/Dominik-esb/aap_exporter/internal/collector/jobs"
	"github.com/Dominik-esb/aap_exporter/internal/collector/platform"
	"github.com/alecthomas/kingpin/v2"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

func main() {
	app := kingpin.New("aap_exporter", "Prometheus exporter for Ansible Automation Platform.")
	app.HelpFlag.Short('h')

	aapURL := app.Flag("aap.url",
		"AAP API base URL (must end with /api/controller/v2/).").
		Envar("AAP_URL").Required().String()
	aapToken := app.Flag("aap.token",
		"AAP bearer token.").
		Envar("AAP_TOKEN").String()
	aapTokenFile := app.Flag("aap.token-file",
		"Path to file containing the AAP bearer token.").
		Envar("AAP_TOKEN_FILE").String()
	aapSkipTLS := app.Flag("aap.tls-skip-verify",
		"Skip TLS certificate verification.").
		Default("false").Bool()
	aapCAFile := app.Flag("aap.ca-file",
		"PEM CA bundle to verify the AAP certificate.").
		Envar("AAP_CA_FILE").String()
	rateLimit := app.Flag("client.rate-limit",
		"AAP API requests per second, shared by all collectors (0 = no limit).").
		Default("20").Float64()
	burst := app.Flag("client.burst",
		"Burst of the AAP API rate limiter.").
		Default("20").Int()
	requestTimeout := app.Flag("client.timeout",
		"Timeout of a single AAP API request.").
		Default("30s").Duration()
	maxRetries := app.Flag("client.max-retries",
		"Retries for HTTP 429, 5xx and network errors (0 = no retries).").
		Default("3").Int()
	listenAddr := app.Flag("web.listen-address",
		"Address to listen on for metrics.").
		Default(":9269").String()
	metricsPath := app.Flag("web.telemetry-path",
		"Path under which to expose metrics.").
		Default("/metrics").String()
	scrapeTimeout := app.Flag("scrape.timeout",
		"Maximum duration for a complete scrape.").
		Default("30s").Duration()
	enabledStr := app.Flag("collectors.enabled",
		"Comma-separated list of collectors to enable.").
		Default("jobs,platform,instances").String()

	jobsCollector := jobs.NewWithFlags(app)
	platformCollector := platform.NewWithFlags(app)
	instancesCollector := instances.NewWithFlags(app)

	kingpin.MustParse(app.Parse(os.Args[1:]))

	token, err := resolveToken(*aapToken, *aapTokenFile)
	if err != nil {
		slog.Error("token required: set --aap.token or --aap.token-file", "err", err)
		os.Exit(1)
	}

	cl, err := client.New(client.Config{
		BaseURL: *aapURL, Token: token, InsecureSkipVerify: *aapSkipTLS, CAFile: *aapCAFile,
		RateLimit: *rateLimit, Burst: *burst, RequestTimeout: *requestTimeout, MaxRetries: *maxRetries,
	})
	if err != nil {
		slog.Error("failed to create AAP client", "err", err)
		os.Exit(1)
	}

	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	collectors := buildCollectors(*enabledStr, logger, cl, jobsCollector, platformCollector, instancesCollector)
	if len(collectors) == 0 {
		slog.Error("no collectors enabled")
		os.Exit(1)
	}

	col := collector.NewCollection(collectors, *scrapeTimeout)
	prometheus.MustRegister(col)

	http.Handle(*metricsPath, promhttp.Handler())
	http.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		w.Write([]byte(`<html><body><a href="` + *metricsPath + `">Metrics</a></body></html>`)) //nolint:errcheck
	})

	slog.Info("AAP exporter listening", "addr", *listenAddr, "path", *metricsPath)
	if err := http.ListenAndServe(*listenAddr, nil); err != nil {
		slog.Error("server error", "err", err)
		os.Exit(1)
	}
}

func resolveToken(token, tokenFile string) (string, error) {
	if token != "" {
		return token, nil
	}
	if tokenFile != "" {
		b, err := os.ReadFile(tokenFile)
		if err != nil {
			return "", err
		}
		return strings.TrimSpace(string(b)), nil
	}
	return "", nil
}

func buildCollectors(
	enabled string,
	logger *slog.Logger,
	cl client.Client,
	jobsCol *jobs.Collector,
	platformCol *platform.Collector,
	instancesCol *instances.Collector,
) map[string]collector.Collector {
	result := make(map[string]collector.Collector)
	all := map[string]collector.Collector{
		"jobs":      jobsCol,
		"platform":  platformCol,
		"instances": instancesCol,
	}
	for _, name := range strings.Split(enabled, ",") {
		name = strings.TrimSpace(name)
		col, ok := all[name]
		if !ok {
			slog.Warn("unknown collector", "name", name)
			continue
		}
		if err := col.Build(logger, cl); err != nil {
			slog.Error("failed to build collector", "name", name, "err", err)
			continue
		}
		result[name] = col
	}
	return result
}
