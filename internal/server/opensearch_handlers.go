package server

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/ghrushneshr25/querion/internal/common/audit"
	"github.com/ghrushneshr25/querion/internal/control"
	"github.com/ghrushneshr25/querion/internal/integrations/search/opensearch"
)

const (
	maxOpenSearchBody  = 64 << 20
	maxOpenSearchPatch = 1 << 20
)

type openSearchGenericRequest struct {
	Params  map[string]string `json:"params,omitempty"`
	Query   map[string]string `json:"query,omitempty"`
	Body    json.RawMessage   `json:"body,omitempty"`
	RawBody *string           `json:"raw_body,omitempty"`
}

func (d *Daemon) openSearchHandler() http.Handler {
	return http.HandlerFunc(d.handleOpenSearchAPI)
}

func writeOpenSearchError(w http.ResponseWriter, err error) {
	oe := opensearch.AsError(err)
	status := oe.Status()
	if status == 0 {
		status = http.StatusBadGateway
	}
	writeJSON(w, status, map[string]any{
		"error": map[string]any{"kind": oe.Kind, "code": oe.Code, "message": oe.Message},
		"code":  oe.Kind,
	})
}

func writeOpenSearchResponse(w http.ResponseWriter, resp *opensearch.Response) {
	status := resp.StatusCode
	if status == 0 {
		status = http.StatusOK
	}
	writeJSON(w, status, map[string]any{
		"operation":       resp.Operation,
		"class":           resp.Class,
		"capability":      resp.Capability,
		"allow_writes":    resp.AllowWrites,
		"method":          resp.Method,
		"path":            resp.Path,
		"status_code":     resp.StatusCode,
		"duration_ms":     resp.DurationMS,
		"partial_failure": resp.PartialFailure,
		"body":            resp.Body,
	})
}

func readOpenSearchBody(w http.ResponseWriter, r *http.Request, limit int64) ([]byte, error) {
	defer r.Body.Close()
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, limit))
	if err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			return nil, &opensearch.Error{Kind: opensearch.KindValidation, Code: "request_too_large", Message: "request body is too large", HTTPStatus: http.StatusRequestEntityTooLarge}
		}
		return nil, &opensearch.Error{Kind: opensearch.KindValidation, Code: "invalid_body", Message: "could not read request body", HTTPStatus: http.StatusBadRequest}
	}
	return data, nil
}

func firstValue(values []string) string {
	if len(values) == 0 {
		return ""
	}
	return values[0]
}

func queryMap(values url.Values) map[string]string {
	out := make(map[string]string, len(values))
	for k := range values {
		if v := values.Get(k); v != "" {
			out[k] = v
		}
	}
	return out
}

func takeQueryParam(values url.Values, key string) string {
	v := values.Get(key)
	if v != "" {
		values.Del(key)
	}
	return v
}

func openSearchAuditView(ev audit.Event) map[string]any {
	var duration int64
	if ev.DurationMS != nil {
		duration = *ev.DurationMS
	}
	executionID := ""
	if ev.ExecutionID != nil {
		executionID = ev.ExecutionID.String()
	}
	meta := audit.ParseMetadata(ev.Metadata)
	class := ev.Class
	if class == "" {
		class = meta.String("class")
	}
	capability := ev.Capability
	if capability == "" {
		capability = meta.String("capability")
	}
	httpStatus := ev.HTTPStatus
	if httpStatus == 0 {
		if v, ok := meta["http_status"].(float64); ok {
			httpStatus = int(v)
		}
	}
	errorKind := ev.ErrorKind
	if errorKind == "" {
		errorKind = meta.String("error_kind")
	}
	errMessage := ev.Error
	if errMessage == "" {
		errMessage = ev.ErrorMessage
	}
	path := ev.Path
	if path == "" {
		path = meta.String("path")
	}
	if path == "" {
		path = ev.Resource
	}
	return map[string]any{
		"timestamp":     ev.Timestamp,
		"connection_id": ev.ConnectionID,
		"connection":    ev.ConnectionName,
		"operation":     ev.Operation,
		"class":         class,
		"capability":    capability,
		"allow_writes":  ev.AllowWrites,
		"status":        ev.Status,
		"http_status":   httpStatus,
		"duration_ms":   duration,
		"error_kind":    errorKind,
		"error":         errMessage,
		"path":          path,
		"execution_id":  executionID,
		"event_id":      ev.EventID,
		"event_type":    ev.EventType,
		"protocol":      ev.Protocol,
		"actor_type":    ev.ActorType,
		"subject":       ev.Subject,
		"client_id":     ev.ClientID,
	}
}

func (d *Daemon) applyOpenSearchStoreUpdate(ctx context.Context) {
	snap, err := d.store.Load()
	if err != nil {
		d.logError("apply", err)
		return
	}
	d.mu.RLock()
	adminToken := d.tokens.Admin
	d.mu.RUnlock()
	cl := control.New(d.url, adminToken)
	applyCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	if _, err := cl.Apply(applyCtx, snap.Revision, snap.ContentHash); err != nil {
		d.logError("opensearch apply", err)
	}
}

