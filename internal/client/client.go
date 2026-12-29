package client

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"golang.org/x/time/rate"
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

// Observer receives the outcome of every HTTP request, retries included.
// Implementations must be safe for concurrent use.
type Observer interface {
	// Request gets the path with IDs replaced by {id}, and the HTTP status
	// code (0 if there was no response, in which case err is set).
	Request(ctx context.Context, pathTemplate string, code int, err error, d time.Duration)
}

type nopObserver struct{}

func (nopObserver) Request(context.Context, string, int, error, time.Duration) {}

// Config configures an APIClient.
type Config struct {
	// BaseURL of the controller API, e.g. https://host/api/controller/v2/.
	BaseURL string
	Token   string
	// InsecureSkipVerify disables TLS certificate verification.
	InsecureSkipVerify bool
	// CAFile is a PEM bundle trusted in addition to the system roots.
	CAFile string
	// RateLimit is the request rate shared by all collectors, in requests
	// per second. 0 means no limit.
	RateLimit float64
	// Burst is the rate limiter burst (at least 1).
	Burst int
	// RequestTimeout bounds one HTTP request (default 30s).
	RequestTimeout time.Duration
	// MaxRetries for 429, 5xx and network errors. 0 disables retries.
	MaxRetries int
	// RetryBackoff is the first retry delay; it doubles per attempt
	// (default 1s).
	RetryBackoff time.Duration
	UserAgent    string
	Observer     Observer
}

// APIClient implements Client against a real AAP instance. It only sends GET
// requests, and only to the host of the base URL.
type APIClient struct {
	cfg     Config
	base    *url.URL
	http    *http.Client
	limiter *rate.Limiter
}

