package platform

import (
	"context"
	"fmt"
	"log/slog"
	"regexp"
	"sync"

	"github.com/Dominik-esb/aap_exporter/internal/client"
	"github.com/alecthomas/kingpin/v2"
	"github.com/prometheus/client_golang/prometheus"
)

const Name = "platform"

// Config holds filter options for the platform collector.
type Config struct {
	IncludeOrgs *regexp.Regexp
	ExcludeOrgs *regexp.Regexp
}

func defaultConfig() Config {
	return Config{
		IncludeOrgs: regexp.MustCompile(`.+`),
		ExcludeOrgs: regexp.MustCompile(`^$`),
	}
}

// Collector emits per-org resource counts and platform-wide license metrics.
type Collector struct {
	config Config
	client client.Client
	logger *slog.Logger

	jobTemplatesTotal       *prometheus.Desc
	workflowTemplatesTotal  *prometheus.Desc
	projectsTotal           *prometheus.Desc
	inventoriesTotal        *prometheus.Desc
	hostsTotal              *prometheus.Desc
	schedulesTotal          *prometheus.Desc
	info                    *prometheus.Desc
	licenseExpiry           *prometheus.Desc
	licenseInstancesTotal   *prometheus.Desc
	licenseInstancesFree    *prometheus.Desc
	licenseInstancesCurrent *prometheus.Desc
}

// New returns a Collector with default config.
func New() *Collector {
	return &Collector{config: defaultConfig()}
}

// NewWithConfig returns a Collector with the given config (used in tests).
func NewWithConfig(cfg Config) *Collector {
	return &Collector{config: cfg}
}

// NewWithFlags registers CLI flags and returns a Collector.
func NewWithFlags(app *kingpin.Application) *Collector {
	c := New()
	var includeOrgs, excludeOrgs string

	app.Flag("collector.platform.include-orgs",
		"Regexp of organization names to include (default: .+)").
		Default(".+").StringVar(&includeOrgs)
	app.Flag("collector.platform.exclude-orgs",
		"Regexp of organization names to exclude (default: none)").
		Default("").StringVar(&excludeOrgs)

	app.Action(func(*kingpin.ParseContext) error {
		var err error
		c.config.IncludeOrgs, err = regexp.Compile(fmt.Sprintf("^(?:%s)$", includeOrgs))
		if err != nil {
			return fmt.Errorf("collector.platform.include-orgs: %w", err)
		}
		c.config.ExcludeOrgs, err = regexp.Compile(fmt.Sprintf("^(?:%s)$", excludeOrgs))
		if err != nil {
			return fmt.Errorf("collector.platform.exclude-orgs: %w", err)
		}
		return nil
	})
	return c
}

func (c *Collector) GetName() string { return Name }

func (c *Collector) Build(logger *slog.Logger, cl client.Client) error {
	c.logger = logger.With("collector", Name)
	c.client = cl
	org := []string{"organization"}
	c.jobTemplatesTotal = prometheus.NewDesc("aap_job_templates", "Job templates per organization.", org, nil)
	c.workflowTemplatesTotal = prometheus.NewDesc("aap_workflow_job_templates", "Workflow job templates per organization.", org, nil)
	c.projectsTotal = prometheus.NewDesc("aap_projects", "Projects per organization.", org, nil)
	c.inventoriesTotal = prometheus.NewDesc("aap_inventories", "Inventories per organization.", org, nil)
	c.hostsTotal = prometheus.NewDesc("aap_hosts", "Hosts per organization.", org, nil)
	c.schedulesTotal = prometheus.NewDesc("aap_schedules", "Schedules per organization.", org, nil)
	c.info = prometheus.NewDesc("aap_info", "AAP platform info (always 1).", []string{"version", "license_type"}, nil)
	c.licenseExpiry = prometheus.NewDesc("aap_license_expiry_seconds", "Seconds until license expiry.", nil, nil)
	c.licenseInstancesTotal = prometheus.NewDesc("aap_license_instances_limit", "Maximum managed hosts allowed by license.", nil, nil)
	c.licenseInstancesFree = prometheus.NewDesc("aap_license_instances_free", "Free managed host slots remaining.", nil, nil)
	c.licenseInstancesCurrent = prometheus.NewDesc("aap_license_instances_current", "Currently managed hosts.", nil, nil)
	return nil
}

func (c *Collector) include(name string) bool {
	return c.config.IncludeOrgs.MatchString(name) && !c.config.ExcludeOrgs.MatchString(name)
}

func (c *Collector) Collect(ctx context.Context, ch chan<- prometheus.Metric) error {
	orgs, err := c.client.GetOrganizations(ctx)
	if err != nil {
		return err
	}
	cfg, err := c.client.GetConfig(ctx)
	if err != nil {
		return err
	}

	ch <- prometheus.MustNewConstMetric(c.info, prometheus.GaugeValue, 1.0, cfg.Version, cfg.LicenseInfo.LicenseType)
	ch <- prometheus.MustNewConstMetric(c.licenseExpiry, prometheus.GaugeValue, cfg.LicenseInfo.TimeRemaining)
	ch <- prometheus.MustNewConstMetric(c.licenseInstancesTotal, prometheus.GaugeValue, float64(cfg.LicenseInfo.InstanceCount))
	ch <- prometheus.MustNewConstMetric(c.licenseInstancesFree, prometheus.GaugeValue, float64(cfg.LicenseInfo.FreeInstances))
	ch <- prometheus.MustNewConstMetric(c.licenseInstancesCurrent, prometheus.GaugeValue, float64(cfg.LicenseInfo.CurrentInstances))

	var wg sync.WaitGroup
	for _, org := range orgs {
		if !c.include(org.Name) {
			continue
		}
		wg.Add(1)
		go func(org client.Organization) {
			defer wg.Done()
			c.collectOrg(ctx, org, ch)
		}(org)
	}
	wg.Wait()
	return nil
}

type orgFetcher struct {
	desc *prometheus.Desc
	fn   func(context.Context, int) (int, error)
}

func (c *Collector) collectOrg(ctx context.Context, org client.Organization, ch chan<- prometheus.Metric) {
	fetchers := []orgFetcher{
		{c.jobTemplatesTotal, c.client.GetOrgJobTemplateCount},
		{c.workflowTemplatesTotal, c.client.GetOrgWorkflowTemplateCount},
		{c.projectsTotal, c.client.GetOrgProjectCount},
		{c.inventoriesTotal, c.client.GetOrgInventoryCount},
		{c.hostsTotal, c.client.GetOrgHostCount},
		{c.schedulesTotal, c.client.GetOrgScheduleCount},
	}
	var wg sync.WaitGroup
	for _, f := range fetchers {
		wg.Add(1)
		go func(f orgFetcher) {
			defer wg.Done()
			count, err := f.fn(ctx, org.ID)
			if err != nil {
				c.logger.Warn("failed org count", "org", org.Name, "err", err)
				return
			}
			ch <- prometheus.MustNewConstMetric(f.desc, prometheus.GaugeValue, float64(count), org.Name)
		}(f)
	}
	wg.Wait()
}

func (c *Collector) Close() error { return nil }