func (d *Daemon) handleOpenSearchAPI(w http.ResponseWriter, r *http.Request) {
	rel := strings.TrimPrefix(r.URL.Path, "/api/connections/")
	if rel == r.URL.Path || strings.TrimSpace(rel) == "" {
		writeOpenSearchError(w, &opensearch.Error{Kind: opensearch.KindUnsupportedOperation, Code: "not_found", Message: "not found", HTTPStatus: http.StatusNotFound})
		return
	}
	parts := strings.Split(strings.Trim(rel, "/"), "/")
	connID, err := url.PathUnescape(parts[0])
	if err != nil || connID == "" {
		writeOpenSearchError(w, &opensearch.Error{Kind: opensearch.KindValidation, Code: "invalid_connection", Message: "invalid connection id", HTTPStatus: http.StatusBadRequest})
		return
	}
	rest := parts[1:]
	if len(rest) == 0 {
		switch r.Method {
		case http.MethodGet:
			profile, err := d.opensearch.Profile(r.Context(), connID)
			if err != nil {
				writeOpenSearchError(w, err)
				return
			}
			writeJSON(w, http.StatusOK, profile)
		case http.MethodPatch:
			body, err := readOpenSearchBody(w, r, maxOpenSearchPatch)
			if err != nil {
				writeOpenSearchError(w, err)
				return
			}
			profile, err := d.opensearch.UpdateConnection(r.Context(), connID, body)
			if err != nil {
				writeOpenSearchError(w, err)
				return
			}
			d.applyOpenSearchStoreUpdate(r.Context())
			writeJSON(w, http.StatusOK, profile)
		default:
			writeOpenSearchError(w, &opensearch.Error{Kind: opensearch.KindValidation, Code: "method_not_allowed", Message: "method not allowed", HTTPStatus: http.StatusMethodNotAllowed})
		}
		return
	}

	exec := func(op string, params map[string]string, values url.Values, body []byte) {
		resp, err := d.opensearch.Execute(r.Context(), opensearch.Request{
			Connection: connID, Operation: op, Params: params, Query: queryMap(values), Body: body,
		})
		if err != nil {
			writeOpenSearchError(w, err)
			return
		}
		writeOpenSearchResponse(w, resp)
	}

	switch rest[0] {
	case "operations":
		if r.Method != http.MethodGet {
			writeOpenSearchError(w, &opensearch.Error{Kind: opensearch.KindValidation, Code: "method_not_allowed", Message: "method not allowed", HTTPStatus: http.StatusMethodNotAllowed})
			return
		}
		if _, err := d.opensearch.Profile(r.Context(), connID); err != nil {
			writeOpenSearchError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"operations": opensearch.RegisteredOperations()})
	case "test":
		if r.Method != http.MethodPost {
			writeOpenSearchError(w, &opensearch.Error{Kind: opensearch.KindValidation, Code: "method_not_allowed", Message: "method not allowed", HTTPStatus: http.StatusMethodNotAllowed})
			return
		}
		result, err := d.opensearch.TestConnection(r.Context(), connID)
		if err != nil {
			writeOpenSearchError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, result)
	case "capabilities":
		if r.Method != http.MethodGet {
			writeOpenSearchError(w, &opensearch.Error{Kind: opensearch.KindValidation, Code: "method_not_allowed", Message: "method not allowed", HTTPStatus: http.StatusMethodNotAllowed})
			return
		}
		caps, err := d.opensearch.Capabilities(r.Context(), connID)
		if err != nil {
			writeOpenSearchError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, caps)
	case "audit":
		if r.Method != http.MethodGet {
			writeOpenSearchError(w, &opensearch.Error{Kind: opensearch.KindValidation, Code: "method_not_allowed", Message: "method not allowed", HTTPStatus: http.StatusMethodNotAllowed})
			return
		}
		limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
		items, err := d.opensearch.Audit(r.Context(), connID, limit)
		if err != nil {
			writeOpenSearchError(w, err)
			return
		}
		views := make([]map[string]any, 0, len(items))
		for _, item := range items {
			views = append(views, openSearchAuditView(item))
		}
		writeJSON(w, http.StatusOK, map[string]any{"items": views, "events": views})
	case "opensearch":
		d.handleOpenSearchGeneric(w, r, connID, rest[1:])
	case "health":
		exec("cluster.health", nil, r.URL.Query(), nil)
	case "cluster":
		d.handleOpenSearchCluster(w, r, connID, rest[1:], exec)
	case "indices":
		d.handleOpenSearchIndices(w, r, connID, rest[1:], exec)
	case "search":
		d.handleOpenSearchSearch(w, r, connID, rest[1:], exec)
	case "documents":
		d.handleOpenSearchDocuments(w, r, connID, rest[1:], exec)
	case "bulk":
		d.handleOpenSearchBulk(w, r, connID, exec)
	case "mappings":
		d.handleOpenSearchMappings(w, r, connID, rest[1:], exec)
	case "aliases":
		d.handleOpenSearchAliases(w, r, connID, rest[1:], exec)
	case "templates":
		d.handleOpenSearchTemplates(w, r, connID, rest[1:], exec, "templates")
	case "component-templates":
		d.handleOpenSearchTemplates(w, r, connID, rest[1:], exec, "component_templates")
	case "data-streams":
		d.handleOpenSearchDataStreams(w, r, connID, rest[1:], exec)
	case "pipelines", "ingest":
		d.handleOpenSearchPipelines(w, r, connID, rest[1:], exec)
	case "snapshots":
		d.handleOpenSearchSnapshots(w, r, connID, rest[1:], exec)
	case "security":
		d.handleOpenSearchSecurity(w, r, connID, rest[1:], exec)
	default:
		writeOpenSearchError(w, &opensearch.Error{Kind: opensearch.KindUnsupportedOperation, Code: "not_found", Message: "not found", HTTPStatus: http.StatusNotFound})
	}
}

