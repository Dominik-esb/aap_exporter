# AAP Prometheus Exporter — Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Build a standalone Go Prometheus exporter that polls the AAP REST API and exposes per-org/per-template job metrics, platform resource counts, and instance health.

**Architecture:** Three independent collectors (`jobs`, `platform`, `instances`) implement a shared `Collector` interface and run concurrently inside a `Collection` orchestrator. A thin `APIClient` handles all HTTP, pagination, and bearer-token auth. Include/exclude regexp flags on each collector gate cardinality before any API call.

**Tech Stack:** Go 1.22, `github.com/alecthomas/kingpin/v2`, `github.com/prometheus/client_golang`, `github.com/stretchr/testify`

---

## File Map

| Path | Purpose |
|------|---------|
| `go.mod` | Module `github.com/eisenbergd/aap_exporter`, Go 1.22 |
| `Makefile` | `build`, `test`, `lint` targets |
| `cmd/aap_exporter/main.go` | Entry point: parse flags, build client, wire collectors, serve HTTP |
| `internal/client/types.go` | AAP API response structs (`JobTemplate`, `Organization`, `Job`, `Instance`, `AAPConfig`) |
| `internal/client/client.go` | `Client` interface + `APIClient` impl (token transport, pagination, URL resolution) |
| `internal/client/client_test.go` | `httptest.Server`-based tests for each client method |
| `internal/collector/collector.go` | `Collector` interface + `Collection` orchestrator (concurrent, timeout, meta-metrics) |
| `internal/collector/collector_test.go` | Mock-collector tests for orchestration behavior |
| `internal/collector/instances/instances.go` | Capacity, CPU, memory, info per node |
| `internal/collector/instances/instances_test.go` | Mock-client assertions via `testutil.CollectAndCompare` |
| `internal/collector/platform/platform.go` | Per-org template/project/inventory/host/schedule counts + license metrics |
| `internal/collector/platform/platform_test.go` | Mock-client assertions via `testutil.CollectAndCompare` |
| `internal/collector/jobs/jobs.go` | Per-template × per-status all-time counts, running/pending gauges, duration histogram |
| `internal/collector/jobs/jobs_test.go` | Mock-client assertions for counts, filter behavior, histogram |

---

## Task 1: Git init + module scaffold

**Files:**
- Create: `go.mod`
- Create: `Makefile`
- Create: directory tree

- [ ] **Step 1: Init git and create directory tree**

```bash
cd /Users/eisenbergd/Documents/Coding/Ansible_platform_exporter
git init
mkdir -p cmd/aap_exporter \
         internal/client \
         internal/collector/instances \
         internal/collector/platform \
         internal/collector/jobs
```

- [ ] **Step 2: Write go.mod**

Create `/Users/eisenbergd/Documents/Coding/Ansible_platform_exporter/go.mod`:

```
module github.com/eisenbergd/aap_exporter

go 1.22
```

- [ ] **Step 3: Fetch dependencies**

```bash
cd /Users/eisenbergd/Documents/Coding/Ansible_platform_exporter
go get github.com/alecthomas/kingpin/v2@v2.4.0
go get github.com/prometheus/client_golang@v1.20.0
go get github.com/stretchr/testify@v1.9.0
go mod tidy
```

Expected: `go.sum` created, no errors.

- [ ] **Step 4: Write Makefile**

Create `/Users/eisenbergd/Documents/Coding/Ansible_platform_exporter/Makefile`:

```makefile
.PHONY: build test lint clean

build:
	go build -o bin/aap_exporter ./cmd/aap_exporter/

test:
	go test ./... -race -count=1

lint:
	go vet ./...

clean:
	rm -rf bin/
```

- [ ] **Step 5: Commit**

```bash
cd /Users/eisenbergd/Documents/Coding/Ansible_platform_exporter
git add go.mod go.sum Makefile docs/
git commit -m "chore: init module, scaffold directories, add spec and plan"
```

---

## Task 2: API types

**Files:**
- Create: `internal/client/types.go`

- [ ] **Step 1: Write types.go**

Create `/Users/eisenbergd/Documents/Coding/Ansible_platform_exporter/internal/client/types.go`:

```go
package client

// JobTemplate is an AAP job template record.
type JobTemplate struct {
	ID   int    `json:"id"`
	Name string `json:"name"`
	SummaryFields struct {
		Organization struct {
			ID   int    `json:"id"`
			Name string `json:"name"`
		} `json:"organization"`
	} `json:"summary_fields"`
}

// Organization is an AAP organization record.
type Organization struct {
	ID   int    `json:"id"`
	Name string `json:"name"`
}

// Job is a completed AAP job record.
type Job struct {
	ID      int     `json:"id"`
	Elapsed float64 `json:"elapsed"`
	SummaryFields struct {
		Organization struct {
			Name string `json:"name"`
		} `json:"organization"`
		JobTemplate struct {
			Name string `json:"name"`
		} `json:"job_template"`
	} `json:"summary_fields"`
}

// Instance is an AAP execution or control node.
type Instance struct {
	Hostname         string  `json:"hostname"`
	NodeType         string  `json:"node_type"`
	Version          string  `json:"version"`
	Enabled          bool    `json:"enabled"`
	Capacity         float64 `json:"capacity"`
	ConsumedCapacity float64 `json:"consumed_capacity"`
	CPU              float64 `json:"cpu"`
	Memory           int64   `json:"memory"`
}

// AAPConfig holds platform config returned by /config/.
type AAPConfig struct {
	Version     string `json:"version"`
	LicenseInfo struct {
		LicenseType      string  `json:"license_type"`
		TimeRemaining    float64 `json:"time_remaining"`
		InstanceCount    int     `json:"instance_count"`
		FreeInstances    int     `json:"free_instances"`
		CurrentInstances int     `json:"current_instances"`
	} `json:"license_info"`
}
```

- [ ] **Step 2: Verify compile**

```bash
cd /Users/eisenbergd/Documents/Coding/Ansible_platform_exporter
go build ./internal/client/
```

Expected: no output (success).

- [ ] **Step 3: Commit**

```bash
git add internal/client/types.go
git commit -m "feat: AAP API response types"
```

---

## Task 3: API client

**Files:**
- Create: `internal/client/client.go`
- Create: `internal/client/client_test.go`

- [ ] **Step 1: Write failing tests**

Create `/Users/eisenbergd/Documents/Coding/Ansible_platform_exporter/internal/client/client_test.go`:

