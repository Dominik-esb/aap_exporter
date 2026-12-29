package mock_test

import (
	"context"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Dominik-esb/aap_exporter/internal/client"
	"github.com/Dominik-esb/aap_exporter/internal/mock"
)

func newClient(t *testing.T, token string) *client.APIClient {
	t.Helper()
	srv := httptest.NewServer(mock.New(mock.Options{Token: "secret", TemplatesPerOrg: 100}))
	t.Cleanup(srv.Close)
	c, err := client.New(client.Config{BaseURL: srv.URL + "/api/controller/v2/", Token: token})
	require.NoError(t, err)
	return c
}

func TestMock_RequiresToken(t *testing.T) {
	_, err := newClient(t, "wrong").GetOrganizations(context.Background())
	assert.Equal(t, "auth", client.ErrorType(err))
}

func TestMock_ServesEveryEndpoint(t *testing.T) {
	ctx, c := context.Background(), newClient(t, "secret")

	orgs, err := c.GetOrganizations(ctx)
	require.NoError(t, err)
	require.NotEmpty(t, orgs)

	templates, err := c.GetJobTemplates(ctx)
	require.NoError(t, err)
	assert.Len(t, templates, 100*len(orgs), "all pages are followed")

	total := 0
	for _, st := range []string{"successful", "failed", "canceled", "error"} {
		n, err := c.GetJobCount(ctx, templates[0].ID, st)
		require.NoError(t, err)
		total += n
	}
	assert.Positive(t, total)

	recent, err := c.GetRecentJobs(ctx, time.Now().Add(-3*time.Hour))
	require.NoError(t, err)
	require.NotEmpty(t, recent)
	assert.NotEmpty(t, recent[0].SummaryFields.JobTemplate.Name)
	assert.Positive(t, recent[0].Elapsed)

	for name, f := range map[string]func(context.Context, int) (int, error){
		"job templates": c.GetOrgJobTemplateCount, "workflows": c.GetOrgWorkflowTemplateCount,
		"projects": c.GetOrgProjectCount, "inventories": c.GetOrgInventoryCount,
		"hosts": c.GetOrgHostCount, "schedules": c.GetOrgScheduleCount,
	} {
		n, err := f(ctx, orgs[0].ID)
		require.NoError(t, err, name)
		assert.Positive(t, n, name)
	}

	insts, err := c.GetInstances(ctx)
	require.NoError(t, err)
	require.NotEmpty(t, insts)
	assert.Positive(t, float64(insts[0].CPU))

	_, err = c.GetRunningJobCount(ctx)
	require.NoError(t, err)
	_, err = c.GetPendingJobCount(ctx)
	require.NoError(t, err)

	cfg, err := c.GetConfig(ctx)
	require.NoError(t, err)
	assert.NotEmpty(t, cfg.Version)
	assert.Positive(t, cfg.LicenseInfo.TimeRemaining)
}