func (d *Daemon) handleOpenSearchGeneric(w http.ResponseWriter, r *http.Request, connID string, rest []string) {
	// The generic dispatcher can invoke mutations; require POST so CSRF and
	// method-level checks apply to every call.
	if r.Method != http.MethodPost {
		writeOpenSearchError(w, &opensearch.Error{Kind: opensearch.KindValidation, Code: "method_not_allowed", Message: "generic operation endpoint requires POST", HTTPStatus: http.StatusMethodNotAllowed})
		return
	}
	rel := strings.Join(rest, "/")
	if strings.TrimSpace(rel) == "" {
		writeOpenSearchError(w, &opensearch.Error{Kind: opensearch.KindValidation, Code: "operation_required", Message: "operation is required", HTTPStatus: http.StatusBadRequest})
		return
	}
	operation, err := url.PathUnescape(strings.Trim(rel, "/"))
	if err != nil || operation == "" {
		writeOpenSearchError(w, &opensearch.Error{Kind: opensearch.KindValidation, Code: "invalid_operation", Message: "invalid operation name", HTTPStatus: http.StatusBadRequest})
		return
	}
	body, err := readOpenSearchBody(w, r, maxOpenSearchBody)
	if err != nil {
		writeOpenSearchError(w, err)
		return
	}
	var req openSearchGenericRequest
	params := map[string]string{}
	query := map[string]string{}
	if strings.Contains(strings.ToLower(r.Header.Get("Content-Type")), "ndjson") {
		req.Body = body
		for k, vals := range r.URL.Query() {
			if v := firstValue(vals); v != "" {
				if strings.HasPrefix(k, "param.") {
					params[strings.TrimPrefix(k, "param.")] = v
				} else {
					query[k] = v
				}
			}
		}
	} else if len(body) > 0 {
		if err := json.Unmarshal(body, &req); err != nil {
			writeOpenSearchError(w, &opensearch.Error{Kind: opensearch.KindValidation, Code: "invalid_request", Message: "invalid OpenSearch operation payload", HTTPStatus: http.StatusBadRequest})
			return
		}
		for k, v := range req.Params {
			params[k] = v
		}
		for k, v := range req.Query {
			query[k] = v
		}
		if req.RawBody != nil {
			req.Body = []byte(*req.RawBody)
		}
	} else {
		for k, vals := range r.URL.Query() {
			if v := firstValue(vals); v != "" {
				if strings.HasPrefix(k, "param.") {
					params[strings.TrimPrefix(k, "param.")] = v
				} else {
					query[k] = v
				}
			}
		}
	}
	resp, err := d.opensearch.Execute(r.Context(), opensearch.Request{
		Connection: connID, Operation: operation, Params: params, Query: query, Body: []byte(req.Body),
	})
	if err != nil {
		writeOpenSearchError(w, err)
		return
	}
	writeOpenSearchResponse(w, resp)
}

func (d *Daemon) handleOpenSearchCluster(w http.ResponseWriter, r *http.Request, connID string, rest []string, exec func(string, map[string]string, url.Values, []byte)) {
	sub := ""
	if len(rest) > 0 {
		sub = rest[0]
	}
	values := r.URL.Query()
	switch sub {
	case "":
		exec("cluster.info", nil, values, nil)
	case "health":
		exec("cluster.health", nil, values, nil)
	case "stats":
		exec("cluster.stats", nil, values, nil)
	case "settings":
		if r.Method == http.MethodPut || r.Method == http.MethodPatch || r.Method == http.MethodPost {
			body, err := readOpenSearchBody(w, r, maxOpenSearchBody)
			if err != nil {
				writeOpenSearchError(w, err)
				return
			}
			exec("cluster.settings.update", nil, values, body)
			return
		}
		exec("cluster.settings.get", nil, values, nil)
	case "nodes":
		if len(rest) > 1 && rest[1] == "stats" {
			exec("cluster.nodes.stats", nil, values, nil)
			return
		}
		exec("cluster.nodes", nil, values, nil)
	case "shards":
		exec("cluster.shards", nil, values, nil)
	case "pending-tasks", "pending_tasks":
		exec("cluster.pending_tasks", nil, values, nil)
	case "tasks":
		if len(rest) > 2 && rest[2] == "cancel" {
			exec("cluster.task.cancel", map[string]string{"task_id": rest[1]}, values, nil)
			return
		}
		exec("cluster.tasks", nil, values, nil)
	case "recovery":
		exec("cluster.recovery", nil, values, nil)
	case "thread-pools", "thread_pools":
		exec("cluster.thread_pool", nil, values, nil)
	case "reroute":
		body, err := readOpenSearchBody(w, r, maxOpenSearchBody)
		if err != nil {
			writeOpenSearchError(w, err)
			return
		}
		exec("cluster.reroute", nil, values, body)
	case "allocation":
		exec("cluster.allocation.explain", nil, values, nil)
	default:
		writeOpenSearchError(w, &opensearch.Error{Kind: opensearch.KindUnsupportedOperation, Code: "not_found", Message: "not found", HTTPStatus: http.StatusNotFound})
	}
}