```go
package client_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/eisenbergd/aap_exporter/internal/client"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newTestClient(t *testing.T, handler http.HandlerFunc) (*httptest.Server, *client.APIClient) {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	c, err := client.New(srv.URL+"/api/controller/v2/", "testtoken", false)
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
		json.NewEncoder(w).Encode(map[string]any{"count": 17, "next": nil, "results": []any{}})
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
			json.NewEncoder(w).Encode(map[string]any{
				"count":   2,
				"next":    "/api/controller/v2/job_templates/?page=2&page_size=200",
				"results": []map[string]any{{"id": 1, "name": "template-one"}},
			})
		} else {
			json.NewEncoder(w).Encode(map[string]any{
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
		json.NewEncoder(w).Encode(map[string]any{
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
```

- [ ] **Step 2: Run to confirm compile failure**

```bash
cd /Users/eisenbergd/Documents/Coding/Ansible_platform_exporter
go test ./internal/client/ -v 2>&1 | head -20
```

Expected: `cannot find package` or `undefined: client.New`.

- [ ] **Step 3: Write client.go**

Create `/Users/eisenbergd/Documents/Coding/Ansible_platform_exporter/internal/client/client.go`:

```go
package client

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"time"
)

// Client is the interface collectors use to query AAP.
type Client interface {
	GetJobTemplates(ctx context.Context) ([]JobTemplate, error)
	GetJobCount(ctx context.Context, templateID int, status string) (int, error)
	GetOrganizations(ctx context.Context) ([]Organization, error)
	GetOrgJobTemplateCount(ctx context.Context, orgID int) (int, error)
	GetOrgWorkflowTemplateCount(ctx context.Context, orgID int) (int, error)
	GetOrgProjectCount(ctx context.Context, orgID int) (int, error)
	GetOrgInventoryCount(ctx context.Context, orgID int) (int, error)
	GetOrgHostCount(ctx context.Context, orgID int) (int, error)
	GetOrgScheduleCount(ctx context.Context, orgID int) (int, error)
	GetRecentJobs(ctx context.Context, since time.Time) ([]Job, error)
	GetInstances(ctx context.Context) ([]Instance, error)
	GetRunningJobCount(ctx context.Context) (int, error)
	GetPendingJobCount(ctx context.Context) (int, error)
	GetConfig(ctx context.Context) (*AAPConfig, error)
}

// APIClient implements Client against a real AAP instance.
type APIClient struct {
	base       *url.URL
	httpClient *http.Client
}

type tokenTransport struct {
	token string
	next  http.RoundTripper
}

func (t *tokenTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	r2 := r.Clone(r.Context())
	r2.Header.Set("Authorization", "Bearer "+t.token)
	r2.Header.Set("Accept", "application/json")
	return t.next.RoundTrip(r2)
}

// New constructs an APIClient. baseURL must end with a slash (e.g. https://host/api/controller/v2/).
func New(baseURL, token string, skipTLS bool) (*APIClient, error) {
	base, err := url.Parse(baseURL)
	if err != nil {
		return nil, fmt.Errorf("parse base URL: %w", err)
	}
	var inner http.RoundTripper = http.DefaultTransport
	if skipTLS {
		inner = &http.Transport{
			TLSClientConfig: &tls.Config{InsecureSkipVerify: true}, //nolint:gosec
		}
	}
	return &APIClient{
		base:       base,
		httpClient: &http.Client{Transport: &tokenTransport{token: token, next: inner}},
	}, nil
}

// resolve builds an absolute URL from a path that may be relative or absolute.
func (c *APIClient) resolve(path string) string {
	ref, _ := url.Parse(path)
	return c.base.ResolveReference(ref).String()
}

func (c *APIClient) getJSON(ctx context.Context, rawURL string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return err
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("GET %s: HTTP %d", rawURL, resp.StatusCode)
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

type listPage[T any] struct {
	Count   int    `json:"count"`
	Next    string `json:"next"`
	Results []T    `json:"results"`
}

func listAll[T any](ctx context.Context, c *APIClient, path string) ([]T, error) {
	var all []T
	rawURL := c.resolve(path)
	for rawURL != "" {
		var p listPage[T]
		if err := c.getJSON(ctx, rawURL, &p); err != nil {
			return nil, err
		}
		all = append(all, p.Results...)
		if p.Next == "" {
			break
		}
		rawURL = c.resolve(p.Next)
	}
	return all, nil
}

func countOnly(ctx context.Context, c *APIClient, path string) (int, error) {
	var p struct {
		Count int `json:"count"`
	}
	return p.Count, c.getJSON(ctx, c.resolve(path), &p)
}

func (c *APIClient) GetJobTemplates(ctx context.Context) ([]JobTemplate, error) {
	return listAll[JobTemplate](ctx, c, "job_templates/?page_size=200")
}

func (c *APIClient) GetJobCount(ctx context.Context, templateID int, status string) (int, error) {
	v := url.Values{}
	v.Set("job_template", strconv.Itoa(templateID))
	v.Set("status", status)
	v.Set("page_size", "1")
	return countOnly(ctx, c, "jobs/?"+v.Encode())
}

func (c *APIClient) GetOrganizations(ctx context.Context) ([]Organization, error) {
	return listAll[Organization](ctx, c, "organizations/?page_size=200")
}

func (c *APIClient) GetOrgJobTemplateCount(ctx context.Context, orgID int) (int, error) {
	return countOnly(ctx, c, fmt.Sprintf("organizations/%d/job_templates/?page_size=1", orgID))
}

func (c *APIClient) GetOrgWorkflowTemplateCount(ctx context.Context, orgID int) (int, error) {
	return countOnly(ctx, c, fmt.Sprintf("organizations/%d/workflow_job_templates/?page_size=1", orgID))
}

func (c *APIClient) GetOrgProjectCount(ctx context.Context, orgID int) (int, error) {
	return countOnly(ctx, c, fmt.Sprintf("organizations/%d/projects/?page_size=1", orgID))
}

func (c *APIClient) GetOrgInventoryCount(ctx context.Context, orgID int) (int, error) {
	return countOnly(ctx, c, fmt.Sprintf("organizations/%d/inventories/?page_size=1", orgID))
}

func (c *APIClient) GetOrgHostCount(ctx context.Context, orgID int) (int, error) {
	v := url.Values{}
	v.Set("inventory__organization", strconv.Itoa(orgID))
	v.Set("page_size", "1")
	return countOnly(ctx, c, "hosts/?"+v.Encode())
}

func (c *APIClient) GetOrgScheduleCount(ctx context.Context, orgID int) (int, error) {
	v := url.Values{}
	v.Set("unified_job_template__organization", strconv.Itoa(orgID))
	v.Set("page_size", "1")
	return countOnly(ctx, c, "schedules/?"+v.Encode())
}

func (c *APIClient) GetRecentJobs(ctx context.Context, since time.Time) ([]Job, error) {
	v := url.Values{}
	v.Set("finished__gt", since.UTC().Format(time.RFC3339))
	v.Set("page_size", "200")
	v.Set("order_by", "-finished")
	return listAll[Job](ctx, c, "jobs/?"+v.Encode())
}

func (c *APIClient) GetInstances(ctx context.Context) ([]Instance, error) {
	return listAll[Instance](ctx, c, "instances/?page_size=100")
}

func (c *APIClient) GetRunningJobCount(ctx context.Context) (int, error) {
	return countOnly(ctx, c, "jobs/?status=running&page_size=1")
}

func (c *APIClient) GetPendingJobCount(ctx context.Context) (int, error) {
	return countOnly(ctx, c, "jobs/?status=pending&page_size=1")
}

func (c *APIClient) GetConfig(ctx context.Context) (*AAPConfig, error) {
	var cfg AAPConfig
	return &cfg, c.getJSON(ctx, c.resolve("config/"), &cfg)
}
```

