package jobs

import (
	"context"
	"fmt"
	"log/slog"
	"regexp"
	"sync"
	"time"

	"github.com/alecthomas/kingpin/v2"
	"github.com/eisenbergd/aap_exporter/internal/client"
	"github.com/prometheus/client_golang/prometheus"
)

const Name = "jobs"

var histBuckets = []float64{30, 60, 300, 900, 1800, 3600, 7200, 14400}

// Config holds filter and tuning options for the jobs collector.
type Config struct {
	IncludeTemplates *regexp.Regexp
	ExcludeTemplates *regexp.Regexp
	IncludeOrgs      *regexp.Regexp
	ExcludeOrgs      *regexp.Regexp
	Concurrency      int
	DurationLookback time.Duration
}

func defaultConfig() Config {
	return Config{
		IncludeTemplates: regexp.MustCompile(`.+`),
		ExcludeTemplates: regexp.MustCompile(`^$`),
		IncludeOrgs:      regexp.MustCompile(`.+`),
		ExcludeOrgs:      regexp.MustCompile(`^$`),
		Concurrency:      20,
		DurationLookback: 24 * time.Hour,
	}
}

// Collector emits per-template job status counts, running/pending gauges, and a duration histogram.
type Collector struct {
	config  Config
	client  client.Client
	logger  *slog.Logger

	jobsTotal   *prometheus.Desc
	jobsRunning *prometheus.Desc
	jobsPending *prometheus.Desc
	jobDuration *prometheus.Desc
}

// New returns a Collector with default config.
func New() *Collector {
	return &Collector{config: defaultConfig()}
}

// NewWithConfig returns a Collector with the provided config (used in tests).
func NewWithConfig(cfg Config) *Collector {
	return &Collector{config: cfg}
}

// NewWithFlags registers CLI flags and returns a Collector.
func NewWithFlags(app *kingpin.Application) *Collector {
	c := New()
	var includeTemplates, excludeTemplates, includeOrgs, excludeOrgs string

	app.Flag("collector.jobs.include-templates",
		"Regexp of job template names to include (default: .+)").
		Default(".+").StringVar(&includeTemplates)
	app.Flag("collector.jobs.exclude-templates",
		"Regexp of job template names to exclude (default: none)").
		Default("").StringVar(&excludeTemplates)
	app.Flag("collector.jobs.include-orgs",
		"Regexp of organization names to include (default: .+)").
		Default(".+").StringVar(&includeOrgs)
	app.Flag("collector.jobs.exclude-orgs",
		"Regexp of organization names to exclude (default: none)").
		Default("").StringVar(&excludeOrgs)
	app.Flag("collector.jobs.concurrency",
		"Maximum concurrent API calls across all template fan-out goroutines (default: 20)").
		Default("20").IntVar(&c.config.Concurrency)
	app.Flag("collector.jobs.duration-lookback",
		"Lookback window for job duration histogram (default: 24h)").
		Default("24h").DurationVar(&c.config.DurationLookback)

	app.Action(func(*kingpin.ParseContext) error {
		var err error
		c.config.IncludeTemplates, err = regexp.Compile(fmt.Sprintf("^(?:%s)$", includeTemplates))
		if err != nil {
			return fmt.Errorf("collector.jobs.include-templates: %w", err)
		}
		c.config.ExcludeTemplates, err = regexp.Compile(fmt.Sprintf("^(?:%s)$", excludeTemplates))
		if err != nil {
			return fmt.Errorf("collector.jobs.exclude-templates: %w", err)
		}
		c.config.IncludeOrgs, err = regexp.Compile(fmt.Sprintf("^(?:%s)$", includeOrgs))
		if err != nil {
			return fmt.Errorf("collector.jobs.include-orgs: %w", err)
		}
		c.config.ExcludeOrgs, err = regexp.Compile(fmt.Sprintf("^(?:%s)$", excludeOrgs))
		if err != nil {
			return fmt.Errorf("collector.jobs.exclude-orgs: %w", err)
		}
		return nil
	})
	return c
}

func (c *Collector) GetName() string { return Name }