func (d *Daemon) handleOpenSearchIndices(w http.ResponseWriter, r *http.Request, connID string, rest []string, exec func(string, map[string]string, url.Values, []byte)) {
	values := r.URL.Query()
	if len(rest) == 0 {
		if r.Method == http.MethodGet {
			exec("indices.list", nil, values, nil)
			return
		}
		writeOpenSearchError(w, &opensearch.Error{Kind: opensearch.KindValidation, Code: "method_not_allowed", Message: "method not allowed", HTTPStatus: http.StatusMethodNotAllowed})
		return
	}
	if rest[0] == "_reindex" || rest[0] == "reindex" {
		body, err := readOpenSearchBody(w, r, maxOpenSearchBody)
		if err != nil {
			writeOpenSearchError(w, err)
			return
		}
		exec("indices.reindex", nil, values, body)
		return
	}
	index, err := url.PathUnescape(rest[0])
	if err != nil || index == "" {
		writeOpenSearchError(w, &opensearch.Error{Kind: opensearch.KindValidation, Code: "invalid_index", Message: "invalid index name", HTTPStatus: http.StatusBadRequest})
		return
	}
	if len(rest) == 1 {
		switch r.Method {
		case http.MethodGet, http.MethodHead:
			exec("indices.get", map[string]string{"index": index}, values, nil)
		case http.MethodPut:
			body, err := readOpenSearchBody(w, r, maxOpenSearchBody)
			if err != nil {
				writeOpenSearchError(w, err)
				return
			}
			exec("indices.create", map[string]string{"index": index}, values, body)
		case http.MethodDelete:
			exec("indices.delete", map[string]string{"index": index}, values, nil)
		default:
			writeOpenSearchError(w, &opensearch.Error{Kind: opensearch.KindValidation, Code: "method_not_allowed", Message: "method not allowed", HTTPStatus: http.StatusMethodNotAllowed})
		}
		return
	}
	action := strings.Join(rest[1:], "/")
	switch action {
	case "_open":
		exec("indices.open", map[string]string{"index": index}, values, nil)
	case "_close":
		exec("indices.close", map[string]string{"index": index}, values, nil)
	case "_refresh":
		exec("indices.refresh", map[string]string{"index": index}, values, nil)
	case "_flush":
		exec("indices.flush", map[string]string{"index": index}, values, nil)
	case "_cache/clear":
		exec("indices.clear_cache", map[string]string{"index": index}, values, nil)
	case "_settings":
		if r.Method == http.MethodPut {
			body, err := readOpenSearchBody(w, r, maxOpenSearchBody)
			if err != nil {
				writeOpenSearchError(w, err)
				return
			}
			exec("indices.settings.update", map[string]string{"index": index}, values, body)
			return
		}
		exec("indices.settings.get", map[string]string{"index": index}, values, nil)
	case "_stats":
		exec("indices.stats", map[string]string{"index": index}, values, nil)
	case "_validate/query":
		body, err := readOpenSearchBody(w, r, maxOpenSearchBody)
		if err != nil {
			writeOpenSearchError(w, err)
			return
		}
		exec("indices.validate_query", map[string]string{"index": index}, values, body)
	case "_rollover":
		body, err := readOpenSearchBody(w, r, maxOpenSearchBody)
		if err != nil {
			writeOpenSearchError(w, err)
			return
		}
		exec("indices.rollover", map[string]string{"alias": index}, values, body)
	case "_mapping":
		if r.Method == http.MethodPut || r.Method == http.MethodPost {
			body, err := readOpenSearchBody(w, r, maxOpenSearchBody)
			if err != nil {
				writeOpenSearchError(w, err)
				return
			}
			exec("mappings.update", map[string]string{"index": index}, values, body)
			return
		}
		exec("mappings.get", map[string]string{"index": index}, values, nil)
	default:
		writeOpenSearchError(w, &opensearch.Error{Kind: opensearch.KindUnsupportedOperation, Code: "not_found", Message: "not found", HTTPStatus: http.StatusNotFound})
	}
}

func (d *Daemon) handleOpenSearchSearch(w http.ResponseWriter, r *http.Request, connID string, rest []string, exec func(string, map[string]string, url.Values, []byte)) {
	if r.Method != http.MethodPost {
		writeOpenSearchError(w, &opensearch.Error{Kind: opensearch.KindValidation, Code: "method_not_allowed", Message: "search endpoints require POST", HTTPStatus: http.StatusMethodNotAllowed})
		return
	}
	values := r.URL.Query()
	index := takeQueryParam(values, "index")
	body, err := readOpenSearchBody(w, r, maxOpenSearchBody)
	if err != nil {
		writeOpenSearchError(w, err)
		return
	}
	op := "search.execute"
	params := map[string]string{}
	if len(rest) > 0 {
		switch rest[0] {
		case "msearch":
			op = "search.msearch"
		case "count":
			op = "search.count"
			params["index"] = index
		case "validate":
			op = "search.validate"
			params["index"] = index
		case "analyze":
			op = "search.analyze"
		case "profile":
			op = "search.profile"
			params["index"] = index
		case "scroll":
			op = "search.scroll"
		default:
			op = "search.execute"
			params["index"] = index
		}
	} else {
		params["index"] = index
	}
	if op == "search.msearch" && len(strings.TrimSpace(string(body))) == 0 {
		writeOpenSearchError(w, &opensearch.Error{Kind: opensearch.KindValidation, Code: "body_required", Message: "msearch requires an NDJSON body", HTTPStatus: http.StatusBadRequest})
		return
	}
	if op == "search.msearch" {
		// msearch is NDJSON; generic validateBody only checks non-empty.
		execHandleOpenSearchNDJSON(w, d, r, connID, op, params, values, body)
		return
	}
	exec(op, params, values, body)
}

