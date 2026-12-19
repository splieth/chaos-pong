package gcp

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync"
	"testing"

	"github.com/splieth/chaos-pong/chaos"
)

const (
	fakeProject = "chaos-project"
	fakeZone    = "europe-west1-b"
)

// fakeGCP is a Compute Engine with one zone that serves one instance per
// page. The provider talks to it over HTTP like it does to the real one.
type fakeGCP struct {
	mu        sync.Mutex
	instances []*fakeInstance
	created   int

	// fail makes an operation fail, by name.
	fail map[string]bool
	// forbidden takes away the permission to delete.
	forbidden bool

	url string

	checks int
}

type fakeInstance struct {
	Name   string            `json:"name"`
	Status string            `json:"status"`
	Labels map[string]string `json:"labels"`
}

// newFake starts the fake and makes the provider use it.
func newFake(t *testing.T) *fakeGCP {
	t.Helper()
	fake := &fakeGCP{fail: map[string]bool{}}

	const zone = "/compute/v1/projects/" + fakeProject + "/zones/" + fakeZone
	mux := http.NewServeMux()
	mux.HandleFunc("GET "+zone+"/instances", fake.list)
	mux.HandleFunc("DELETE "+zone+"/instances/{name}", fake.delete)
	mux.HandleFunc("POST "+zone+"/instances/{name}/testIamPermissions", fake.testIamPermissions)
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	fake.url = server.URL

	real := newClient
	newClient = func() (*compute, error) {
		return &compute{http: server.Client(), endpoint: server.URL}, nil
	}
	t.Cleanup(func() { newClient = real })
	return fake
}

func (f *fakeGCP) add(status string, labels map[string]string) *fakeInstance {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.created++
	instance := &fakeInstance{Name: fmt.Sprint("instance-", f.created), Status: status, Labels: labels}
	f.instances = append(f.instances, instance)
	return instance
}

// --- chaostest.Cloud ---

func (f *fakeGCP) Add(tags map[string]string) []string {
	return []string{f.add(running, tags).Name}
}

func (f *fakeGCP) Alive() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var alive []string
	for _, instance := range f.instances {
		if instance.Status == running {
			alive = append(alive, instance.Name)
		}
	}
	return alive
}

func (f *fakeGCP) Open(env chaos.Env) (chaos.Stage, error) {
	return provider{}.Open(context.Background(), env, chaos.ProviderConfig{
		Options: map[string]string{"project": fakeProject, "zone": fakeZone},
	})
}

// --- Compute Engine ---

func (f *fakeGCP) list(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.refuses(w, "list") {
		return
	}
	page := map[string]any{"kind": "compute#instanceList"}
	if start, _ := strconv.Atoi(r.URL.Query().Get("pageToken")); start < len(f.instances) {
		page["items"] = f.instances[start : start+1]
		if start+1 < len(f.instances) {
			page["nextPageToken"] = strconv.Itoa(start + 1)
		}
	}
	_ = json.NewEncoder(w).Encode(page)
}

func (f *fakeGCP) delete(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.refuses(w, "delete") {
		return
	}
	instance := f.instance(r.PathValue("name"))
	if instance == nil {
		http.NotFound(w, r)
		return
	}
	instance.Status = "STOPPING"
	_ = json.NewEncoder(w).Encode(map[string]any{"kind": "compute#operation", "name": "operation-1", "status": "RUNNING"})
}

func (f *fakeGCP) testIamPermissions(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.refuses(w, "testIamPermissions") {
		return
	}
	if f.instance(r.PathValue("name")) == nil {
		http.NotFound(w, r)
		return
	}
	f.checks++
	var asked struct {
		Permissions []string `json:"permissions"`
	}
	_ = json.NewDecoder(r.Body).Decode(&asked)
	if f.forbidden {
		asked.Permissions = nil
	}
	_ = json.NewEncoder(w).Encode(asked)
}

func (f *fakeGCP) refuses(w http.ResponseWriter, operation string) bool {
	if !f.fail[operation] {
		return false
	}
	w.WriteHeader(http.StatusForbidden)
	_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]any{"code": 403, "message": "denied"}})
	return true
}

func (f *fakeGCP) instance(name string) *fakeInstance {
	for _, instance := range f.instances {
		if instance.Name == name {
			return instance
		}
	}
	return nil
}
