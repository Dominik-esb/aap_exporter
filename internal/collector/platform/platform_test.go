package platform

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Dominik-esb/aap_exporter/internal/client"
	"github.com/Dominik-esb/aap_exporter/internal/fanout"
	"github.com/Dominik-esb/aap_exporter/internal/filter"
	"github.com/Dominik-esb/aap_exporter/internal/snapshot"
	"github.com/Dominik-esb/aap_exporter/internal/snapshot/snapshottest"
)

type fakeAPI struct{ hostsErr error }

func (fakeAPI) GetOrganizations(context.Context) ([]client.Organization, error) {
	return []client.Organization{{ID: 1, Name: "Ops"}, {ID: 2, Name: "Dev"}}, nil
}
func (fakeAPI) GetConfig(context.Context) (*client.AAPConfig, error) {
	cfg := &client.AAPConfig{Version: "4.6.23"}
	cfg.LicenseInfo.LicenseType = "enterprise"
	cfg.LicenseInfo.TimeRemaining = 86400
	cfg.LicenseInfo.InstanceCount = 6500
	cfg.LicenseInfo.FreeInstances = 6400
	cfg.LicenseInfo.CurrentInstances = 100
	return cfg, nil
}
func (fakeAPI) GetOrgJobTemplateCount(_ context.Context, id int) (int, error) { return 10 * id, nil }
func (fakeAPI) GetOrgWorkflowTemplateCount(_ context.Context, id int) (int, error) {
	return 20 * id, nil
}
func (fakeAPI) GetOrgProjectCount(_ context.Context, id int) (int, error)   { return 30 * id, nil }
func (fakeAPI) GetOrgInventoryCount(_ context.Context, id int) (int, error) { return 40 * id, nil }
func (f fakeAPI) GetOrgHostCount(_ context.Context, id int) (int, error)    { return 50 * id, f.hostsErr }
func (fakeAPI) GetOrgScheduleCount(_ context.Context, id int) (int, error)  { return 60 * id, nil }

func TestCollect_FiltersOrganizations(t *testing.T) {
	orgs, err := filter.New("", "Dev")
	require.NoError(t, err)
	s := snapshot.New()
	require.NoError(t, New(fakeAPI{}, orgs).Collect(context.Background(), s))
	assert.Equal(t, map[string]float64{
		"aap.info{license_type=enterprise,version=4.6.23}": 1,
		"aap.license.expiry{}":                             86400,
		"aap.license.instances.limit{}":                    6500,
		"aap.license.instances.free{}":                     6400,
		"aap.license.instances.current{}":                  100,
		"aap.job_templates{organization=Ops}":              10,
		"aap.workflow_job_templates{organization=Ops}":     20,
		"aap.projects{organization=Ops}":                   30,
		"aap.inventories{organization=Ops}":                40,
		"aap.hosts{organization=Ops}":                      50,
		"aap.schedules{organization=Ops}":                  60,
	}, snapshottest.Values(t, s))
}

func TestCollect_FailedCountIsMissingNotZero(t *testing.T) {
	s := snapshot.New()
	err := New(fakeAPI{hostsErr: errors.New("boom")}, filter.Filter{}).Collect(context.Background(), s)
	var pe *fanout.PartialError
	require.ErrorAs(t, err, &pe)
	assert.Equal(t, 2, pe.Failed)
	got := snapshottest.Values(t, s)
	assert.NotContains(t, got, "aap.hosts{organization=Ops}")
	assert.Contains(t, got, "aap.projects{organization=Ops}")
}