func execHandleOpenSearchNDJSON(w http.ResponseWriter, d *Daemon, r *http.Request, connID, op string, params map[string]string, values url.Values, body []byte) {
	resp, err := d.opensearch.Execute(r.Context(), opensearch.Request{Connection: connID, Operation: op, Params: params, Query: queryMap(values), Body: body})
	if err != nil {
		writeOpenSearchError(w, err)
		return
	}
	writeOpenSearchResponse(w, resp)
}

func (d *Daemon) handleOpenSearchDocuments(w http.ResponseWriter, r *http.Request, connID string, rest []string, exec func(string, map[string]string, url.Values, []byte)) {
	if len(rest) == 0 {
		writeOpenSearchError(w, &opensearch.Error{Kind: opensearch.KindValidation, Code: "index_required", Message: "index is required", HTTPStatus: http.StatusBadRequest})
		return
	}
	index, err := url.PathUnescape(rest[0])
	if err != nil || index == "" {
		writeOpenSearchError(w, &opensearch.Error{Kind: opensearch.KindValidation, Code: "invalid_index", Message: "invalid index name", HTTPStatus: http.StatusBadRequest})
		return
	}
	docID := ""
	if len(rest) > 1 {
		docID, err = url.PathUnescape(rest[1])
		if err != nil {
			writeOpenSearchError(w, &opensearch.Error{Kind: opensearch.KindValidation, Code: "invalid_document_id", Message: "invalid document id", HTTPStatus: http.StatusBadRequest})
			return
		}
	}
	params := map[string]string{"index": index}
	if docID != "" {
		params["doc_id"] = docID
	}
	values := r.URL.Query()
	switch r.Method {
	case http.MethodGet:
		if docID == "" {
			writeOpenSearchError(w, &opensearch.Error{Kind: opensearch.KindValidation, Code: "document_id_required", Message: "document id is required", HTTPStatus: http.StatusBadRequest})
			return
		}
		exec("documents.get", params, values, nil)
	case http.MethodHead:
		if docID == "" {
			writeOpenSearchError(w, &opensearch.Error{Kind: opensearch.KindValidation, Code: "document_id_required", Message: "document id is required", HTTPStatus: http.StatusBadRequest})
			return
		}
		exec("documents.exists", params, values, nil)
	case http.MethodDelete:
		if docID == "" {
			writeOpenSearchError(w, &opensearch.Error{Kind: opensearch.KindValidation, Code: "document_id_required", Message: "document id is required", HTTPStatus: http.StatusBadRequest})
			return
		}
		exec("documents.delete", params, values, nil)
	case http.MethodPut:
		if docID == "" {
			writeOpenSearchError(w, &opensearch.Error{Kind: opensearch.KindValidation, Code: "document_id_required", Message: "document id is required", HTTPStatus: http.StatusBadRequest})
			return
		}
		body, err := readOpenSearchBody(w, r, maxOpenSearchBody)
		if err != nil {
			writeOpenSearchError(w, err)
			return
		}
		exec("documents.index", params, values, body)
	case http.MethodPatch:
		if docID == "" {
			writeOpenSearchError(w, &opensearch.Error{Kind: opensearch.KindValidation, Code: "document_id_required", Message: "document id is required", HTTPStatus: http.StatusBadRequest})
			return
		}
		body, err := readOpenSearchBody(w, r, maxOpenSearchBody)
		if err != nil {
			writeOpenSearchError(w, err)
			return
		}
		exec("documents.update", params, values, body)
	case http.MethodPost:
		body, err := readOpenSearchBody(w, r, maxOpenSearchBody)
		if err != nil {
			writeOpenSearchError(w, err)
			return
		}
		if docID == "" {
			exec("documents.create", params, values, body)
			return
		}
		exec("documents.create_with_id", params, values, body)
	default:
		writeOpenSearchError(w, &opensearch.Error{Kind: opensearch.KindValidation, Code: "method_not_allowed", Message: "method not allowed", HTTPStatus: http.StatusMethodNotAllowed})
	}
}

func (d *Daemon) handleOpenSearchBulk(w http.ResponseWriter, r *http.Request, connID string, exec func(string, map[string]string, url.Values, []byte)) {
	if r.Method != http.MethodPost {
		writeOpenSearchError(w, &opensearch.Error{Kind: opensearch.KindValidation, Code: "method_not_allowed", Message: "bulk requires POST", HTTPStatus: http.StatusMethodNotAllowed})
		return
	}
	body, err := readOpenSearchBody(w, r, maxOpenSearchBody)
	if err != nil {
		writeOpenSearchError(w, err)
		return
	}
	values := r.URL.Query()
	index := takeQueryParam(values, "index")
	op := "documents.bulk"
	params := map[string]string{}
	if index != "" {
		op = "documents.bulk_index"
		params["index"] = index
	}
	exec(op, params, values, body)
}