- [ ] **Step 4: Run tests**

```bash
cd /Users/eisenbergd/Documents/Coding/Ansible_platform_exporter
go test ./internal/client/ -v -race
```

Expected: all 4 tests PASS.

- [ ] **Step 5: Commit**

```bash
git add internal/client/client.go internal/client/client_test.go
git commit -m "feat: AAP API client with pagination and token auth"
```

---

## Task 4: Collector interface + orchestrator

**Files:**
- Create: `internal/collector/collector.go`
- Create: `internal/collector/collector_test.go`

- [ ] **Step 1: Write failing tests**

Create `/Users/eisenbergd/Documents/Coding/Ansible_platform_exporter/internal/collector/collector_test.go`:

```go
package collector_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/eisenbergd/aap_exporter/internal/client"
	"github.com/eisenbergd/aap_exporter/internal/collector"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var discardLogger = slog.New(slog.NewTextHandler(io.Discard, nil))

type goodCollector struct{}

func (g *goodCollector) GetName() string { return "good" }
func (g *goodCollector) Build(_ *slog.Logger, _ client.Client) error { return nil }
func (g *goodCollector) Close() error { return nil }
func (g *goodCollector) Collect(_ context.Context, ch chan<- prometheus.Metric) error {
	ch <- prometheus.MustNewConstMetric(
		prometheus.NewDesc("test_good_metric", "Test.", nil, nil),
		prometheus.GaugeValue, 1.0,
	)
	return nil
}

type badCollector struct{}

func (b *badCollector) GetName() string { return "bad" }
func (b *badCollector) Build(_ *slog.Logger, _ client.Client) error { return nil }
func (b *badCollector) Close() error { return nil }
func (b *badCollector) Collect(_ context.Context, ch chan<- prometheus.Metric) error {
	return errors.New("something broke")
}

func TestCollection_EmitsMetaMetrics(t *testing.T) {
	col := collector.NewCollection(map[string]collector.Collector{"good": &goodCollector{}}, 5*time.Second)
	reg := prometheus.NewRegistry()
	reg.MustRegister(col)

	mfs, err := reg.Gather()
	require.NoError(t, err)

	names := make(map[string]bool)
	for _, mf := range mfs {
		names[mf.GetName()] = true
	}
	assert.True(t, names["aap_collector_scrape_success"])
	assert.True(t, names["aap_collector_scrape_duration_seconds"])
	assert.True(t, names["aap_scrape_duration_seconds"])
	assert.True(t, names["test_good_metric"])
}

func TestCollection_FailedCollectorIsolated(t *testing.T) {
	col := collector.NewCollection(map[string]collector.Collector{
		"good": &goodCollector{},
		"bad":  &badCollector{},
	}, 5*time.Second)
	reg := prometheus.NewRegistry()
	reg.MustRegister(col)

	mfs, err := reg.Gather()
	require.NoError(t, err)

	names := make(map[string]bool)
	for _, mf := range mfs {
		names[mf.GetName()] = true
	}
	assert.True(t, names["test_good_metric"], "good collector must still emit metrics")

	for _, mf := range mfs {
		if mf.GetName() != "aap_collector_scrape_success" {
			continue
		}
		for _, m := range mf.GetMetric() {
			for _, l := range m.GetLabel() {
				if l.GetName() == "collector" && l.GetValue() == "bad" {
					assert.Equal(t, float64(0), m.GetGauge().GetValue(), "bad collector scrape_success should be 0")
				}
			}
		}
	}
}
```

- [ ] **Step 2: Run to confirm failure**

```bash
go test ./internal/collector/ -v 2>&1 | head -10
```

Expected: compile error — `collector.NewCollection` undefined.

- [ ] **Step 3: Write collector.go**

Create `/Users/eisenbergd/Documents/Coding/Ansible_platform_exporter/internal/collector/collector.go`:

