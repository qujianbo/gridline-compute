package httpapi

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"gridline/platform/internal/kube"
	"gridline/platform/internal/ledger"
	"io"
	"log/slog"
	"modernc.org/sqlite"
	"net/http"
	"slices"
	"strings"
	"time"
)

type server struct {
	store *ledger.Store
	wake  chan<- struct{}
}

func (s server) notify() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

func respond(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}
func problem(w http.ResponseWriter, code int, key, msg string, details any) {
	respond(w, code, map[string]any{"code": key, "message": msg, "request_id": w.Header().Get("X-Request-ID"), "details": details})
}
func failure(w http.ResponseWriter, err error) {
	var busy *sqlite.Error
	if errors.As(err, &busy) && busy.Code()&255 == 5 {
		problem(w, 503, "DB_BUSY", "账本繁忙，请重试", nil)
		return
	}
	slog.Error("database request failed", "request_id", w.Header().Get("X-Request-ID"), "err", err)
	problem(w, 500, "INTERNAL", "服务暂时无法完成请求", nil)
}

type handler func(http.ResponseWriter, *http.Request, ledger.User)

func (s server) secured(admin bool, h handler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		kind, token, ok := strings.Cut(r.Header.Get("Authorization"), " ")
		if !ok || !strings.EqualFold(kind, "Bearer") || token == "" {
			problem(w, 401, "UNAUTHORIZED", "需要访问令牌", nil)
			return
		}
		u, err := s.store.Authenticate(r.Context(), token)
		if errors.Is(err, sql.ErrNoRows) {
			problem(w, 401, "UNAUTHORIZED", "令牌无效", nil)
			return
		}
		if err != nil {
			failure(w, err)
			return
		}
		if admin && !u.Admin {
			problem(w, 403, "FORBIDDEN", "需要平台管理权限", nil)
			return
		}
		if !admin && r.PathValue("tenant") != "" && !slices.Contains(u.Tenants, r.PathValue("tenant")) {
			problem(w, 404, "NOT_FOUND", "资源不可访问", nil)
			return
		}
		h(w, r, u)
	}
}
func New(store *ledger.Store) http.Handler {
	return WithScheduler(store, nil, "local")
}
func WithScheduler(store *ledger.Store, wake chan<- struct{}, mode string) http.Handler {
	return WithNodes(store, wake, mode, nil)
}
func WithNodes(store *ledger.Store, wake chan<- struct{}, mode string, nodes func(context.Context) ([]kube.Node, error)) http.Handler {
	s := server{store, wake}
	m := http.NewServeMux()
	m.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		var v int
		if err := store.DB.QueryRowContext(r.Context(), "SELECT version FROM cluster_capacity WHERE singleton=1").Scan(&v); err != nil {
			problem(w, 503, "NOT_READY", "数据库尚未就绪", nil)
			return
		}
		respond(w, 200, map[string]string{"status": "ok"})
	})
	m.HandleFunc("GET /metrics", s.secured(true, func(w http.ResponseWriter, r *http.Request, u ledger.User) {
		text, err := store.Metrics(r.Context())
		if err != nil {
			failure(w, err)
			return
		}
		w.Header().Set("Content-Type", "text/plain; version=0.0.4")
		w.Write([]byte(text))
	}))
	m.HandleFunc("GET /api/tenants/{tenant}/overview", s.secured(false, func(w http.ResponseWriter, r *http.Request, u ledger.User) {
		v, err := store.Overview(r.Context(), r.PathValue("tenant"))
		if err != nil {
			failure(w, err)
			return
		}
		respond(w, 200, v)
	}))
	m.HandleFunc("GET /api/cluster/nodes", s.secured(true, func(w http.ResponseWriter, r *http.Request, u ledger.User) {
		list := []kube.Node{}
		if nodes != nil {
			var err error
			list, err = nodes(r.Context())
			if err != nil {
				problem(w, 503, "CLUSTER_UNAVAILABLE", "无法读取集群节点", nil)
				return
			}
		}
		respond(w, 200, map[string]any{"source": mode, "observed_at": time.Now().UnixMilli(), "nodes": list})
	}))
	m.HandleFunc("GET /api/me", s.secured(false, func(w http.ResponseWriter, r *http.Request, u ledger.User) { u.Executor = mode; respond(w, 200, u) }))
	m.HandleFunc("GET /api/cluster/resources", s.secured(true, s.resources))
	m.HandleFunc("GET /api/tenants/{tenant}/resources", s.secured(false, s.resources))
	m.HandleFunc("PUT /api/cluster/simulated-gpu-capacity", s.secured(true, s.update))
	m.HandleFunc("PUT /api/tenants/{tenant}/allocation", s.secured(true, s.update))
	base := "/api/tenants/{tenant}/tasks"
	m.HandleFunc("POST "+base, s.secured(false, s.submit))
	m.HandleFunc("GET "+base, s.secured(false, s.tasks))
	m.HandleFunc("GET "+base+"/{id}", s.secured(false, s.tasks))
	m.HandleFunc("GET "+base+"/{id}/attempts/{number}/logs", s.secured(false, s.logs))
	m.HandleFunc("POST "+base+"/{id}/retry", s.secured(false, s.transition(true)))
	m.HandleFunc("POST "+base+"/{id}/cancel", s.secured(false, s.transition(false)))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var id [12]byte
		rand.Read(id[:])
		w.Header().Set("X-Request-ID", hex.EncodeToString(id[:]))
		w.Header().Set("Cache-Control", "no-store")
		m.ServeHTTP(w, r)
	})
}
func (s server) resources(w http.ResponseWriter, r *http.Request, u ledger.User) {
	v, err := s.store.Snapshot(r.Context())
	if err != nil {
		failure(w, err)
		return
	}
	if id := r.PathValue("tenant"); id != "" {
		t, ok := v.Tenant(id)
		if !ok {
			problem(w, 404, "NOT_FOUND", "未找到租户", nil)
			return
		}
		respond(w, 200, t)
		return
	}
	respond(w, 200, v)
}
func (s server) update(w http.ResponseWriter, r *http.Request, u ledger.User) {
	var in struct {
		Target  *int64 `json:"target_slots"`
		Version *int64 `json:"expected_version"`
	}
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192))
	d.DisallowUnknownFields()
	if d.Decode(&in) != nil || d.Decode(&struct{}{}) != io.EOF || in.Target == nil || *in.Target < 0 || in.Version == nil || *in.Version <= 0 {
		problem(w, 422, "INVALID_INPUT", "需要非负整数 target_slots 和有效 expected_version", nil)
		return
	}
	v, err := s.store.Set(r.Context(), u.ID, r.PathValue("tenant"), *in.Version, *in.Target)
	switch {
	case err == nil:
		s.notify()
		respond(w, 200, v)
	case errors.Is(err, ledger.ErrBalance), errors.Is(err, ledger.ErrVersion), errors.Is(err, ledger.ErrCapacity):
		problem(w, 409, err.Error(), "额度变更冲突，请核对最新账本", v)
	case errors.Is(err, sql.ErrNoRows):
		problem(w, 404, "NOT_FOUND", "未找到租户", nil)
	default:
		failure(w, err)
	}
}
