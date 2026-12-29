package webui

import (
	"fmt"
	"net/http"
	"strings"
	"time"

	activitylog "github.com/ghrushneshr25/querion/internal/activity"
	"github.com/ghrushneshr25/querion/internal/platform"
	"github.com/google/uuid"
)

func parsePersonalActivityFilter(r *http.Request) platform.RequestFilter {
	q := r.URL.Query()
	f := platform.RequestFilter{
		Subject: q.Get("subject"), ClientID: q.Get("client_id"), ConnectionID: q.Get("connection_id"),
		SourceIP: q.Get("source_ip"), EventType: q.Get("event_type"), Operation: q.Get("operation"),
		Status: q.Get("status"), RequestID: q.Get("request_id"), ExecutionID: q.Get("execution_id"),
		QueryFingerprint: q.Get("query_fingerprint"), Protocol: q.Get("protocol"), ToolName: q.Get("tool_name"),
		Cursor: q.Get("cursor"), ActorType: q.Get("actor_type"),
	}
	if uid := q.Get("user_id"); uid != "" && f.Subject == "" {
		f.Subject = uid
	}
	if sid := q.Get("service_account_id"); sid != "" && f.Subject == "" {
		f.Subject = sid
	}
	if s := q.Get("from"); s != "" {
		if t, err := time.Parse(time.RFC3339, s); err == nil {
			f.From = &t
		}
	}
	if s := q.Get("to"); s != "" {
		if t, err := time.Parse(time.RFC3339, s); err == nil {
			f.To = &t
		}
	}
	fmt.Sscanf(q.Get("limit"), "%d", &f.Limit)
	return f
}

func (s *Server) handlePersonalOverview(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	total := 0
	if snap, err := s.store.Load(); err == nil && snap.Config != nil {
		total = len(snap.Config.Profiles)
	}
	if s.activity == nil {
		writeJSON(w, http.StatusOK, activitylog.Overview{
			TotalConnections: total, UnknownConnections: total,
			ActiveUsers: 1, RecentActivity: []map[string]any{},
		})
		return
	}
	f := parsePersonalActivityFilter(r)
	s.mu.Lock()
	threshold := s.personalSettings.SlowQueryThresholdMS
	s.mu.Unlock()
	ov := s.activity.Overview(f, threshold)
	ov.TotalConnections = total
	ov.UnknownConnections = total
	writeJSON(w, http.StatusOK, ov)
}

func (s *Server) handlePersonalActivityRequests(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	empty := platform.Page[platform.RequestRecord]{Items: []platform.RequestRecord{}}
	if s.activity == nil {
		writeJSON(w, http.StatusOK, empty)
		return
	}
	page, err := s.activity.ListRequests(parsePersonalActivityFilter(r))
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if page.Items == nil {
		page.Items = []platform.RequestRecord{}
	}
	writeJSON(w, http.StatusOK, page)
}

func stripExecutionQueryText(items []platform.ExecutionRecord) []platform.ExecutionRecord {
	out := make([]platform.ExecutionRecord, len(items))
	copy(out, items)
	for i := range out {
		if out[i].QueryText != nil {
			out[i].QueryTextRestricted = true
			out[i].QueryText = nil
		}
	}
	return out
}

func (s *Server) handlePersonalActivityExecutions(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	empty := platform.Page[platform.ExecutionRecord]{Items: []platform.ExecutionRecord{}}
	if s.activity == nil {
		writeJSON(w, http.StatusOK, empty)
		return
	}
	page, err := s.activity.ListExecutions(parsePersonalActivityFilter(r))
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	page.Items = stripExecutionQueryText(page.Items)
	if page.Items == nil {
		page.Items = []platform.ExecutionRecord{}
	}
	writeJSON(w, http.StatusOK, page)
}

func (s *Server) handlePersonalActivityRequestDetail(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if s.activity == nil {
		writeError(w, http.StatusNotFound, "request not found")
		return
	}
	raw := strings.TrimPrefix(r.URL.Path, "/api/v1/activity/requests/")
	id, err := uuid.Parse(raw)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid request id")
		return
	}
	req, execs, err := s.activity.GetRequest(id)
	if err != nil {
		writeError(w, http.StatusNotFound, "request not found")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"request":    req,
		"executions": stripExecutionQueryText(execs),
	})
}

func (s *Server) handlePersonalActivityExecutionDetail(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if s.activity == nil {
		writeError(w, http.StatusNotFound, "execution not found")
		return
	}
	raw := strings.TrimPrefix(r.URL.Path, "/api/v1/activity/executions/")
	id, err := uuid.Parse(raw)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid execution id")
		return
	}
	exec, err := s.activity.GetExecution(id)
	if err != nil {
		writeError(w, http.StatusNotFound, "execution not found")
		return
	}
	writeJSON(w, http.StatusOK, exec)
}

func (s *Server) handlePersonalActivityAudit(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	empty := platform.Page[platform.AuditEvent]{Items: []platform.AuditEvent{}}
	if s.activity == nil {
		writeJSON(w, http.StatusOK, empty)
		return
	}
	page, err := s.activity.ListAudit(parsePersonalActivityFilter(r))
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if page.Items == nil {
		page.Items = []platform.AuditEvent{}
	}
	writeJSON(w, http.StatusOK, page)
}