```go
package collector

import (
	"context"
	"log/slog"
	"runtime/debug"
	"sync"
	"time"

	"github.com/eisenbergd/aap_exporter/internal/client"
	"github.com/prometheus/client_golang/prometheus"
)

// Collector is the interface every domain collector must satisfy.
type Collector interface {
	GetName() string
	Build(logger *slog.Logger, client client.Client) error
	Collect(ctx context.Context, ch chan<- prometheus.Metric) error
	Close() error
}

// Collection runs all collectors concurrently and emits per-collector meta-metrics.
type Collection struct {
	collectors    map[string]Collector
	scrapeTimeout time.Duration

	scrapeDuration          *prometheus.Desc
	collectorScrapeDuration *prometheus.Desc
	collectorScrapeSuccess  *prometheus.Desc
	collectorScrapeTimeout  *prometheus.Desc
}

// NewCollection builds a Collection. scrapeTimeout bounds the entire Collect call.
func NewCollection(collectors map[string]Collector, scrapeTimeout time.Duration) *Collection {
	return &Collection{
		collectors:    collectors,
		scrapeTimeout: scrapeTimeout,
		scrapeDuration: prometheus.NewDesc(
			"aap_scrape_duration_seconds", "Total duration of a scrape.", nil, nil),
		collectorScrapeDuration: prometheus.NewDesc(
			"aap_collector_scrape_duration_seconds", "Duration of a single collector scrape.",
			[]string{"collector"}, nil),
		collectorScrapeSuccess: prometheus.NewDesc(
			"aap_collector_scrape_success", "1 if the collector succeeded, 0 otherwise.",
			[]string{"collector"}, nil),
		collectorScrapeTimeout: prometheus.NewDesc(
			"aap_collector_scrape_timeout", "1 if the collector timed out.",
			[]string{"collector"}, nil),
	}
}

func (c *Collection) Describe(ch chan<- *prometheus.Desc) {
	ch <- c.scrapeDuration
	ch <- c.collectorScrapeDuration
	ch <- c.collectorScrapeSuccess
	ch <- c.collectorScrapeTimeout
}

type runResult struct {
	name     string
	duration time.Duration
	success  bool
	timeout  bool
}

// Collect implements prometheus.Collector. Runs all collectors concurrently.
func (c *Collection) Collect(ch chan<- prometheus.Metric) {
	start := time.Now()
	ctx, cancel := context.WithTimeout(context.Background(), c.scrapeTimeout)
	defer cancel()

	resultCh := make(chan runResult, len(c.collectors))
	var wg sync.WaitGroup

	for name, col := range c.collectors {
		wg.Add(1)
		go func(name string, col Collector) {
			defer wg.Done()
			resultCh <- c.runOne(ctx, name, col, ch)
		}(name, col)
	}

	wg.Wait()
	close(resultCh)

	for r := range resultCh {
		var sv, tv float64
		if r.success {
			sv = 1
		}
		if r.timeout {
			tv = 1
		}
		ch <- prometheus.MustNewConstMetric(c.collectorScrapeDuration, prometheus.GaugeValue, r.duration.Seconds(), r.name)
		ch <- prometheus.MustNewConstMetric(c.collectorScrapeSuccess, prometheus.GaugeValue, sv, r.name)
		ch <- prometheus.MustNewConstMetric(c.collectorScrapeTimeout, prometheus.GaugeValue, tv, r.name)
	}

	ch <- prometheus.MustNewConstMetric(c.scrapeDuration, prometheus.GaugeValue, time.Since(start).Seconds())
}

func (c *Collection) runOne(ctx context.Context, name string, col Collector, ch chan<- prometheus.Metric) (r runResult) {
	r.name = name
	t := time.Now()
	defer func() {
		if rec := recover(); rec != nil {
			slog.Error("collector panicked", "collector", name, "panic", rec, "stack", string(debug.Stack()))
		}
		r.duration = time.Since(t)
	}()

	err := col.Collect(ctx, ch)
	r.success = err == nil
	r.timeout = ctx.Err() != nil
	if err != nil {
		slog.Warn("collector error", "collector", name, "err", err)
	}
	return r
}
```

- [ ] **Step 4: Run tests**

```bash
go test ./internal/collector/ -v -race
```

Expected: `TestCollection_EmitsMetaMetrics` PASS, `TestCollection_FailedCollectorIsolated` PASS.

- [ ] **Step 5: Commit**

```bash
git add internal/collector/collector.go internal/collector/collector_test.go
git commit -m "feat: collector interface and concurrent orchestrator"
```

---

## Task 5: `instances` collector

**Files:**
- Create: `internal/collector/instances/instances.go`
- Create: `internal/collector/instances/instances_test.go`

- [ ] **Step 1: Write failing test**

Create `/Users/eisenbergd/Documents/Coding/Ansible_platform_exporter/internal/collector/instances/instances_test.go`:

```go
package instances_test

import (
	"context"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/eisenbergd/aap_exporter/internal/client"
	"github.com/eisenbergd/aap_exporter/internal/collector/instances"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"
	"github.com/stretchr/testify/require"
)

// noopClient satisfies client.Client; only GetInstances returns real data.
type noopClient struct{ insts []client.Instance }

func (n *noopClient) GetInstances(_ context.Context) ([]client.Instance, error) { return n.insts, nil }
func (n *noopClient) GetJobTemplates(_ context.Context) ([]client.JobTemplate, error) { return nil, nil }
func (n *noopClient) GetJobCount(_ context.Context, _ int, _ string) (int, error) { return 0, nil }
func (n *noopClient) GetOrganizations(_ context.Context) ([]client.Organization, error) { return nil, nil }
func (n *noopClient) GetOrgJobTemplateCount(_ context.Context, _ int) (int, error) { return 0, nil }
func (n *noopClient) GetOrgWorkflowTemplateCount(_ context.Context, _ int) (int, error) { return 0, nil }
func (n *noopClient) GetOrgProjectCount(_ context.Context, _ int) (int, error) { return 0, nil }
func (n *noopClient) GetOrgInventoryCount(_ context.Context, _ int) (int, error) { return 0, nil }
func (n *noopClient) GetOrgHostCount(_ context.Context, _ int) (int, error) { return 0, nil }
func (n *noopClient) GetOrgScheduleCount(_ context.Context, _ int) (int, error) { return 0, nil }
func (n *noopClient) GetRecentJobs(_ context.Context, _ time.Time) ([]client.Job, error) { return nil, nil }
func (n *noopClient) GetRunningJobCount(_ context.Context) (int, error) { return 0, nil }
func (n *noopClient) GetPendingJobCount(_ context.Context) (int, error) { return 0, nil }
func (n *noopClient) GetConfig(_ context.Context) (*client.AAPConfig, error) { return &client.AAPConfig{}, nil }

type wrap struct{ c *instances.Collector }
func (w *wrap) Describe(ch chan<- *prometheus.Desc) {}
func (w *wrap) Collect(ch chan<- prometheus.Metric) { _ = w.c.Collect(context.Background(), ch) }

func TestInstancesCollector(t *testing.T) {
	mc := &noopClient{insts: []client.Instance{
		{
			Hostname:         "ctrl.example.com",
			NodeType:         "control",
			Version:          "4.6.23",
			Enabled:          true,
			Capacity:         297,
			ConsumedCapacity: 10,
			CPU:              8,
			Memory:           1073741824,
		},
	}}

	c := instances.New()
	require.NoError(t, c.Build(slog.New(slog.NewTextHandler(io.Discard, nil)), mc))

	expected := `