func (d *Daemon) handleOpenSearchMappings(w http.ResponseWriter, r *http.Request, connID string, rest []string, exec func(string, map[string]string, url.Values, []byte)) {
	values := r.URL.Query()
	index := takeQueryParam(values, "index")
	if len(rest) > 0 {
		index, _ = url.PathUnescape(rest[0])
	}
	params := map[string]string{}
	if index != "" {
		params["index"] = index
	}
	if r.Method == http.MethodPut || r.Method == http.MethodPost {
		if index == "" {
			writeOpenSearchError(w, &opensearch.Error{Kind: opensearch.KindValidation, Code: "index_required", Message: "index is required", HTTPStatus: http.StatusBadRequest})
			return
		}
		body, err := readOpenSearchBody(w, r, maxOpenSearchBody)
		if err != nil {
			writeOpenSearchError(w, err)
			return
		}
		exec("mappings.update", params, values, body)
		return
	}
	exec("mappings.get", params, values, nil)
}

func (d *Daemon) handleOpenSearchAliases(w http.ResponseWriter, r *http.Request, connID string, rest []string, exec func(string, map[string]string, url.Values, []byte)) {
	values := r.URL.Query()
	index := takeQueryParam(values, "index")
	alias := takeQueryParam(values, "alias")
	if len(rest) > 0 {
		index, _ = url.PathUnescape(rest[0])
	}
	if len(rest) > 1 {
		alias, _ = url.PathUnescape(rest[1])
	}
	params := map[string]string{}
	if index != "" {
		params["index"] = index
	}
	if alias != "" {
		params["alias"] = alias
	}
	switch r.Method {
	case http.MethodGet, http.MethodHead:
		if index == "" {
			exec("aliases.list", nil, values, nil)
			return
		}
		exec("aliases.get", params, values, nil)
	case http.MethodPut:
		if index != "" && alias != "" {
			body, err := readOpenSearchBody(w, r, maxOpenSearchBody)
			if err != nil {
				writeOpenSearchError(w, err)
				return
			}
			exec("aliases.create", params, values, body)
			return
		}
		body, err := readOpenSearchBody(w, r, maxOpenSearchBody)
		if err != nil {
			writeOpenSearchError(w, err)
			return
		}
		exec("aliases.update", nil, values, body)
	case http.MethodPost:
		body, err := readOpenSearchBody(w, r, maxOpenSearchBody)
		if err != nil {
			writeOpenSearchError(w, err)
			return
		}
		exec("aliases.update", nil, values, body)
	case http.MethodDelete:
		if index == "" || alias == "" {
			writeOpenSearchError(w, &opensearch.Error{Kind: opensearch.KindValidation, Code: "index_and_alias_required", Message: "index and alias are required", HTTPStatus: http.StatusBadRequest})
			return
		}
		exec("aliases.delete", params, values, nil)
	default:
		writeOpenSearchError(w, &opensearch.Error{Kind: opensearch.KindValidation, Code: "method_not_allowed", Message: "method not allowed", HTTPStatus: http.StatusMethodNotAllowed})
	}
}

func (d *Daemon) handleOpenSearchTemplates(w http.ResponseWriter, r *http.Request, connID string, rest []string, exec func(string, map[string]string, url.Values, []byte), prefix string) {
	values := r.URL.Query()
	name := ""
	if len(rest) > 0 {
		name, _ = url.PathUnescape(rest[0])
	}
	params := map[string]string{}
	if name != "" {
		params["template"] = name
	}
	switch r.Method {
	case http.MethodGet, http.MethodHead:
		if name == "" {
			exec(prefix+".list", nil, values, nil)
			return
		}
		exec(prefix+".get", params, values, nil)
	case http.MethodPut, http.MethodPost:
		if name == "" {
			writeOpenSearchError(w, &opensearch.Error{Kind: opensearch.KindValidation, Code: "template_required", Message: "template name is required", HTTPStatus: http.StatusBadRequest})
			return
		}
		body, err := readOpenSearchBody(w, r, maxOpenSearchBody)
		if err != nil {
			writeOpenSearchError(w, err)
			return
		}
		exec(prefix+".create", params, values, body)
	case http.MethodDelete:
		if name == "" {
			writeOpenSearchError(w, &opensearch.Error{Kind: opensearch.KindValidation, Code: "template_required", Message: "template name is required", HTTPStatus: http.StatusBadRequest})
			return
		}
		exec(prefix+".delete", params, values, nil)
	default:
		writeOpenSearchError(w, &opensearch.Error{Kind: opensearch.KindValidation, Code: "method_not_allowed", Message: "method not allowed", HTTPStatus: http.StatusMethodNotAllowed})
	}
}