// New constructs an APIClient. It does not contact AAP.
func New(cfg Config) (*APIClient, error) {
	base, err := url.Parse(cfg.BaseURL)
	if err != nil {
		return nil, fmt.Errorf("parse base URL: %w", err)
	}
	if (base.Scheme != "https" && base.Scheme != "http") || base.Host == "" {
		return nil, fmt.Errorf("base URL %q must be an http(s) URL", cfg.BaseURL)
	}
	if !strings.HasSuffix(base.Path, "/") {
		base.Path += "/"
	}
	if cfg.Token == "" {
		return nil, errors.New("token is empty")
	}
	if cfg.RequestTimeout <= 0 {
		cfg.RequestTimeout = 30 * time.Second
	}
	if cfg.RetryBackoff <= 0 {
		cfg.RetryBackoff = time.Second
	}
	if cfg.UserAgent == "" {
		cfg.UserAgent = "aap_exporter"
	}
	if cfg.Observer == nil {
		cfg.Observer = nopObserver{}
	}
	limit := rate.Inf
	if cfg.RateLimit > 0 {
		limit = rate.Limit(cfg.RateLimit)
	}

	tlsCfg := &tls.Config{MinVersion: tls.VersionTLS12, InsecureSkipVerify: cfg.InsecureSkipVerify} //nolint:gosec // opt-in flag
	if cfg.CAFile != "" {
		if tlsCfg.RootCAs, err = loadCA(cfg.CAFile); err != nil {
			return nil, err
		}
	}
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.TLSClientConfig = tlsCfg
	tr.MaxIdleConnsPerHost = 20

	return &APIClient{
		cfg:  cfg,
		base: base,
		http: &http.Client{
			Transport: tr,
			Timeout:   cfg.RequestTimeout,
			// A redirect is an error: following it could send the token to
			// another host.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
		limiter: rate.NewLimiter(limit, max(cfg.Burst, 1)),
	}, nil
}

func loadCA(file string) (*x509.CertPool, error) {
	pem, err := os.ReadFile(file)
	if err != nil {
		return nil, fmt.Errorf("read CA file: %w", err)
	}
	pool, err := x509.SystemCertPool()
	if err != nil {
		pool = x509.NewCertPool()
	}
	if !pool.AppendCertsFromPEM(pem) {
		return nil, fmt.Errorf("CA file %s contains no PEM certificates", file)
	}
	return pool, nil
}

// StatusError is a non-200 answer from AAP.
type StatusError struct {
	Path   string
	Status int
}

func (e *StatusError) Error() string { return fmt.Sprintf("GET %s: HTTP %d", e.Path, e.Status) }

var errDecode = errors.New("decode response")

// ErrorType maps an error to a small set of values for the error.type
// attribute. It returns "" for nil.
func ErrorType(err error) string {
	var se *StatusError
	var ne net.Error
	switch {
	case err == nil:
		return ""
	case errors.Is(err, context.Canceled):
		return "canceled"
	case errors.Is(err, context.DeadlineExceeded):
		return "timeout"
	case errors.As(err, &se):
		switch {
		case se.Status == http.StatusUnauthorized || se.Status == http.StatusForbidden:
			return "auth"
		case se.Status == http.StatusTooManyRequests:
			return "throttled"
		case se.Status >= 500:
			return "http_5xx"
		case se.Status >= 400:
			return "http_4xx"
		default:
			return "http_other"
		}
	case errors.Is(err, errDecode):
		return "decode"
	case errors.As(err, &ne) && ne.Timeout():
		return "timeout"
	default:
		return "network"
	}
}

// resolve turns a path relative to the base URL, or a "next" link, into an
// absolute URL. Links to other hosts are refused because every request
// carries the token.
func (c *APIClient) resolve(ref string) (*url.URL, error) {
	u, err := c.base.Parse(ref)
	if err != nil {
		return nil, err
	}
	if u.Scheme != c.base.Scheme || u.Host != c.base.Host {
		return nil, fmt.Errorf("refusing link to %s://%s: not the configured AAP host", u.Scheme, u.Host)
	}
	return u, nil
}

// getJSON fetches ref and decodes it into out. 429, 5xx and network errors
// are retried.
func (c *APIClient) getJSON(ctx context.Context, ref string, out any) error {
	u, err := c.resolve(ref)
	if err != nil {
		return err
	}
	for attempt := 0; ; attempt++ {
		if err := c.limiter.Wait(ctx); err != nil {
			if ctx.Err() == nil {
				// The limiter gives up early if the deadline would pass.
				return fmt.Errorf("rate limiter: %w", context.DeadlineExceeded)
			}
			return err
		}
		body, wait, err := c.do(ctx, u)
		if err == nil {
			if err := json.Unmarshal(body, out); err != nil {
				return fmt.Errorf("%w: GET %s: %v", errDecode, u.Path, err)
			}
			return nil
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if attempt >= c.cfg.MaxRetries || !retryable(err) {
			return err
		}
		if wait < 0 {
			wait = min(c.cfg.RetryBackoff<<min(attempt, 10), time.Minute)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(wait):
		}
	}
}

func retryable(err error) bool {
	switch ErrorType(err) {
	case "throttled", "http_5xx", "network", "timeout":
		return true
	}
	return false
}

// do sends one GET. wait is the server's Retry-After, or negative if it sent
// none.
func (c *APIClient) do(ctx context.Context, u *url.URL) (body []byte, wait time.Duration, err error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, -1, err
	}
	req.Header.Set("Authorization", "Bearer "+c.cfg.Token)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", c.cfg.UserAgent)

	start := time.Now()
	code := 0
	defer func() { c.cfg.Observer.Request(ctx, pathTemplate(u.Path), code, err, time.Since(start)) }()
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, -1, err
	}
	defer func() { _ = resp.Body.Close() }()
	code = resp.StatusCode
	body, err = io.ReadAll(resp.Body)
	if err != nil {
		return nil, -1, err
	}
	if code != http.StatusOK {
		return nil, retryAfter(resp.Header.Get("Retry-After")), &StatusError{Path: u.Path, Status: code}
	}
	return body, -1, nil
}

func retryAfter(h string) time.Duration {
	if s, err := strconv.Atoi(h); err == nil && s >= 0 {
		return time.Duration(s) * time.Second
	}
	if t, err := http.ParseTime(h); err == nil {
		return max(time.Until(t), 0)
	}
	return -1
}

var idSegment = regexp.MustCompile(`/\d+/`)

// pathTemplate replaces numeric path segments, so that metrics do not get one
// series per organization ID.
func pathTemplate(path string) string { return idSegment.ReplaceAllString(path, "/{id}/") }

type listPage[T any] struct {
	Count   int    `json:"count"`
	Next    string `json:"next"`
	Results []T    `json:"results"`
}

func listAll[T any](ctx context.Context, c *APIClient, path string) ([]T, error) {
	var all []T
	for path != "" {
		var p listPage[T]
		if err := c.getJSON(ctx, path, &p); err != nil {
			return nil, err
		}
		all = append(all, p.Results...)
		path = p.Next
	}
	return all, nil
}

func countOnly(ctx context.Context, c *APIClient, path string) (int, error) {
	var p struct {
		Count int `json:"count"`
	}
	err := c.getJSON(ctx, path, &p)
	return p.Count, err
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
	err := c.getJSON(ctx, "config/", &cfg)
	return &cfg, err
}