# HELP aap_instance_capacity Capacity of the AAP node.
# TYPE aap_instance_capacity gauge
aap_instance_capacity{hostname="ctrl.example.com",node_type="control"} 297
# HELP aap_instance_consumed_capacity Consumed capacity of the AAP node.
# TYPE aap_instance_consumed_capacity gauge
aap_instance_consumed_capacity{hostname="ctrl.example.com",node_type="control"} 10
# HELP aap_instance_cpu_cores CPU cores on the AAP node.
# TYPE aap_instance_cpu_cores gauge
aap_instance_cpu_cores{hostname="ctrl.example.com"} 8
# HELP aap_instance_memory_bytes Memory bytes on the AAP node.
# TYPE aap_instance_memory_bytes gauge
aap_instance_memory_bytes{hostname="ctrl.example.com"} 1.073741824e+09
`
	err := testutil.CollectAndCompare(&wrap{c}, strings.NewReader(expected),
		"aap_instance_capacity",
		"aap_instance_consumed_capacity",
		"aap_instance_cpu_cores",
		"aap_instance_memory_bytes",
	)
	require.NoError(t, err)
}
```

- [ ] **Step 2: Run to confirm failure**

```bash
go test ./internal/collector/instances/ -v 2>&1 | head -10
```

Expected: compile error — `instances.New` undefined.

- [ ] **Step 3: Write instances.go**

Create `/Users/eisenbergd/Documents/Coding/Ansible_platform_exporter/internal/collector/instances/instances.go`:

```go
package instances

import (
	"context"
	"log/slog"

	"github.com/alecthomas/kingpin/v2"
	"github.com/eisenbergd/aap_exporter/internal/client"
	"github.com/prometheus/client_golang/prometheus"
)

const Name = "instances"

// Collector emits capacity, CPU, memory, and info for each AAP node.
type Collector struct {
	client client.Client
	logger *slog.Logger

	capacity         *prometheus.Desc
	consumedCapacity *prometheus.Desc
	cpuCores         *prometheus.Desc
	memoryBytes      *prometheus.Desc
	info             *prometheus.Desc
}

// New returns a Collector with defaults. Use NewWithFlags for CLI integration.
func New() *Collector { return &Collector{} }

// NewWithFlags registers no flags (instances has no filter options) but keeps the pattern consistent.
func NewWithFlags(_ *kingpin.Application) *Collector { return New() }

func (c *Collector) GetName() string { return Name }

func (c *Collector) Build(logger *slog.Logger, cl client.Client) error {
	c.logger = logger.With("collector", Name)
	c.client = cl

	c.capacity = prometheus.NewDesc("aap_instance_capacity", "Capacity of the AAP node.",
		[]string{"hostname", "node_type"}, nil)
	c.consumedCapacity = prometheus.NewDesc("aap_instance_consumed_capacity", "Consumed capacity of the AAP node.",
		[]string{"hostname", "node_type"}, nil)
	c.cpuCores = prometheus.NewDesc("aap_instance_cpu_cores", "CPU cores on the AAP node.",
		[]string{"hostname"}, nil)
	c.memoryBytes = prometheus.NewDesc("aap_instance_memory_bytes", "Memory bytes on the AAP node.",
		[]string{"hostname"}, nil)
	c.info = prometheus.NewDesc("aap_instance_info", "AAP node info (always 1).",
		[]string{"hostname", "node_type", "version", "enabled"}, nil)
	return nil
}

func (c *Collector) Collect(ctx context.Context, ch chan<- prometheus.Metric) error {
	insts, err := c.client.GetInstances(ctx)
	if err != nil {
		return err
	}
	for _, inst := range insts {
		enabled := "false"
		if inst.Enabled {
			enabled = "true"
		}
		ch <- prometheus.MustNewConstMetric(c.capacity, prometheus.GaugeValue, inst.Capacity, inst.Hostname, inst.NodeType)
		ch <- prometheus.MustNewConstMetric(c.consumedCapacity, prometheus.GaugeValue, inst.ConsumedCapacity, inst.Hostname, inst.NodeType)
		ch <- prometheus.MustNewConstMetric(c.cpuCores, prometheus.GaugeValue, inst.CPU, inst.Hostname)
		ch <- prometheus.MustNewConstMetric(c.memoryBytes, prometheus.GaugeValue, float64(inst.Memory), inst.Hostname)
		ch <- prometheus.MustNewConstMetric(c.info, prometheus.GaugeValue, 1.0, inst.Hostname, inst.NodeType, inst.Version, enabled)
	}
	return nil
}

func (c *Collector) Close() error { return nil }
```

- [ ] **Step 4: Run tests**

```bash
go test ./internal/collector/instances/ -v -race
```

Expected: `TestInstancesCollector` PASS.

- [ ] **Step 5: Commit**

```bash
git add internal/collector/instances/
git commit -m "feat: instances collector (capacity, CPU, memory, info)"
```

---

## Task 6: `platform` collector

**Files:**
- Create: `internal/collector/platform/platform.go`
- Create: `internal/collector/platform/platform_test.go`

- [ ] **Step 1: Write failing test**

Create `/Users/eisenbergd/Documents/Coding/Ansible_platform_exporter/internal/collector/platform/platform_test.go`:

```go
package platform_test

import (
	"context"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/eisenbergd/aap_exporter/internal/client"
	"github.com/eisenbergd/aap_exporter/internal/collector/platform"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"
	"github.com/stretchr/testify/require"
)

type mockClient struct {
	orgs       []client.Organization
	jtCount    map[int]int
	wjtCount   map[int]int
	projCount  map[int]int
	invCount   map[int]int
	hostCount  map[int]int
	schedCount map[int]int
	cfg        *client.AAPConfig
}

func (m *mockClient) GetOrganizations(_ context.Context) ([]client.Organization, error) { return m.orgs, nil }
func (m *mockClient) GetOrgJobTemplateCount(_ context.Context, id int) (int, error) { return m.jtCount[id], nil }
func (m *mockClient) GetOrgWorkflowTemplateCount(_ context.Context, id int) (int, error) { return m.wjtCount[id], nil }
func (m *mockClient) GetOrgProjectCount(_ context.Context, id int) (int, error) { return m.projCount[id], nil }
func (m *mockClient) GetOrgInventoryCount(_ context.Context, id int) (int, error) { return m.invCount[id], nil }
func (m *mockClient) GetOrgHostCount(_ context.Context, id int) (int, error) { return m.hostCount[id], nil }
func (m *mockClient) GetOrgScheduleCount(_ context.Context, id int) (int, error) { return m.schedCount[id], nil }
func (m *mockClient) GetConfig(_ context.Context) (*client.AAPConfig, error) { return m.cfg, nil }
func (m *mockClient) GetJobTemplates(_ context.Context) ([]client.JobTemplate, error) { return nil, nil }
func (m *mockClient) GetJobCount(_ context.Context, _ int, _ string) (int, error) { return 0, nil }
func (m *mockClient) GetRecentJobs(_ context.Context, _ time.Time) ([]client.Job, error) { return nil, nil }
func (m *mockClient) GetInstances(_ context.Context) ([]client.Instance, error) { return nil, nil }
func (m *mockClient) GetRunningJobCount(_ context.Context) (int, error) { return 0, nil }
func (m *mockClient) GetPendingJobCount(_ context.Context) (int, error) { return 0, nil }

type wrap struct{ c *platform.Collector }
func (w *wrap) Describe(ch chan<- *prometheus.Desc) {}
func (w *wrap) Collect(ch chan<- prometheus.Metric) { _ = w.c.Collect(context.Background(), ch) }

func TestPlatformCollector_OrgCounts(t *testing.T) {
	mc := &mockClient{
		orgs:       []client.Organization{{ID: 1, Name: "Ops"}},
		jtCount:    map[int]int{1: 5},
		wjtCount:   map[int]int{1: 2},
		projCount:  map[int]int{1: 3},
		invCount:   map[int]int{1: 4},
		hostCount:  map[int]int{1: 100},
		schedCount: map[int]int{1: 7},
		cfg: &client.AAPConfig{
			Version: "4.6.23",
			LicenseInfo: struct {
				LicenseType      string  `json:"license_type"`
				TimeRemaining    float64 `json:"time_remaining"`
				InstanceCount    int     `json:"instance_count"`
				FreeInstances    int     `json:"free_instances"`
				CurrentInstances int     `json:"current_instances"`
			}{
				LicenseType: "enterprise", TimeRemaining: 86400,
				InstanceCount: 6500, FreeInstances: 6400, CurrentInstances: 100,
			},
		},
	}

	c := platform.New()
	require.NoError(t, c.Build(slog.New(slog.NewTextHandler(io.Discard, nil)), mc))

	expected := `