func (c *Collector) Build(logger *slog.Logger, cl client.Client) error {
	c.logger = logger.With("collector", Name)
	c.client = cl
	c.jobsTotal = prometheus.NewDesc(
		"aap_jobs", "All-time AAP job count by template and status (gauge; can decrease if AAP purges records).",
		[]string{"organization", "job_template", "status"}, nil,
	)
	c.jobsRunning = prometheus.NewDesc("aap_jobs_running", "Currently running AAP jobs.", nil, nil)
	c.jobsPending = prometheus.NewDesc("aap_jobs_pending", "Currently pending AAP jobs.", nil, nil)
	c.jobDuration = prometheus.NewDesc(
		"aap_job_duration_seconds", "Job run duration histogram (recent jobs).",
		[]string{"organization", "job_template"}, nil,
	)
	return nil
}

func (c *Collector) include(tmpl client.JobTemplate) bool {
	orgName := tmpl.SummaryFields.Organization.Name
	return c.config.IncludeTemplates.MatchString(tmpl.Name) &&
		!c.config.ExcludeTemplates.MatchString(tmpl.Name) &&
		c.config.IncludeOrgs.MatchString(orgName) &&
		!c.config.ExcludeOrgs.MatchString(orgName)
}

func (c *Collector) Collect(ctx context.Context, ch chan<- prometheus.Metric) error {
	templates, err := c.client.GetJobTemplates(ctx)
	if err != nil {
		return err
	}

	running, err := c.client.GetRunningJobCount(ctx)
	if err != nil {
		return err
	}
	pending, err := c.client.GetPendingJobCount(ctx)
	if err != nil {
		return err
	}
	ch <- prometheus.MustNewConstMetric(c.jobsRunning, prometheus.GaugeValue, float64(running))
	ch <- prometheus.MustNewConstMetric(c.jobsPending, prometheus.GaugeValue, float64(pending))

	// Fetch recent jobs for duration histogram before the fan-out.
	recentJobs, err := c.client.GetRecentJobs(ctx, time.Now().Add(-c.config.DurationLookback))
	if err != nil {
		c.logger.Warn("failed to fetch recent jobs for histogram", "err", err)
	} else {
		c.emitDurationHistogram(recentJobs, ch)
	}

	// Fan-out: one goroutine per template, each status call runs concurrently.
	// The semaphore limits total in-flight API calls across all templates.
	sem := make(chan struct{}, c.config.Concurrency)
	var wg sync.WaitGroup

	statuses := []string{"successful", "failed", "canceled", "error"}

	for _, tmpl := range templates {
		if !c.include(tmpl) {
			continue
		}
		wg.Add(1)
		go func(tmpl client.JobTemplate) {
			defer wg.Done()
			orgName := tmpl.SummaryFields.Organization.Name
			if orgName == "" {
				orgName = "unknown"
			}
			var statusWg sync.WaitGroup
			for _, status := range statuses {
				statusWg.Add(1)
				go func(status string) {
					defer statusWg.Done()
					sem <- struct{}{}
					defer func() { <-sem }()
					count, err := c.client.GetJobCount(ctx, tmpl.ID, status)
					if err != nil {
						c.logger.Warn("failed to get job count", "template", tmpl.Name, "status", status, "err", err)
						return
					}
					ch <- prometheus.MustNewConstMetric(c.jobsTotal, prometheus.GaugeValue,
						float64(count), orgName, tmpl.Name, status)
				}(status)
			}
			statusWg.Wait()
		}(tmpl)
	}
	wg.Wait()
	return nil
}

type histKey struct{ org, tmpl string }

type histData struct {
	count   uint64
	sum     float64
	buckets map[float64]uint64
}

func (c *Collector) emitDurationHistogram(jobs []client.Job, ch chan<- prometheus.Metric) {
	hists := make(map[histKey]*histData)

	for _, job := range jobs {
		org := job.SummaryFields.Organization.Name
		tmpl := job.SummaryFields.JobTemplate.Name
		if org == "" || tmpl == "" {
			continue
		}
		key := histKey{org, tmpl}
		if _, ok := hists[key]; !ok {
			h := &histData{buckets: make(map[float64]uint64, len(histBuckets))}
			for _, b := range histBuckets {
				h.buckets[b] = 0
			}
			hists[key] = h
		}
		h := hists[key]
		h.count++
		h.sum += job.Elapsed
		for _, b := range histBuckets {
			if job.Elapsed <= b {
				h.buckets[b]++
			}
		}
	}

	for key, h := range hists {
		ch <- prometheus.MustNewConstHistogram(c.jobDuration, h.count, h.sum, h.buckets, key.org, key.tmpl)
	}
}

func (c *Collector) Close() error { return nil }
