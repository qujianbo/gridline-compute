package httpapi_test

import (
	"context"
	"encoding/json"
	"fmt"
	"gridline/platform/internal/httpapi"
	"gridline/platform/internal/ledger"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

func TestLedgerIsolationAndContention(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "ledger.db")
	s, err := ledger.Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.DB.Close()
	admin, member := strings.Repeat("a", 32), strings.Repeat("m", 32)
	if err = s.Bootstrap(ctx, admin, member, 1); err != nil {
		t.Fatal(err)
	}
	srv := httpapi.New(s)
	request := func(method, path, token, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		if token != "" {
			r.Header.Set("Authorization", "Bearer "+token)
		}
		w := httptest.NewRecorder()
		srv.ServeHTTP(w, r)
		return w
	}
	check := func(w *httptest.ResponseRecorder, code int) {
		t.Helper()
		if w.Code != code {
			t.Fatalf("expected %d, got %d: %s", code, w.Code, w.Body)
		}
	}
	check(request("GET", "/healthz", "", ""), 200)
	check(request("GET", "/api/me", "invalid", ""), 401)
	check(request("GET", "/api/tenants/alpha/resources", member, ""), 200)
	check(request("GET", "/api/tenants/beta/resources", member, ""), 404)
	check(request("GET", "/api/cluster/resources", member, ""), 403)
	check(request("GET", "/api/cluster/nodes", member, ""), 403)
	check(request("GET", "/api/cluster/nodes", admin, ""), 200)
	check(request("GET", "/metrics", member, ""), 403)
	metrics := request("GET", "/metrics", admin, "")
	check(metrics, 200)
	if !strings.Contains(metrics.Body.String(), "gridline_capacity_slots 1") {
		t.Fatal(metrics.Body)
	}
	change := func(id string, version, slots int, token string) *httptest.ResponseRecorder {
		return request("PUT", "/api/tenants/"+id+"/allocation", token, fmt.Sprintf(`{"expected_version":%d,"target_slots":%d}`, version, slots))
	}
	check(change("alpha", 1, 1, member), 403)
	check(change("alpha", 1, -1, admin), 422)
	check(request("PUT", "/api/tenants/alpha/allocation", admin, `{"expected_version":1}`), 422)
	replies := make(chan *httptest.ResponseRecorder, 2)
	for _, id := range []string{"alpha", "beta"} {
		go func() { replies <- change(id, 1, 1, admin) }()
	}
	counts := map[int]int{}
	for range 2 {
		w := <-replies
		counts[w.Code]++
		if w.Code == 409 && !strings.Contains(w.Body.String(), "VERSION_CONFLICT") {
			t.Fatal(w.Body)
		}
	}
	if counts[200] != 1 || counts[409] != 1 {
		t.Fatal(counts)
	}
	current, err := s.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if current.Version != 2 || current.Free != 0 {
		t.Fatal(current)
	}
	for _, tenant := range current.Tenants {
		w := change(tenant.ID, 2, 1, admin)
		if tenant.Held == 0 {
			check(w, 409)
			if !strings.Contains(w.Body.String(), "INSUFFICIENT_UNALLOCATED") {
				t.Fatal(w.Body)
			}
		} else {
			check(w, 200)
		}
	}
	check(request("PUT", "/api/cluster/simulated-gpu-capacity", admin, `{"target_slots":0,"expected_version":2}`), 409)
	var audit int
	if err = s.DB.QueryRow("SELECT count(*) FROM capacity_changes").Scan(&audit); err != nil || audit != 2 {
		t.Fatal(audit, err)
	}
	if err = s.DB.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := ledger.Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.DB.Close()
	if err = reopened.Bootstrap(ctx, admin, member, 99); err == nil {
		t.Fatal("duplicate bootstrap accepted")
	}
	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodGet, "/api/cluster/resources", nil)
	r.Header.Set("Authorization", "Bearer "+admin)
	httpapi.New(reopened).ServeHTTP(w, r)
	check(w, 200)
	var v ledger.Snapshot
	if err = json.Unmarshal(w.Body.Bytes(), &v); err != nil || v.Capacity != 1 || v.Version != 2 || v.Free != 0 {
		t.Fatal(v, err)
	}
}

