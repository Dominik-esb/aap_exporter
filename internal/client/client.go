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
