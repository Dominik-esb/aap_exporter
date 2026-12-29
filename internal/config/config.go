// Package config parses the command line and the environment.
package config

import (
	"cmp"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/alecthomas/kingpin/v2"

	"github.com/Dominik-esb/aap_exporter/internal/client"
	"github.com/Dominik-esb/aap_exporter/internal/collector/jobs"
	"github.com/Dominik-esb/aap_exporter/internal/filter"
	"github.com/Dominik-esb/aap_exporter/internal/telemetry"
)

const minInterval = 10 * time.Second

// Config is the runtime configuration.
type Config struct {
	Client client.Config
	OTLP   telemetry.Config

	// Collectors holds the poll interval of each enabled collector.
	Collectors   map[string]time.Duration
	Jobs         jobs.Config
	PlatformOrgs filter.Filter

	// ListenAddress of the health endpoints; empty disables them.
	ListenAddress string
	LogLevel      slog.Level
	LogFormat     string
}

type patterns struct{ include, exclude *string }

func (p patterns) filter() (filter.Filter, error) { return filter.New(*p.include, *p.exclude) }

// Parse parses args (without the program name).
func Parse(args []string, version string) (*Config, error) {
	c := &Config{Collectors: map[string]time.Duration{}}
	c.OTLP.Version = version
	c.Client.UserAgent = "aap_exporter/" + version

	app := kingpin.New("aap_exporter", "OpenTelemetry exporter for Ansible Automation Platform. Pushes metrics over OTLP.\n\n"+
		"The standard OTEL_* environment variables work too. \"aap_exporter mock\" runs a synthetic AAP API.")
	app.HelpFlag.Short('h')
	app.Version("aap_exporter " + version)

	app.Flag("aap.url", "AAP controller API base URL, e.g. https://aap.example.com/api/controller/v2/.").
		Envar("AAP_URL").Required().StringVar(&c.Client.BaseURL)
	app.Flag("aap.token", "AAP bearer token (prefer AAP_TOKEN or --aap.token-file: flags are visible in the process list).").
		Envar("AAP_TOKEN").StringVar(&c.Client.Token)
	tokenFile := app.Flag("aap.token-file", "File containing the AAP bearer token.").
		Envar("AAP_TOKEN_FILE").String()
	app.Flag("aap.tls-skip-verify", "Skip TLS certificate verification.").
		BoolVar(&c.Client.InsecureSkipVerify)
	app.Flag("aap.ca-file", "PEM CA bundle to verify the AAP certificate.").
		Envar("AAP_CA_FILE").StringVar(&c.Client.CAFile)
	app.Flag("aap.cluster", "Name of this AAP in the resource attributes aap.cluster and service.instance.id (default: host of --aap.url).").
		Envar("AAP_CLUSTER").StringVar(&c.OTLP.Cluster)

	app.Flag("client.rate-limit", "AAP API requests per second, shared by all collectors (0 = no limit).").
		Default("20").Float64Var(&c.Client.RateLimit)
	app.Flag("client.burst", "Burst of the AAP API rate limiter.").
		Default("20").IntVar(&c.Client.Burst)
	app.Flag("client.timeout", "Timeout of a single AAP API request.").
		Default("30s").DurationVar(&c.Client.RequestTimeout)
	app.Flag("client.max-retries", "Retries for HTTP 429, 5xx and network errors (0 = no retries).").
		Default("3").IntVar(&c.Client.MaxRetries)

	app.Flag("otlp.endpoint", "OTLP endpoint: a base URL (http://collector:4318) or host:port (default: OTEL_EXPORTER_OTLP_ENDPOINT or localhost).").
		StringVar(&c.OTLP.Endpoint)
	app.Flag("otlp.protocol", "OTLP protocol: grpc or http/protobuf (default: OTEL_EXPORTER_OTLP_PROTOCOL or grpc).").
		EnumVar(&c.OTLP.Protocol, telemetry.ProtocolGRPC, telemetry.ProtocolHTTP)
	app.Flag("otlp.insecure", "Do not use TLS for a host:port endpoint.").
		BoolVar(&c.OTLP.Insecure)
	app.Flag("otlp.interval", "Push interval (default: OTEL_METRIC_EXPORT_INTERVAL or 60s).").
		DurationVar(&c.OTLP.Interval)
	app.Flag("otlp.max-batch-size", "Maximum data points per OTLP request; larger exports are split.").
		Envar("OTEL_METRIC_EXPORT_MAX_BATCH_SIZE").Default("5000").IntVar(&c.OTLP.MaxBatch)

	enabled := app.Flag("collectors.enabled", "Comma-separated list of collectors to enable.").
		Default("jobs,queue,platform,instances").String()
	intervals := map[string]*time.Duration{}
	for _, d := range []struct{ name, interval string }{
		{"jobs", "5m"}, {"queue", "1m"}, {"platform", "15m"}, {"instances", "1m"},
	} {
		intervals[d.name] = app.Flag("collector."+d.name+".interval", "Poll interval of the "+d.name+" collector; also the time limit of a run.").
			Default(d.interval).Duration()
	}
	names := func(flag, noun string) patterns {
		return patterns{
			include: app.Flag(strings.Replace(flag, "*", "include", 1), "Regexp of "+noun+" names to include.").Default(".+").String(),
			exclude: app.Flag(strings.Replace(flag, "*", "exclude", 1), "Regexp of "+noun+" names to exclude.").String(),
		}
	}
	jobTemplates := names("collector.jobs.*-templates", "job template")
	jobOrgs := names("collector.jobs.*-orgs", "organization")
	platformOrgs := names("collector.platform.*-orgs", "organization")
	app.Flag("collector.jobs.concurrency", "Maximum concurrent API requests of the jobs collector.").
		Default("20").IntVar(&c.Jobs.Concurrency)
	app.Flag("collector.jobs.duration-lookback", "Jobs finished in this window are in the duration histogram.").
		Default("24h").DurationVar(&c.Jobs.DurationLookback)

	app.Flag("web.listen-address", "Address of /healthz and /readyz (empty = disabled).").
		Default(":9269").StringVar(&c.ListenAddress)
	level := app.Flag("log.level", "Log level.").Default("info").Enum("debug", "info", "warn", "error")
	app.Flag("log.format", "Log format.").Default("json").EnumVar(&c.LogFormat, "json", "text")

	if _, err := app.Parse(args); err != nil {
		return nil, err
	}

	if c.Client.Token == "" && *tokenFile != "" {
		b, err := os.ReadFile(*tokenFile)
		if err != nil {
			return nil, fmt.Errorf("read token file: %w", err)
		}
		c.Client.Token = strings.TrimSpace(string(b))
	}
	if c.Client.Token == "" {
		return nil, errors.New("token required: set AAP_TOKEN, --aap.token or --aap.token-file")
	}
	if c.OTLP.Cluster == "" {
		if u, err := url.Parse(c.Client.BaseURL); err == nil {
			c.OTLP.Cluster = u.Hostname()
		}
	}
	c.OTLP.Protocol = cmp.Or(c.OTLP.Protocol,
		os.Getenv("OTEL_EXPORTER_OTLP_METRICS_PROTOCOL"), os.Getenv("OTEL_EXPORTER_OTLP_PROTOCOL"), telemetry.ProtocolGRPC)

	for name := range strings.SplitSeq(*enabled, ",") {
		name = strings.TrimSpace(name)
		interval, ok := intervals[name]
		if !ok {
			return nil, fmt.Errorf("--collectors.enabled: unknown collector %q", name)
		}
		if *interval < minInterval {
			return nil, fmt.Errorf("--collector.%s.interval must be at least %s", name, minInterval)
		}
		c.Collectors[name] = *interval
	}

	var errs [3]error
	c.Jobs.Templates, errs[0] = jobTemplates.filter()
	c.Jobs.Orgs, errs[1] = jobOrgs.filter()
	c.PlatformOrgs, errs[2] = platformOrgs.filter()
	return c, errors.Join(append(errs[:], c.LogLevel.UnmarshalText([]byte(*level)))...)
}
