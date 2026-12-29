// Package platform collects resource counts per organization, the AAP version
// and the license.
package platform

import (
	"context"

	"go.opentelemetry.io/otel/attribute"

	"github.com/Dominik-esb/aap_exporter/internal/client"
	"github.com/Dominik-esb/aap_exporter/internal/fanout"
	"github.com/Dominik-esb/aap_exporter/internal/filter"
	"github.com/Dominik-esb/aap_exporter/internal/snapshot"
)

const concurrency = 10

// API is the part of the AAP client this collector uses.
type API interface {
	GetOrganizations(ctx context.Context) ([]client.Organization, error)
	GetConfig(ctx context.Context) (*client.AAPConfig, error)
	GetOrgJobTemplateCount(ctx context.Context, orgID int) (int, error)
	GetOrgWorkflowTemplateCount(ctx context.Context, orgID int) (int, error)
	GetOrgProjectCount(ctx context.Context, orgID int) (int, error)
	GetOrgInventoryCount(ctx context.Context, orgID int) (int, error)
	GetOrgHostCount(ctx context.Context, orgID int) (int, error)
	GetOrgScheduleCount(ctx context.Context, orgID int) (int, error)
}

var (
	info           = snapshot.Desc{Name: "aap.info", Description: "AAP platform information (always 1)."}
	licenseExpiry  = snapshot.Desc{Name: "aap.license.expiry", Unit: "s", Description: "Time until the license expires."}
	licenseLimit   = snapshot.Desc{Name: "aap.license.instances.limit", Unit: "{host}", Description: "Managed hosts allowed by the license."}
	licenseFree    = snapshot.Desc{Name: "aap.license.instances.free", Unit: "{host}", Description: "Managed hosts left in the license."}
	licenseCurrent = snapshot.Desc{Name: "aap.license.instances.current", Unit: "{host}", Description: "Currently managed hosts."}

	jobTemplates      = snapshot.Desc{Name: "aap.job_templates", Unit: "{job_template}", Description: "Job templates per organization."}
	workflowTemplates = snapshot.Desc{Name: "aap.workflow_job_templates", Unit: "{workflow_job_template}", Description: "Workflow job templates per organization."}
	projects          = snapshot.Desc{Name: "aap.projects", Unit: "{project}", Description: "Projects per organization."}
	inventories       = snapshot.Desc{Name: "aap.inventories", Unit: "{inventory}", Description: "Inventories per organization."}
	hosts             = snapshot.Desc{Name: "aap.hosts", Unit: "{host}", Description: "Hosts per organization."}
	schedules         = snapshot.Desc{Name: "aap.schedules", Unit: "{schedule}", Description: "Schedules per organization."}
)

// Collector implements runner.Collector.
type Collector struct {
	api  API
	orgs filter.Filter
}

// New returns the platform collector. orgs selects organizations by name.
func New(api API, orgs filter.Filter) *Collector { return &Collector{api, orgs} }

// Name implements runner.Collector.
func (*Collector) Name() string { return "platform" }

// Collect implements runner.Collector.
func (c *Collector) Collect(ctx context.Context, s *snapshot.Snapshot) error {
	orgs, err := c.api.GetOrganizations(ctx)
	if err != nil {
		return err
	}
	cfg, err := c.api.GetConfig(ctx)
	if err != nil {
		return err
	}
	s.Set(info, 1, attribute.String("version", cfg.Version), attribute.String("license_type", cfg.LicenseInfo.LicenseType))
	s.Set(licenseExpiry, cfg.LicenseInfo.TimeRemaining)
	s.Set(licenseLimit, float64(cfg.LicenseInfo.InstanceCount))
	s.Set(licenseFree, float64(cfg.LicenseInfo.FreeInstances))
	s.Set(licenseCurrent, float64(cfg.LicenseInfo.CurrentInstances))

	counts := []struct {
		desc  snapshot.Desc
		fetch func(context.Context, int) (int, error)
	}{
		{jobTemplates, c.api.GetOrgJobTemplateCount},
		{workflowTemplates, c.api.GetOrgWorkflowTemplateCount},
		{projects, c.api.GetOrgProjectCount},
		{inventories, c.api.GetOrgInventoryCount},
		{hosts, c.api.GetOrgHostCount},
		{schedules, c.api.GetOrgScheduleCount},
	}
	var tasks []fanout.Task
	for _, org := range orgs {
		if !c.orgs.Match(org.Name) {
			continue
		}
		for _, count := range counts {
			tasks = append(tasks, func(ctx context.Context) error {
				n, err := count.fetch(ctx, org.ID)
				if err != nil {
					return err
				}
				s.Set(count.desc, float64(n), attribute.String("organization", org.Name))
				return nil
			})
		}
	}
	return fanout.Run(ctx, concurrency, tasks)
}