# HELP aap_job_templates_total Job templates per organization.
# TYPE aap_job_templates_total gauge
aap_job_templates_total{organization="Ops"} 5
# HELP aap_license_expiry_seconds Seconds until license expiry.
# TYPE aap_license_expiry_seconds gauge
aap_license_expiry_seconds 86400
# HELP aap_license_instances_free Free managed host slots remaining.
# TYPE aap_license_instances_free gauge
aap_license_instances_free 6400
# HELP aap_license_instances_total Total allowed managed hosts.
# TYPE aap_license_instances_total gauge
aap_license_instances_total 6500
`
	err := testutil.CollectAndCompare(&wrap{c}, strings.NewReader(expected),
		"aap_job_templates_total",
		"aap_license_expiry_seconds",
		"aap_license_instances_free",
		"aap_license_instances_total",
	)
	require.NoError(t, err)
}

func TestPlatformCollector_ExcludeOrg(t *testing.T) {
	mc := &mockClient{
		orgs:    []client.Organization{{ID: 1, Name: "Ops"}, {ID: 2, Name: "Dev"}},
		jtCount: map[int]int{1: 5, 2: 3},
		cfg:     &client.AAPConfig{},
	}

	c := platform.NewWithConfig(platform.Config{
		IncludeOrgs: mustRegexp(`.+`),
		ExcludeOrgs: mustRegexp(`^(?:Dev)$`),
	})
	require.NoError(t, c.Build(slog.New(slog.NewTextHandler(io.Discard, nil)), mc))

	ch := make(chan prometheus.Metric, 100)
	require.NoError(t, c.Collect(context.Background(), ch))
	close(ch)

	var orgs []string
	for m := range ch {
		var dm dto.Metric
		require.NoError(t, m.Write(&dm))
		for _, l := range dm.GetLabel() {
			if l.GetName() == "organization" {
				orgs = append(orgs, l.GetValue())
			}
		}
	}
	require.Contains(t, orgs, "Ops")
	require.NotContains(t, orgs, "Dev")
}
```

- [ ] **Step 2: Run to confirm failure**

```bash
go test ./internal/collector/platform/ -v 2>&1 | head -10
```

Expected: compile error — `platform.New` undefined.

- [ ] **Step 3: Write platform.go**

Create `/Users/eisenbergd/Documents/Coding/Ansible_platform_exporter/internal/collector/platform/platform.go`:

```go
package platform

import (
	"context"
	"fmt"
	"log/slog"
	"regexp"
	"sync"

	"github.com/alecthomas/kingpin/v2"
	"github.com/eisenbergd/aap_exporter/internal/client"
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
	c.jobTemplatesTotal = prometheus.NewDesc("aap_job_templates_total", "Job templates per organization.", org, nil)
	c.workflowTemplatesTotal = prometheus.NewDesc("aap_workflow_job_templates_total", "Workflow job templates per organization.", org, nil)
	c.projectsTotal = prometheus.NewDesc("aap_projects_total", "Projects per organization.", org, nil)
	c.inventoriesTotal = prometheus.NewDesc("aap_inventories_total", "Inventories per organization.", org, nil)
	c.hostsTotal = prometheus.NewDesc("aap_hosts_total", "Hosts per organization.", org, nil)
	c.schedulesTotal = prometheus.NewDesc("aap_schedules_total", "Schedules per organization.", org, nil)
	c.info = prometheus.NewDesc("aap_info", "AAP platform info (always 1).", []string{"version", "license_type"}, nil)
	c.licenseExpiry = prometheus.NewDesc("aap_license_expiry_seconds", "Seconds until license expiry.", nil, nil)
	c.licenseInstancesTotal = prometheus.NewDesc("aap_license_instances_total", "Total allowed managed hosts.", nil, nil)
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
	for _, f := range fetchers {
		count, err := f.fn(ctx, org.ID)
		if err != nil {
			c.logger.Warn("failed org count", "org", org.Name, "err", err)
			continue
		}
		ch <- prometheus.MustNewConstMetric(f.desc, prometheus.GaugeValue, float64(count), org.Name)
	}
}

func (c *Collector) Close() error { return nil }
```

- [ ] **Step 4: Fix missing helpers in test file**

Add these to `platform_test.go` (at the top, after imports):

```go
import (
    // ... existing imports ...
    "regexp"
    dto "github.com/prometheus/client_model/go"
)

func mustRegexp(s string) *regexp.Regexp { return regexp.MustCompile(s) }
```

- [ ] **Step 5: Run tests**

```bash
go test ./internal/collector/platform/ -v -race
```

Expected: both tests PASS.

- [ ] **Step 6: Commit**

```bash
git add internal/collector/platform/
git commit -m "feat: platform collector with per-org counts and license metrics"
```

---

## Task 7: `jobs` collector

**Files:**
- Create: `internal/collector/jobs/jobs.go`
- Create: `internal/collector/jobs/jobs_test.go`