func (d *Daemon) handleOpenSearchDataStreams(w http.ResponseWriter, r *http.Request, connID string, rest []string, exec func(string, map[string]string, url.Values, []byte)) {
	values := r.URL.Query()
	name := ""
	if len(rest) > 0 {
		name, _ = url.PathUnescape(rest[0])
	}
	if name == "_rollover" || (len(rest) > 1 && rest[1] == "rollover") || (len(rest) > 1 && rest[1] == "_rollover") {
		target := name
		if name == "_rollover" && len(rest) > 1 {
			target = rest[1]
		}
		exec("data_streams.rollover", map[string]string{"data_stream": target}, values, nil)
		return
	}
	params := map[string]string{}
	if name != "" {
		params["data_stream"] = name
	}
	switch r.Method {
	case http.MethodGet, http.MethodHead:
		if name == "" {
			exec("data_streams.list", nil, values, nil)
			return
		}
		exec("data_streams.get", params, values, nil)
	case http.MethodPut, http.MethodPost:
		if name == "" {
			writeOpenSearchError(w, &opensearch.Error{Kind: opensearch.KindValidation, Code: "data_stream_required", Message: "data stream name is required", HTTPStatus: http.StatusBadRequest})
			return
		}
		exec("data_streams.create", params, values, nil)
	case http.MethodDelete:
		if name == "" {
			writeOpenSearchError(w, &opensearch.Error{Kind: opensearch.KindValidation, Code: "data_stream_required", Message: "data stream name is required", HTTPStatus: http.StatusBadRequest})
			return
		}
		exec("data_streams.delete", params, values, nil)
	default:
		writeOpenSearchError(w, &opensearch.Error{Kind: opensearch.KindValidation, Code: "method_not_allowed", Message: "method not allowed", HTTPStatus: http.StatusMethodNotAllowed})
	}
}

func (d *Daemon) handleOpenSearchPipelines(w http.ResponseWriter, r *http.Request, connID string, rest []string, exec func(string, map[string]string, url.Values, []byte)) {
	values := r.URL.Query()
	name := ""
	if len(rest) > 0 {
		name, _ = url.PathUnescape(rest[0])
	}
	if name == "_simulate" || (len(rest) > 1 && rest[1] == "_simulate") {
		body, err := readOpenSearchBody(w, r, maxOpenSearchBody)
		if err != nil {
			writeOpenSearchError(w, err)
			return
		}
		exec("ingest.simulate", nil, values, body)
		return
	}
	params := map[string]string{}
	if name != "" {
		params["pipeline_id"] = name
	}
	switch r.Method {
	case http.MethodGet, http.MethodHead:
		if name == "" {
			exec("ingest.list", nil, values, nil)
			return
		}
		exec("ingest.get", params, values, nil)
	case http.MethodPut, http.MethodPost:
		if name == "" {
			writeOpenSearchError(w, &opensearch.Error{Kind: opensearch.KindValidation, Code: "pipeline_required", Message: "pipeline id is required", HTTPStatus: http.StatusBadRequest})
			return
		}
		body, err := readOpenSearchBody(w, r, maxOpenSearchBody)
		if err != nil {
			writeOpenSearchError(w, err)
			return
		}
		exec("ingest.create", params, values, body)
	case http.MethodDelete:
		if name == "" {
			writeOpenSearchError(w, &opensearch.Error{Kind: opensearch.KindValidation, Code: "pipeline_required", Message: "pipeline id is required", HTTPStatus: http.StatusBadRequest})
			return
		}
		exec("ingest.delete", params, values, nil)
	default:
		writeOpenSearchError(w, &opensearch.Error{Kind: opensearch.KindValidation, Code: "method_not_allowed", Message: "method not allowed", HTTPStatus: http.StatusMethodNotAllowed})
	}
}

