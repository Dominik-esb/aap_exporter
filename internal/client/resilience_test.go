package client_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Dominik-esb/aap_exporter/internal/client"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newConfigured(t *testing.T, cfg client.Config, h http.HandlerFunc) *client.APIClient {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	cfg.BaseURL = srv.URL + "/api/controller/v2/"
	cfg.Token = "testtoken"
	cfg.RetryBackoff = time.Millisecond
	c, err := client.New(cfg)
	require.NoError(t, err)
	return c
}

func writeCount(w http.ResponseWriter, n int) {
	_ = json.NewEncoder(w).Encode(map[string]any{"count": n})
}

// otherHost records whether a request (and its token) reached a host that is
// not the configured AAP.
func otherHost(t *testing.T) (string, *atomic.Int64) {
	t.Helper()
	var hits atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		writeCount(w, 1)
	}))
	t.Cleanup(srv.Close)
	return srv.URL, &hits
}

func TestClient_RedirectDoesNotLeakToken(t *testing.T) {
	other, hits := otherHost(t)
	c := newConfigured(t, client.Config{}, func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other+"/", http.StatusFound)
	})
	_, err := c.GetRunningJobCount(context.Background())
	require.Error(t, err)
	assert.Zero(t, hits.Load(), "request with token followed a redirect to another host")
}

func TestClient_NextPageOnOtherHostIsRefused(t *testing.T) {
	other, hits := otherHost(t)
	c := newConfigured(t, client.Config{}, func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"next": other + "/x", "results": []any{}})
	})
	_, err := c.GetInstances(context.Background())
	require.Error(t, err)
	assert.Zero(t, hits.Load(), "token was sent to the host in the next link")
}

func TestClient_RetriesServerErrorsAndThrottling(t *testing.T) {
	for _, status := range []int{http.StatusBadGateway, http.StatusTooManyRequests} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			var calls atomic.Int64
			c := newConfigured(t, client.Config{MaxRetries: 2}, func(w http.ResponseWriter, _ *http.Request) {
				if calls.Add(1) < 3 {
					w.Header().Set("Retry-After", "0")
					w.WriteHeader(status)
					return
				}
				writeCount(w, 7)
			})
			n, err := c.GetRunningJobCount(context.Background())
			require.NoError(t, err)
			assert.Equal(t, 7, n)
		})
	}
}

func TestClient_GivesUpAfterMaxRetries(t *testing.T) {
	var calls atomic.Int64
	c := newConfigured(t, client.Config{MaxRetries: 1}, func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusBadGateway)
	})
	_, err := c.GetRunningJobCount(context.Background())
	assert.Equal(t, "http_5xx", client.ErrorType(err))
	assert.EqualValues(t, 2, calls.Load())
}

func TestClient_AuthErrorIsNotRetried(t *testing.T) {
	var calls atomic.Int64
	c := newConfigured(t, client.Config{MaxRetries: 3}, func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusUnauthorized)
	})
	_, err := c.GetRunningJobCount(context.Background())
	assert.Equal(t, "auth", client.ErrorType(err))
	assert.EqualValues(t, 1, calls.Load())
}

func TestClient_RequestTimeout(t *testing.T) {
	c := newConfigured(t, client.Config{RequestTimeout: 20 * time.Millisecond}, func(_ http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-time.After(2 * time.Second):
		}
	})
	_, err := c.GetRunningJobCount(context.Background())
	assert.Equal(t, "timeout", client.ErrorType(err))
}

func TestClient_RateLimit(t *testing.T) {
	c := newConfigured(t, client.Config{RateLimit: 50, Burst: 1}, func(w http.ResponseWriter, _ *http.Request) {
		writeCount(w, 1)
	})
	start := time.Now()
	for range 6 {
		_, err := c.GetRunningJobCount(context.Background())
		require.NoError(t, err)
	}
	// 5 waits of 20ms after the first request.
	assert.GreaterOrEqual(t, time.Since(start), 90*time.Millisecond)
}

type recorder struct {
	mu    sync.Mutex
	paths []string
	codes []int
}

func (r *recorder) Request(_ context.Context, template string, code int, _ error, _ time.Duration) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.paths = append(r.paths, template)
	r.codes = append(r.codes, code)
}

// Organization IDs must not end up in metric attributes.
func TestClient_ObserverGetsPathTemplate(t *testing.T) {
	rec := &recorder{}
	c := newConfigured(t, client.Config{Observer: rec}, func(w http.ResponseWriter, _ *http.Request) {
		writeCount(w, 1)
	})
	_, err := c.GetOrgProjectCount(context.Background(), 42)
	require.NoError(t, err)
	assert.Equal(t, []string{"/api/controller/v2/organizations/{id}/projects/"}, rec.paths)
	assert.Equal(t, []int{200}, rec.codes)
}

func TestNew_RejectsBadConfig(t *testing.T) {
	for name, cfg := range map[string]client.Config{
		"no host":    {BaseURL: "aap.example.com", Token: "t"},
		"no token":   {BaseURL: "https://aap.example.com/api/controller/v2/"},
		"missing CA": {BaseURL: "https://aap.example.com/", Token: "t", CAFile: "/does/not/exist"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := client.New(cfg)
			assert.Error(t, err)
		})
	}
}

// A base URL without the trailing slash used to drop its last path element.
func TestNew_AddsTrailingSlash(t *testing.T) {
	var path string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path = r.URL.Path
		writeCount(w, 1)
	}))
	defer srv.Close()
	c, err := client.New(client.Config{BaseURL: srv.URL + "/api/controller/v2", Token: "t"})
	require.NoError(t, err)
	_, err = c.GetRunningJobCount(context.Background())
	require.NoError(t, err)
	assert.Equal(t, "/api/controller/v2/jobs/", path)
}