- [ ] **Step 1: Write failing tests**

Create `/Users/eisenbergd/Documents/Coding/Ansible_platform_exporter/internal/collector/jobs/jobs_test.go`:

```go
package jobs_test

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/eisenbergd/aap_exporter/internal/client"
	"github.com/eisenbergd/aap_exporter/internal/collector/jobs"
	dto "github.com/prometheus/client_model/go"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type mockClient struct {
	templates  []client.JobTemplate
	jobCounts  map[string]int // "templateID:status" -> count
	recentJobs []client.Job
	running    int
	pending    int
}

func (m *mockClient) GetJobTemplates(_ context.Context) ([]client.JobTemplate, error) { return m.templates, nil }
func (m *mockClient) GetJobCount(_ context.Context, id int, status string) (int, error) {
	return m.jobCounts[fmt.Sprintf("%d:%s", id, status)], nil
}
func (m *mockClient) GetRecentJobs(_ context.Context, _ time.Time) ([]client.Job, error) { return m.recentJobs, nil }
func (m *mockClient) GetRunningJobCount(_ context.Context) (int, error)                   { return m.running, nil }
func (m *mockClient) GetPendingJobCount(_ context.Context) (int, error)                   { return m.pending, nil }
func (m *mockClient) GetOrganizations(_ context.Context) ([]client.Organization, error)     { return nil, nil }
func (m *mockClient) GetOrgJobTemplateCount(_ context.Context, _ int) (int, error)          { return 0, nil }
func (m *mockClient) GetOrgWorkflowTemplateCount(_ context.Context, _ int) (int, error)     { return 0, nil }
func (m *mockClient) GetOrgProjectCount(_ context.Context, _ int) (int, error)              { return 0, nil }
func (m *mockClient) GetOrgInventoryCount(_ context.Context, _ int) (int, error)            { return 0, nil }
func (m *mockClient) GetOrgHostCount(_ context.Context, _ int) (int, error)                 { return 0, nil }
func (m *mockClient) GetOrgScheduleCount(_ context.Context, _ int) (int, error)             { return 0, nil }
func (m *mockClient) GetInstances(_ context.Context) ([]client.Instance, error)              { return nil, nil }
func (m *mockClient) GetConfig(_ context.Context) (*client.AAPConfig, error)                 { return &client.AAPConfig{}, nil }

type wrap struct{ c *jobs.Collector }
func (w *wrap) Describe(ch chan<- *prometheus.Desc) {}
func (w *wrap) Collect(ch chan<- prometheus.Metric) { _ = w.c.Collect(context.Background(), ch) }

func makeTemplate(id int, name, org string) client.JobTemplate {
	t := client.JobTemplate{ID: id, Name: name}
	t.SummaryFields.Organization.Name = org
	return t
}

func TestJobsCollector_Counts(t *testing.T) {
	mc := &mockClient{
		templates: []client.JobTemplate{makeTemplate(10, "deploy", "Ops")},
		jobCounts: map[string]int{
			"10:successful": 50, "10:failed": 3, "10:canceled": 1, "10:error": 0,
		},
		running: 2,
		pending: 1,
	}

	c := jobs.New()
	require.NoError(t, c.Build(slog.New(slog.NewTextHandler(io.Discard, nil)), mc))

	expected := `
# HELP aap_jobs_pending Currently pending AAP jobs.
# TYPE aap_jobs_pending gauge
aap_jobs_pending 1
# HELP aap_jobs_running Currently running AAP jobs.
# TYPE aap_jobs_running gauge
aap_jobs_running 2
# HELP aap_jobs_total All-time AAP job count by template and status.
# TYPE aap_jobs_total gauge
aap_jobs_total{job_template="deploy",organization="Ops",status="canceled"} 1
aap_jobs_total{job_template="deploy",organization="Ops",status="error"} 0
aap_jobs_total{job_template="deploy",organization="Ops",status="failed"} 3
aap_jobs_total{job_template="deploy",organization="Ops",status="successful"} 50
`
	err := testutil.CollectAndCompare(&wrap{c}, strings.NewReader(expected),
		"aap_jobs_total", "aap_jobs_running", "aap_jobs_pending",
	)
	require.NoError(t, err)
}

func TestJobsCollector_IncludeFilter(t *testing.T) {
	mc := &mockClient{
		templates: []client.JobTemplate{
			makeTemplate(1, "deploy", "Ops"),
			makeTemplate(2, "cleanup", "Ops"),
		},
		jobCounts: map[string]int{"1:successful": 5, "2:successful": 3},
	}

	c := jobs.NewWithConfig(jobs.Config{
		IncludeTemplates: regexp.MustCompile(`^(?:deploy)$`),
		ExcludeTemplates: regexp.MustCompile(`^$`),
		IncludeOrgs:      regexp.MustCompile(`.+`),
		ExcludeOrgs:      regexp.MustCompile(`^$`),
		Concurrency:      2,
		DurationLookback: 24 * time.Hour,
	})
	require.NoError(t, c.Build(slog.New(slog.NewTextHandler(io.Discard, nil)), mc))

	ch := make(chan prometheus.Metric, 100)
	require.NoError(t, c.Collect(context.Background(), ch))
	close(ch)

	var seen []string
	for m := range ch {
		var dm dto.Metric
		require.NoError(t, m.Write(&dm))
		for _, l := range dm.GetLabel() {
			if l.GetName() == "job_template" {
				seen = append(seen, l.GetValue())
			}
		}
	}
	assert.Contains(t, seen, "deploy")
	assert.NotContains(t, seen, "cleanup")
}

func TestJobsCollector_DurationHistogram(t *testing.T) {
	tmpl := makeTemplate(1, "deploy", "Ops")
	mc := &mockClient{
		templates: []client.JobTemplate{tmpl},
		jobCounts: map[string]int{"1:successful": 1},
		recentJobs: []client.Job{{
			ID:      999,
			Elapsed: 45.0,
		}},
	}
	mc.recentJobs[0].SummaryFields.Organization.Name = "Ops"
	mc.recentJobs[0].SummaryFields.JobTemplate.Name = "deploy"

	c := jobs.New()
	require.NoError(t, c.Build(slog.New(slog.NewTextHandler(io.Discard, nil)), mc))

	ch := make(chan prometheus.Metric, 100)
	require.NoError(t, c.Collect(context.Background(), ch))
	close(ch)

	var foundHistogram bool
	for m := range ch {
		var dm dto.Metric
		require.NoError(t, m.Write(&dm))
		if dm.GetHistogram() != nil {
			foundHistogram = true
			assert.Equal(t, uint64(1), dm.GetHistogram().GetSampleCount())
			assert.Equal(t, 45.0, dm.GetHistogram().GetSampleSum())
		}
	}
	assert.True(t, foundHistogram, "expected a histogram metric for job durations")
}
```