func (d *Daemon) handleOpenSearchSnapshots(w http.ResponseWriter, r *http.Request, connID string, rest []string, exec func(string, map[string]string, url.Values, []byte)) {
	values := r.URL.Query()
	if len(rest) == 0 {
		switch r.Method {
		case http.MethodGet:
			exec("snapshots.repositories.list", nil, values, nil)
		default:
			writeOpenSearchError(w, &opensearch.Error{Kind: opensearch.KindValidation, Code: "method_not_allowed", Message: "method not allowed", HTTPStatus: http.StatusMethodNotAllowed})
		}
		return
	}
	if rest[0] == "status" {
		exec("snapshots.status", nil, values, nil)
		return
	}
	if rest[0] == "repositories" {
		repo := ""
		if len(rest) > 1 {
			repo, _ = url.PathUnescape(rest[1])
		}
		params := map[string]string{}
		if repo != "" {
			params["repository"] = repo
		}
		switch r.Method {
		case http.MethodGet:
			if repo == "" {
				exec("snapshots.repositories.list", nil, values, nil)
				return
			}
			exec("snapshots.repositories.get", params, values, nil)
		case http.MethodPut, http.MethodPost:
			if repo == "" {
				writeOpenSearchError(w, &opensearch.Error{Kind: opensearch.KindValidation, Code: "repository_required", Message: "repository is required", HTTPStatus: http.StatusBadRequest})
				return
			}
			body, err := readOpenSearchBody(w, r, maxOpenSearchBody)
			if err != nil {
				writeOpenSearchError(w, err)
				return
			}
			exec("snapshots.repositories.create", params, values, body)
		case http.MethodDelete:
			if repo == "" {
				writeOpenSearchError(w, &opensearch.Error{Kind: opensearch.KindValidation, Code: "repository_required", Message: "repository is required", HTTPStatus: http.StatusBadRequest})
				return
			}
			exec("snapshots.repositories.delete", params, values, nil)
		default:
			writeOpenSearchError(w, &opensearch.Error{Kind: opensearch.KindValidation, Code: "method_not_allowed", Message: "method not allowed", HTTPStatus: http.StatusMethodNotAllowed})
		}
		return
	}
	repo, _ := url.PathUnescape(rest[0])
	snapshot := ""
	if len(rest) > 1 {
		snapshot, _ = url.PathUnescape(rest[1])
	}
	params := map[string]string{"repository": repo}
	if snapshot != "" {
		params["snapshot"] = snapshot
	}
	if len(rest) > 2 && (rest[2] == "restore" || rest[2] == "_restore") {
		body, err := readOpenSearchBody(w, r, maxOpenSearchBody)
		if err != nil {
			writeOpenSearchError(w, err)
			return
		}
		exec("snapshots.restore", params, values, body)
		return
	}
	switch r.Method {
	case http.MethodGet, http.MethodHead:
		if snapshot == "" {
			exec("snapshots.list", params, values, nil)
			return
		}
		exec("snapshots.get", params, values, nil)
	case http.MethodPut, http.MethodPost:
		if snapshot == "" {
			writeOpenSearchError(w, &opensearch.Error{Kind: opensearch.KindValidation, Code: "snapshot_required", Message: "snapshot name is required", HTTPStatus: http.StatusBadRequest})
			return
		}
		body, err := readOpenSearchBody(w, r, maxOpenSearchBody)
		if err != nil {
			writeOpenSearchError(w, err)
			return
		}
		exec("snapshots.create", params, values, body)
	case http.MethodDelete:
		if snapshot == "" {
			writeOpenSearchError(w, &opensearch.Error{Kind: opensearch.KindValidation, Code: "snapshot_required", Message: "snapshot name is required", HTTPStatus: http.StatusBadRequest})
			return
		}
		exec("snapshots.delete", params, values, nil)
	default:
		writeOpenSearchError(w, &opensearch.Error{Kind: opensearch.KindValidation, Code: "method_not_allowed", Message: "method not allowed", HTTPStatus: http.StatusMethodNotAllowed})
	}
}

func (d *Daemon) handleOpenSearchSecurity(w http.ResponseWriter, r *http.Request, connID string, rest []string, exec func(string, map[string]string, url.Values, []byte)) {
	if len(rest) == 0 {
		writeOpenSearchError(w, &opensearch.Error{Kind: opensearch.KindValidation, Code: "invalid_security_path", Message: "security resource is required", HTTPStatus: http.StatusBadRequest})
		return
	}
	values := r.URL.Query()
	resource := rest[0]
	key := ""
	if len(rest) > 1 {
		key, _ = url.PathUnescape(rest[1])
	}
	prefix := ""
	paramName := ""
	switch resource {
	case "users":
		prefix, paramName = "security.users", "username"
	case "roles":
		prefix, paramName = "security.roles", "role"
	case "role-mappings", "role_mappings":
		prefix, paramName = "security.role_mappings", "role"
	case "tenants":
		prefix, paramName = "security.tenants", "tenant"
	case "config":
		switch r.Method {
		case http.MethodGet:
			exec("security.config.get", nil, values, nil)
		case http.MethodPut, http.MethodPost:
			body, err := readOpenSearchBody(w, r, maxOpenSearchBody)
			if err != nil {
				writeOpenSearchError(w, err)
				return
			}
			exec("security.config.update", nil, values, body)
		default:
			writeOpenSearchError(w, &opensearch.Error{Kind: opensearch.KindValidation, Code: "method_not_allowed", Message: "method not allowed", HTTPStatus: http.StatusMethodNotAllowed})
		}
		return
	default:
		writeOpenSearchError(w, &opensearch.Error{Kind: opensearch.KindUnsupportedOperation, Code: "not_found", Message: "not found", HTTPStatus: http.StatusNotFound})
		return
	}
	params := map[string]string{}
	if key != "" {
		params[paramName] = key
	}
	switch r.Method {
	case http.MethodGet, http.MethodHead:
		if key == "" {
			exec(prefix+".list", nil, values, nil)
			return
		}
		exec(prefix+".get", params, values, nil)
	case http.MethodPut, http.MethodPost:
		if key == "" {
			writeOpenSearchError(w, &opensearch.Error{Kind: opensearch.KindValidation, Code: "resource_required", Message: resource + " identifier is required", HTTPStatus: http.StatusBadRequest})
			return
		}
		body, err := readOpenSearchBody(w, r, maxOpenSearchBody)
		if err != nil {
			writeOpenSearchError(w, err)
			return
		}
		exec(prefix+".create", params, values, body)
	case http.MethodDelete:
		if key == "" {
			writeOpenSearchError(w, &opensearch.Error{Kind: opensearch.KindValidation, Code: "resource_required", Message: resource + " identifier is required", HTTPStatus: http.StatusBadRequest})
			return
		}
		exec(prefix+".delete", params, values, nil)
	default:
		writeOpenSearchError(w, &opensearch.Error{Kind: opensearch.KindValidation, Code: "method_not_allowed", Message: "method not allowed", HTTPStatus: http.StatusMethodNotAllowed})
	}
}
