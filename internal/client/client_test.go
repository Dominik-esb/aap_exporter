package client_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Dominik-esb/aap_exporter/internal/client"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newTestClient(t *testing.T, handler http.HandlerFunc) (*httptest.Server, *client.APIClient) {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	c, err := client.New(client.Config{BaseURL: srv.URL + "/api/controller/v2/", Token: "testtoken"})
	require.NoError(t, err)
	return srv, c
}

func TestGetJobCount(t *testing.T) {
	_, c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "Bearer testtoken", r.Header.Get("Authorization"))
		assert.Equal(t, "/api/controller/v2/jobs/", r.URL.Path)
		assert.Equal(t, "1", r.URL.Query().Get("page_size"))
		assert.Equal(t, "successful", r.URL.Query().Get("status"))
		assert.Equal(t, "42", r.URL.Query().Get("job_template"))
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"count": 17, "next": nil, "results": []any{}})
	})
	count, err := c.GetJobCount(context.Background(), 42, "successful")
	require.NoError(t, err)
	assert.Equal(t, 17, count)
}

func TestGetJobTemplates_Pagination(t *testing.T) {
	page := 0
	_, c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		page++
		if page == 1 {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"count":   2,
				"next":    "/api/controller/v2/job_templates/?page=2&page_size=200",
				"results": []map[string]any{{"id": 1, "name": "template-one"}},
			})
		} else {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"count":   2,
				"next":    nil,
				"results": []map[string]any{{"id": 2, "name": "template-two"}},
			})
		}
	})
	templates, err := c.GetJobTemplates(context.Background())
	require.NoError(t, err)
	require.Len(t, templates, 2)
	assert.Equal(t, "template-one", templates[0].Name)
	assert.Equal(t, "template-two", templates[1].Name)
}

func TestClient_Non200ReturnsError(t *testing.T) {
	_, c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
	})
	_, err := c.GetRunningJobCount(context.Background())
	assert.Error(t, err)
}

func TestGetRecentJobs_DateFilter(t *testing.T) {
	_, c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/api/controller/v2/jobs/", r.URL.Path)
		assert.NotEmpty(t, r.URL.Query().Get("finished__gt"))
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"count":   1,
			"next":    nil,
			"results": []map[string]any{{"id": 1, "elapsed": 45.5}},
		})
	})
	jobs, err := c.GetRecentJobs(context.Background(), time.Now().Add(-24*time.Hour))
	require.NoError(t, err)
	require.Len(t, jobs, 1)
	assert.Equal(t, 45.5, jobs[0].Elapsed)
}