func TestTaskRoutesScopeAndIdempotency(t *testing.T) {
	ctx := context.Background()
	s, err := ledger.Open(ctx, filepath.Join(t.TempDir(), "tasks.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.DB.Close()
	admin, member := strings.Repeat("x", 32), strings.Repeat("y", 32)
	if err = s.Bootstrap(ctx, admin, member, 2); err != nil {
		t.Fatal(err)
	}
	handler := httpapi.New(s)
	const input = `{"name":"first","parameters":{"n":100},"cpu_m":1,"memory_mib":10,"gpu_count":1}`
	call := func(method, path, token, body string, want int) string {
		t.Helper()
		r := httptest.NewRequest(method, "/api/tenants/"+path, strings.NewReader(body))
		r.Header.Set("Authorization", "Bearer "+token)
		r.Header.Set("Idempotency-Key", "same-key")
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s %s got %d: %s", method, path, w.Code, w.Body)
		}
		return w.Body.String()
	}
	one := call("POST", "alpha/tasks", member, input, 200)
	if call("POST", "alpha/tasks", member, input, 200) != one {
		t.Fatal("changed id")
	}
	call("POST", "alpha/tasks", member, strings.Replace(input, "first", "other", 1), 409)
	other := call("POST", "beta/tasks", admin, input, 200)
	if one == other {
		t.Fatal("cross tenant idempotency collision")
	}
	var out map[string]string
	if err = json.Unmarshal([]byte(other), &out); err != nil {
		t.Fatal(err)
	}
	id := out["task_id"]
	call("GET", "beta/tasks/"+id, member, "", 404)
	call("GET", "alpha/tasks/"+id, member, "", 404)
	call("POST", "alpha/tasks/"+id+"/cancel", member, `{"attempt_no":1}`, 404)
	call("POST", "beta/tasks/"+id+"/cancel", admin, `{"attempt_no":1}`, 204)
	call("POST", "beta/tasks/"+id+"/retry", admin, `{"attempt_no":1}`, 409)
	call("GET", "alpha/tasks?limit=101", member, "", 422)
	call("GET", "beta/overview", member, "", 404)
	var overview ledger.Overview
	if err := json.Unmarshal([]byte(call("GET", "alpha/overview", member, "", 200)), &overview); err != nil || len(overview.States) != 1 || len(overview.Days) != 1 {
		t.Fatal(overview, err)
	}
	if filtered := call("GET", "alpha/tasks?state=Running", member, "", 200); strings.TrimSpace(filtered) != "[]" {
		t.Fatal(filtered)
	}
}

func TestAttemptLogsTenantScope(t *testing.T) {
	ctx := context.Background()
	s, err := ledger.Open(ctx, filepath.Join(t.TempDir(), "logs.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.DB.Close()
	admin, member := strings.Repeat("x", 32), strings.Repeat("y", 32)
	if err = s.Bootstrap(ctx, admin, member, 1); err != nil {
		t.Fatal(err)
	}
	id, err := s.Submit(ctx, "beta", "admin", "k", ledger.Submission{Name: "log test", Parameters: ledger.Parameters{N: 1}, CPU: 1, Memory: 1})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.DB.Exec("UPDATE attempts SET executor='kubernetes',log_tail='cluster result' WHERE task_id=?", id); err != nil {
		t.Fatal(err)
	}
	h := httpapi.New(s)
	for _, tc := range []struct {
		tenant, token string
		want          int
	}{{"beta", admin, 200}, {"beta", member, 404}, {"alpha", member, 404}} {
		w := httptest.NewRecorder()
		r := httptest.NewRequest("GET", "/api/tenants/"+tc.tenant+"/tasks/"+id+"/attempts/1/logs", nil)
		r.Header.Set("Authorization", "Bearer "+tc.token)
		h.ServeHTTP(w, r)
		if w.Code != tc.want || strings.Contains(w.Body.String(), "cluster result") != (tc.want == 200) {
			t.Fatalf("logs scope: %d %s", w.Code, w.Body)
		}
	}
}
