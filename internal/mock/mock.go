// Package mock serves a synthetic AAP controller API with the endpoints the
// exporter uses, for tests and for trying the exporter without an AAP.
package mock

import (
	"encoding/json"
	"fmt"
	"hash/fnv"
	"net/http"
	"strconv"
	"time"
)

const base = "/api/controller/v2/"

var (
	orgNames      = []string{"Operations", "Platform", "Network", "Security"}
	templateNames = []string{"deploy", "patch", "backup", "health_check", "rollback", "cleanup"}
	statuses      = []string{"successful", "failed", "canceled", "error"}
)

// Options configures the mock.
type Options struct {
	// Token is the accepted bearer token.
	Token string
	// TemplatesPerOrg is the number of job templates per organization
	// (default 6).
	TemplatesPerOrg int
}

type object = map[string]any

type server struct {
	opts  Options
	start time.Time
}

// New returns the mock API.
func New(opts Options) http.Handler {
	if opts.TemplatesPerOrg <= 0 {
		opts.TemplatesPerOrg = len(templateNames)
	}
	// 30 days of job history.
	s := &server{opts: opts, start: time.Now().Add(-30 * 24 * time.Hour)}
	mux := http.NewServeMux()
	mux.HandleFunc("GET "+base+"organizations/", s.organizations)
	mux.HandleFunc("GET "+base+"organizations/{id}/{kind}/", s.orgCount)
	mux.HandleFunc("GET "+base+"hosts/", s.filteredCount("inventory__organization", 120))
	mux.HandleFunc("GET "+base+"schedules/", s.filteredCount("unified_job_template__organization", 9))
	mux.HandleFunc("GET "+base+"job_templates/", s.jobTemplates)
	mux.HandleFunc("GET "+base+"jobs/", s.jobs)
	mux.HandleFunc("GET "+base+"instances/", s.instances)
	mux.HandleFunc("GET "+base+"config/", s.config)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+opts.Token {
			http.Error(w, `{"detail":"Authentication credentials were not provided."}`, http.StatusUnauthorized)
			return
		}
		mux.ServeHTTP(w, r)
	})
}

func reply(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

func replyCount(w http.ResponseWriter, n int) {
	reply(w, object{"count": n, "next": nil, "results": []object{}})
}

// page answers with one page of items, like AAP: at most 200 per page and a
// host-relative next link.
func page(w http.ResponseWriter, r *http.Request, items []object) {
	q := r.URL.Query()
	size, err := strconv.Atoi(q.Get("page_size"))
	if err != nil || size < 1 {
		size = 25
	}
	size = min(size, 200)
	n, err := strconv.Atoi(q.Get("page"))
	if err != nil || n < 1 {
		n = 1
	}
	lo := min((n-1)*size, len(items))
	hi := min(lo+size, len(items))
	var next any
	if hi < len(items) {
		q.Set("page", strconv.Itoa(n+1))
		next = r.URL.Path + "?" + q.Encode()
	}
	reply(w, object{"count": len(items), "next": next, "results": items[lo:hi]})
}

func (s *server) organizations(w http.ResponseWriter, r *http.Request) {
	items := make([]object, len(orgNames))
	for i, n := range orgNames {
		items[i] = object{"id": i + 1, "name": n}
	}
	page(w, r, items)
}

func (s *server) orgCount(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.Atoi(r.PathValue("id"))
	n, ok := map[string]int{
		"job_templates": s.opts.TemplatesPerOrg, "workflow_job_templates": 2 * id, "projects": 3 * id, "inventories": 1 + id,
	}[r.PathValue("kind")]
	if !ok || id < 1 || id > len(orgNames) {
		http.NotFound(w, r)
		return
	}
	replyCount(w, n)
}

func (s *server) filteredCount(param string, perOrg int) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, _ := strconv.Atoi(r.URL.Query().Get(param))
		replyCount(w, perOrg*id)
	}
}

type template struct {
	id        int
	name, org string
}

func (s *server) templates() []template {
	var out []template
	for o, org := range orgNames {
		for i := range s.opts.TemplatesPerOrg {
			name := templateNames[i%len(templateNames)]
			if i >= len(templateNames) {
				name = fmt.Sprintf("%s_%d", name, i/len(templateNames)+1)
			}
			out = append(out, template{id: 100 + o*s.opts.TemplatesPerOrg + i, name: name, org: org})
		}
	}
	return out
}

func (s *server) jobTemplates(w http.ResponseWriter, r *http.Request) {
	var items []object
	for _, t := range s.templates() {
		items = append(items, object{"id": t.id, "name": t.name,
			"summary_fields": object{"organization": object{"name": t.org}}})
	}
	page(w, r, items)
}

func hash(a, b int) uint32 {
	h := fnv.New32a()
	_, _ = fmt.Fprintf(h, "%d/%d", a, b)
	return h.Sum32()
}

// Every template runs once per period; status and duration of run k are
// derived from a hash, so all answers agree with each other.
func period(id int) time.Duration { return time.Duration(20+id%7*10) * time.Minute }

func status(id, k int) string {
	switch p := hash(id, k) % 100; {
	case p < 85:
		return statuses[0]
	case p < 95:
		return statuses[1]
	case p < 98:
		return statuses[2]
	default:
		return statuses[3]
	}
}

func (s *server) jobs(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	now := time.Now()
	st := q.Get("status")
	if st == "running" || st == "pending" {
		n := int(hash(len(st), int(now.Unix()/60)) % 8)
		replyCount(w, n)
		return
	}
	if after, err := time.Parse(time.RFC3339, q.Get("finished__gt")); err == nil {
		var items []object
		for _, t := range s.templates() {
			p := period(t.id)
			for k := max(int(after.Sub(s.start)/p), 0) + 1; ; k++ {
				finished := s.start.Add(time.Duration(k) * p)
				if finished.After(now) {
					break
				}
				items = append(items, object{
					"id": t.id*100000 + k, "status": status(t.id, k), "finished": finished.UTC(),
					"elapsed": float64(10 + int(hash(k, t.id)%1200)*(1+t.id%3)),
					"summary_fields": object{
						"organization": object{"name": t.org}, "job_template": object{"name": t.name},
					},
				})
			}
		}
		page(w, r, items)
		return
	}
	id, _ := strconv.Atoi(q.Get("job_template"))
	n := 0
	for k := range int(now.Sub(s.start) / period(id)) {
		if status(id, k+1) == st {
			n++
		}
	}
	replyCount(w, n)
}

func (s *server) instances(w http.ResponseWriter, r *http.Request) {
	var items []object
	for i, kind := range []string{"control", "control", "execution", "execution", "execution"} {
		capacity := 100 + 50*(i%2)
		items = append(items, object{
			"hostname": fmt.Sprintf("aap-%s-%d.example.com", kind, i+1), "node_type": kind, "version": "4.6.23",
			"enabled": i != 4, "capacity": capacity,
			"consumed_capacity": float64(int(hash(i, int(time.Now().Unix()/60))) % capacity),
			"cpu":               "8.0", // AAP sends a quoted number
			"memory":            int64(32) << 30,
		})
	}
	page(w, r, items)
}

func (s *server) config(w http.ResponseWriter, _ *http.Request) {
	reply(w, object{"version": "4.6.23", "license_info": object{
		"license_type": "enterprise", "time_remaining": int64((200 * 24 * time.Hour).Seconds()),
		"instance_count": 2000, "free_instances": 800, "current_instances": 1200,
	}})
}