- [ ] **Step 2: Run to confirm failure**

```bash
go test ./internal/collector/jobs/ -v 2>&1 | head -10
```

Expected: compile error — `jobs.New` undefined.

- [ ] **Step 3: Write jobs.go**

Create `/Users/eisenbergd/Documents/Coding/Ansible_platform_exporter/internal/collector/jobs/jobs.go`:

```go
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
		Concurrency:      10,
		DurationLookback: 24 * time.Hour,
	}
}

// Collector emits per-template job status counts, running/pending gauges, and a duration histogram.
type Collector struct {
	config  Config
	client  client.Client
	logger  *slog.Logger

	jobsTotal    *prometheus.Desc
	jobsRunning  *prometheus.Desc
	jobsPending  *prometheus.Desc
	jobDuration  *prometheus.Desc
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
		"Number of parallel API calls for template fan-out (default: 10)").
		Default("10").IntVar(&c.config.Concurrency)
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
		"aap_jobs_total", "All-time AAP job count by template and status.",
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

	// Fan-out per-template count queries.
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
			sem <- struct{}{}
			defer func() { <-sem }()

			orgName := tmpl.SummaryFields.Organization.Name
			if orgName == "" {
				orgName = "unknown"
			}
			for _, status := range statuses {
				count, err := c.client.GetJobCount(ctx, tmpl.ID, status)
				if err != nil {
					c.logger.Warn("failed to get job count", "template", tmpl.Name, "status", status, "err", err)
					continue
				}
				ch <- prometheus.MustNewConstMetric(c.jobsTotal, prometheus.GaugeValue,
					float64(count), orgName, tmpl.Name, status)
			}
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
```

- [ ] **Step 4: Run tests**

```bash
go test ./internal/collector/jobs/ -v -race
```

Expected: all 3 tests PASS.

- [ ] **Step 5: Commit**

```bash
git add internal/collector/jobs/
git commit -m "feat: jobs collector with fan-out counts and duration histogram"
```

---

## Task 8: `main.go` — wire everything together

**Files:**
- Create: `cmd/aap_exporter/main.go`

- [ ] **Step 1: Write main.go**

Create `/Users/eisenbergd/Documents/Coding/Ansible_platform_exporter/cmd/aap_exporter/main.go`:

```go
package main

import (
	"log/slog"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/alecthomas/kingpin/v2"
	"github.com/eisenbergd/aap_exporter/internal/client"
	"github.com/eisenbergd/aap_exporter/internal/collector"
	"github.com/eisenbergd/aap_exporter/internal/collector/instances"
	"github.com/eisenbergd/aap_exporter/internal/collector/jobs"
	"github.com/eisenbergd/aap_exporter/internal/collector/platform"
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

	cl, err := client.New(*aapURL, token, *aapSkipTLS)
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
```

- [ ] **Step 2: Build the binary**

```bash
cd /Users/eisenbergd/Documents/Coding/Ansible_platform_exporter
go build ./cmd/aap_exporter/
```

Expected: `aap_exporter` binary in the current directory (no errors).

- [ ] **Step 3: Run full test suite**

```bash
go test ./... -race -count=1
```

Expected: all tests PASS, no race conditions.

- [ ] **Step 4: Commit**

```bash
git add cmd/aap_exporter/main.go
git commit -m "feat: main entrypoint with flag wiring and HTTP server"
```

---

## Task 9: Smoke test against real AAP

- [ ] **Step 1: Move binary to bin/ and run against real AAP**

```bash
cd /Users/eisenbergd/Documents/Coding/Ansible_platform_exporter
mkdir -p bin && go build -o bin/aap_exporter ./cmd/aap_exporter/

TOKEN=$(awk 'NR==1{print $1}' token.txt)
URL=$(awk 'NR==3{print $2}' token.txt)

./bin/aap_exporter \
  --aap.url="${URL}controller/v2/" \
  --aap.token="$TOKEN" \
  --aap.tls-skip-verify=false \
  --collectors.enabled="platform,instances" \
  --scrape.timeout=30s &

sleep 3
curl -s http://localhost:9269/metrics | grep "^aap_" | head -30
```

Expected: lines like:
```
aap_info{license_type="enterprise",version="4.6.23"} 1
aap_license_expiry_seconds 8.3786605e+07
aap_instance_capacity{hostname="...",node_type="control"} 297
aap_job_templates_total{organization="CCI"} ...
```

- [ ] **Step 2: Run jobs collector (limited scope to avoid long scrape)**

```bash
TOKEN=$(awk 'NR==1{print $1}' token.txt)
URL=$(awk 'NR==3{print $2}' token.txt)

./bin/aap_exporter \
  --aap.url="${URL}controller/v2/" \
  --aap.token="$TOKEN" \
  --aap.tls-skip-verify=false \
  --collectors.enabled="jobs" \
  --collector.jobs.include-orgs="^CCI$" \
  --collector.jobs.concurrency=5 \
  --web.listen-address=":9270" &

sleep 5
curl -s http://localhost:9270/metrics | grep "^aap_jobs" | head -20
```

Expected: `aap_jobs_total{...}` lines with real counts from the CCI org.

- [ ] **Step 3: Kill background processes**

```bash
pkill -f aap_exporter || true
```

- [ ] **Step 4: Final commit**

```bash
cd /Users/eisenbergd/Documents/Coding/Ansible_platform_exporter
git add bin/
echo "bin/" >> .gitignore
git add .gitignore
git commit -m "chore: add .gitignore for bin/"
```

---

## Self-Review Checklist

- [x] All 14 spec metrics are covered across the three collectors
- [x] Every filter flag from the spec is implemented (`include/exclude-templates`, `include/exclude-orgs` for jobs and platform)
- [x] `GetOrgScheduleCount` uses `?unified_job_template__organization=<id>` (verified against API)
- [x] License metrics are numeric gauges (`aap_license_expiry_seconds`, `aap_license_instances_*`), not label values
- [x] `aap_info` emits `version` and `license_type` as labels, value = 1
- [x] Type consistency: `jobs.Config`, `platform.Config`, `client.Client` interface, `collector.Collector` interface all consistent across tasks
- [x] No TBDs or placeholders
- [x] Each task is independently committable and produces working code
