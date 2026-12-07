package httpapi

import (
	"database/sql"
	"encoding/json"
	"errors"
	"gridline/platform/internal/ledger"
	"io"
	"net/http"
	"strconv"
	"strings"
)

func decode(w http.ResponseWriter, r *http.Request, v any) bool {
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192))
	d.DisallowUnknownFields()
	return d.Decode(v) == nil && d.Decode(&struct{}{}) == io.EOF
}
func taskError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, sql.ErrNoRows):
		problem(w, 404, "NOT_FOUND", "任务不可访问", nil)
	case errors.Is(err, ledger.ErrIdempotency), errors.Is(err, ledger.ErrState):
		problem(w, 409, err.Error(), "请求与已有任务或执行状态冲突", nil)
	default:
		failure(w, err)
	}
}
func (s server) submit(w http.ResponseWriter, r *http.Request, u ledger.User) {
	var in ledger.Submission
	key := strings.TrimSpace(r.Header.Get("Idempotency-Key"))
	if !decode(w, r, &in) || key == "" || len(key) > 128 || strings.TrimSpace(in.Name) == "" || len([]rune(in.Name)) > 80 || in.Parameters.N < 1 || in.Parameters.N > 10000000 || in.Parameters.Seconds < 0 || in.Parameters.Seconds > 3600 || in.Slots < 0 || in.CPU <= 0 || in.Memory <= 0 || in.Priority < 0 || in.Priority > 2 {
		problem(w, 422, "INVALID_INPUT", "请检查任务参数或幂等键", nil)
		return
	}
	in.Name = strings.TrimSpace(in.Name)
	id, err := s.store.Submit(r.Context(), r.PathValue("tenant"), u.ID, key, in)
	if err != nil {
		taskError(w, err)
		return
	}
	s.notify()
	respond(w, 200, map[string]string{"task_id": id})
}
func (s server) tasks(w http.ResponseWriter, r *http.Request, u ledger.User) {
	limit, offset := 50, 0
	var err error
	if q := r.URL.Query().Get("limit"); q != "" {
		limit, err = strconv.Atoi(q)
	}
	if err == nil {
		if q := r.URL.Query().Get("offset"); q != "" {
			offset, err = strconv.Atoi(q)
		}
	}
	if err != nil || limit < 1 || limit > 100 || offset < 0 {
		problem(w, 422, "INVALID_INPUT", "分页参数无效", nil)
		return
	}
	rows, err := s.store.Executions(r.Context(), r.PathValue("tenant"), r.PathValue("id"), limit, offset, r.URL.Query().Get("state"))
	if err != nil {
		taskError(w, err)
		return
	}
	respond(w, 200, rows)
}
func (s server) transition(retry bool) handler {
	return func(w http.ResponseWriter, r *http.Request, u ledger.User) {
		var input struct {
			Attempt int `json:"attempt_no"`
		}
		if !decode(w, r, &input) || input.Attempt < 1 {
			problem(w, 422, "INVALID_INPUT", "需要执行序号", nil)
			return
		}
		err := s.store.Transition(r.Context(), r.PathValue("tenant"), r.PathValue("id"), input.Attempt, retry)
		if err != nil {
			taskError(w, err)
			return
		}
		s.notify()
		w.WriteHeader(204)
	}
}

func (s server) logs(w http.ResponseWriter, r *http.Request, u ledger.User) {
	n, err := strconv.Atoi(r.PathValue("number"))
	if err != nil || n < 1 {
		problem(w, 422, "INVALID_INPUT", "无效执行序号", nil)
		return
	}
	logs, err := s.store.Logs(r.Context(), r.PathValue("tenant"), r.PathValue("id"), n)
	if err != nil {
		taskError(w, err)
		return
	}
	respond(w, 200, logs)
}
