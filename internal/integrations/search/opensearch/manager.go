package opensearch

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/ghrushneshr25/querion/internal/common/audit"
	authorization "github.com/ghrushneshr25/querion/internal/common/authorization"
	"github.com/ghrushneshr25/querion/internal/common/capabilities"
	commonmodels "github.com/ghrushneshr25/querion/internal/common/models"
	"github.com/ghrushneshr25/querion/internal/config"
	awsprofiles "github.com/ghrushneshr25/querion/internal/integrations/cloud/aws/profiles"
	"github.com/ghrushneshr25/querion/internal/platform"
	"github.com/ghrushneshr25/querion/internal/store"
)

const maxLocalAuditRecords = 500

type cachedClient struct {
	client      *client
	fingerprint string
}

type capabilityCache struct {
	fingerprint  string
	capabilities Capabilities
}

// Manager executes OpenSearch operations against profiles in the connection
// store. It enforces connection access mode, platform RBAC when available, and
// records audit/execution history.
type Manager struct {
	store store.ConfigStore

	mu         sync.Mutex
	clients    map[string]*cachedClient
	caps       map[string]capabilityCache
	localAudit *audit.MemoryPersister
	awsStarted bool
	awsCancel  context.CancelFunc
	awsWG      sync.WaitGroup
}

func NewManager(st store.ConfigStore) *Manager {
	return &Manager{
		store:      st,
		clients:    map[string]*cachedClient{},
		caps:       map[string]capabilityCache{},
		localAudit: audit.NewMemoryPersister(maxLocalAuditRecords),
	}
}

func (m *Manager) Close() {
	if m == nil {
		return
	}
	m.mu.Lock()
	if m.awsCancel != nil {
		m.awsCancel()
		m.awsCancel = nil
	}
	clients := m.clients
	m.clients = map[string]*cachedClient{}
	m.caps = map[string]capabilityCache{}
	m.mu.Unlock()
	for _, c := range clients {
		if c != nil && c.client != nil {
			c.client.close()
		}
	}
	m.awsWG.Wait()
}

func (m *Manager) startAWSProfileWatcherLocked() {
	if m.awsStarted {
		return
	}
	m.awsStarted = true
	ctx, cancel := context.WithCancel(context.Background())
	m.awsCancel = cancel
	prev, err := awsprofiles.Read()
	m.awsWG.Add(1)
	go func() {
		defer m.awsWG.Done()
		m.monitorAWSProfiles(ctx, prev, err == nil)
	}()
}

func (m *Manager) monitorAWSProfiles(ctx context.Context, prev awsprofiles.Snapshot, havePrev bool) {
	ticker := time.NewTicker(awsprofiles.DefaultPollInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			cur, err := awsprofiles.Read()
			if err != nil {
				continue
			}
			if !havePrev {
				prev = cur
				havePrev = true
				continue
			}
			changed := cur.ChangedProfiles(prev)
			prev = cur
			if len(changed) > 0 {
				m.RefreshAWSProfiles(changed)
			}
		}
	}
}

// RefreshAWSProfiles evicts cached OpenSearch clients for profiles that depend
// on one of the changed named AWS profiles.
func (m *Manager) RefreshAWSProfiles(awsProfiles []string) []string {
	if m == nil || len(awsProfiles) == 0 {
		return nil
	}
	changed := make(map[string]struct{}, len(awsProfiles))
	for _, name := range awsProfiles {
		name = strings.TrimSpace(name)
		if name == "" {
			name = "default"
		}
		changed[name] = struct{}{}
	}
	m.mu.Lock()
	var matched []config.Profile
	for _, cached := range m.clients {
		if cached == nil || cached.client == nil {
			continue
		}
		p := cached.client.profile
		match := false
		for _, name := range p.AWSProfileNames() {
			if _, ok := changed[name]; ok {
				match = true
				break
			}
		}
		if match {
			matched = append(matched, p)
		}
	}
	m.mu.Unlock()
	if len(matched) == 0 {
		return nil
	}
	names := make([]string, 0, len(matched))
	ptrs := make([]*config.Profile, len(matched))
	for i := range matched {
		ptrs[i] = &matched[i]
		names = append(names, matched[i].Name)
	}
	m.ForgetProfiles(ptrs...)
	return names
}

// ForgetProfiles closes and removes cached clients and capability data for the
// given profiles so the next operation reconnects using updated settings or
// credentials.
func (m *Manager) ForgetProfiles(profiles ...*config.Profile) {
	if m == nil {
		return
	}
	keys := map[string]struct{}{}
	for _, p := range profiles {
		if p == nil {
			continue
		}
		keys[profileKey(p)] = struct{}{}
	}
	if len(keys) == 0 {
		return
	}
	var closes []*client
	m.mu.Lock()
	for key := range keys {
		if cached := m.clients[key]; cached != nil && cached.client != nil {
			closes = append(closes, cached.client)
		}
		delete(m.clients, key)
		delete(m.caps, key)
	}
	m.mu.Unlock()
	for _, c := range closes {
		c.close()
	}
}

func profileKey(p *config.Profile) string {
	if p.ID != "" {
		return p.ID
	}
	return "name:" + p.Name
}

func findStoredProfile(cfg *config.Config, ref string) (*config.Profile, bool) {
	if cfg == nil || ref == "" {
		return nil, false
	}
	if p, ok := cfg.ProfileByID(ref); ok {
		return p, true
	}
	return cfg.ProfileByName(ref)
}

func (m *Manager) resolveProfile(connection string) (*config.Profile, error) {
	if m == nil || m.store == nil {
		return nil, &Error{Kind: KindConnectionFailure, Code: "store_unavailable", Message: "connection store is unavailable", HTTPStatus: http.StatusServiceUnavailable}
	}
	if strings.TrimSpace(connection) == "" {
		return nil, &Error{Kind: KindValidation, Code: "connection_required", Message: "connection is required", HTTPStatus: http.StatusBadRequest}
	}
	snap, err := m.store.Load()
	if err != nil {
		return nil, &Error{Kind: KindConnectionFailure, Code: "store_unavailable", Message: "could not load connection store", HTTPStatus: http.StatusServiceUnavailable}
	}
	p, ok := findStoredProfile(snap.Config, connection)
	if !ok {
		return nil, &Error{Kind: KindConnectionNotFound, Code: "connection_not_found", Message: fmt.Sprintf("connection %q was not found", connection), HTTPStatus: http.StatusNotFound}
	}
	if !p.IsOpenSearch() {
		return nil, &Error{Kind: KindValidation, Code: "not_opensearch", Message: fmt.Sprintf("connection %q is not an OpenSearch connection", connection), HTTPStatus: http.StatusBadRequest}
	}
	cp := *p
	cp.Credentials = p.Credentials
	if p.AWS != nil {
		awsCopy := *p.AWS
		cp.AWS = &awsCopy
	}
	return &cp, nil
}

// HasConnections reports whether the store contains at least one OpenSearch
// profile. MCP uses this to gate exposure of OpenSearch tools.
func (m *Manager) HasConnections() bool {
	if m == nil || m.store == nil {
		return false
	}
	snap, err := m.store.Load()
	if err != nil || snap == nil || snap.Config == nil {
		return false
	}
	for i := range snap.Config.Profiles {
		if snap.Config.Profiles[i].IsOpenSearch() {
			return true
		}
	}
	return false
}

func (m *Manager) clientFor(profile *config.Profile) (*client, error) {
	key := profileKey(profile)
	fp, _ := config.ProfileFingerprint(*profile)
	m.mu.Lock()
	if cached := m.clients[key]; cached != nil && cached.fingerprint == fp {
		m.mu.Unlock()
		return cached.client, nil
	}
	m.mu.Unlock()
	c, err := newClient(*profile)
	if err != nil {
		return nil, err
	}
	m.mu.Lock()
	old := m.clients[key]
	m.clients[key] = &cachedClient{client: c, fingerprint: fp}
	if len(profile.AWSProfileNames()) > 0 {
		m.startAWSProfileWatcherLocked()
	}
	m.mu.Unlock()
	if old != nil && old.client != c {
		old.client.close()
	}
	return c, nil
}

func cloneCapabilities(c Capabilities) Capabilities {
	cp := c
	cp.Features = make(map[string]bool, len(c.Features))
	for k, v := range c.Features {
		cp.Features[k] = v
	}
	if c.Plugins != nil {
		cp.Plugins = append([]string(nil), c.Plugins...)
	}
	return cp
}

func discoverCapabilities(ctx context.Context, c *client, profile config.Profile) (Capabilities, error) {
	resp, _, err := c.do(ctx, http.MethodGet, "/", nil, nil, BodyNone)
	if err != nil {
		return Capabilities{}, err
	}
	if resp.status < 200 || resp.status >= 300 {
		return Capabilities{}, mapHTTPError(Operation{Name: "cluster.info"}, resp)
	}
	var info struct {
		ClusterName string `json:"cluster_name"`
		ClusterUUID string `json:"cluster_uuid"`
		Version     struct {
			Number       string `json:"number"`
			Distribution string `json:"distribution"`
		} `json:"version"`
	}
	if err := json.Unmarshal(resp.body, &info); err != nil {
		return Capabilities{}, &Error{Kind: KindOpenSearchRequest, Code: "invalid_cluster_info", Message: "OpenSearch returned an invalid cluster info response", HTTPStatus: http.StatusBadGateway}
	}
	var plugins []string
	pluginResp, _, pluginErr := c.do(ctx, http.MethodGet, "/_cat/plugins", map[string]string{"format": "json"}, nil, BodyNone)
	if pluginErr == nil && pluginResp.status >= 200 && pluginResp.status < 300 {
		var rows []map[string]any
		if json.Unmarshal(pluginResp.body, &rows) == nil {
			for _, row := range rows {
				name := ""
				for _, k := range []string{"component", "name", "plugin"} {
					if v, ok := row[k].(string); ok && v != "" {
						name = v
						break
					}
				}
				if name != "" {
					plugins = append(plugins, name)
				}
			}
		}
	}
	joined := strings.ToLower(strings.Join(plugins, " "))
	excluded := map[string]bool{}
	if profile.Connection.DeploymentType == config.DeploymentAWSServerless {
		excluded["security"] = true
		excluded["ism"] = true
	}
	features := capabilities.Default.EvaluateFeatures(IntegrationID, joined, excluded)
	return Capabilities{
		Version:        info.Version.Number,
		Distribution:   info.Version.Distribution,
		ClusterName:    info.ClusterName,
		ClusterUUID:    info.ClusterUUID,
		DeploymentType: profile.Connection.DeploymentType,
		Features:       features,
		Plugins:        plugins,
		DiscoveredAt:   time.Now().UTC(),
	}, nil
}

func (m *Manager) ensureCapabilities(ctx context.Context, profile *config.Profile) (*Capabilities, error) {
	key := profileKey(profile)
	fp, _ := config.ProfileFingerprint(*profile)
	m.mu.Lock()
	if cached, ok := m.caps[key]; ok && cached.fingerprint == fp {
		caps := cloneCapabilities(cached.capabilities)
		m.mu.Unlock()
		return &caps, nil
	}
	m.mu.Unlock()
	c, err := m.clientFor(profile)
	if err != nil {
		return nil, err
	}
	caps, err := discoverCapabilities(ctx, c, *profile)
	if err != nil {
		return nil, err
	}
	m.mu.Lock()
	m.caps[key] = capabilityCache{fingerprint: fp, capabilities: cloneCapabilities(caps)}
	m.mu.Unlock()
	return &caps, nil
}

// TestProfile validates a draft or saved OpenSearch profile without storing it.
func TestProfile(ctx context.Context, profile config.Profile) (TestResult, error) {
	cfg := &config.Config{Profiles: []config.Profile{profile}}
	cfg.Normalize()
	if err := cfg.ValidateAllowEmpty(); err != nil {
		return TestResult{Name: profile.Name, ErrorKind: string(KindValidation), Error: err.Error()}, &Error{Kind: KindValidation, Code: "invalid_profile", Message: err.Error(), HTTPStatus: http.StatusBadRequest}
	}
	profile = cfg.Profiles[0]
	c, err := newClient(profile)
	if err != nil {
		oe := AsError(err)
		return TestResult{Name: profile.Name, ErrorKind: string(oe.Kind), Error: oe.Message}, err
	}
	defer c.close()
	start := time.Now()
	caps, err := discoverCapabilities(ctx, c, profile)
	latency := time.Since(start).Milliseconds()
	if err != nil {
		oe := AsError(err)
		return TestResult{Name: profile.Name, OK: false, LatencyMS: latency, ErrorKind: string(oe.Kind), Error: oe.Message}, err
	}
	return TestResult{Name: profile.Name, OK: true, LatencyMS: latency, Capabilities: caps}, nil
}

func (m *Manager) TestConnection(ctx context.Context, connection string) (TestResult, error) {
	profile, err := m.resolveProfile(connection)
	if err != nil {
		return TestResult{Name: connection, ErrorKind: string(AsError(err).Kind), Error: AsError(err).Message}, err
	}
	if err := authorizeCapability(ctx, profile, syntheticReadOp("test_connection", authorization.CapOpenSearchConnectionView)); err != nil {
		return TestResult{Name: profile.Name, ErrorKind: string(AsError(err).Kind), Error: AsError(err).Message}, err
	}
	result, err := TestProfile(ctx, *profile)
	if err == nil {
		fp, _ := config.ProfileFingerprint(*profile)
		m.mu.Lock()
		m.caps[profileKey(profile)] = capabilityCache{fingerprint: fp, capabilities: cloneCapabilities(result.Capabilities)}
		m.mu.Unlock()
	}
	return result, err
}

func syntheticReadOp(name string, capability platform.Capability) Operation {
	return Operation{Name: name, Class: ClassRead, Capability: capability, Method: http.MethodGet}
}

func authorizeCapability(ctx context.Context, profile *config.Profile, op Operation) error {
	app, ok := platform.AppFromContext(ctx)
	if !ok || app == nil {
		return nil
	}
	actor, ok := platform.ActorFromContext(ctx)
	if !ok || actor.Type == "" || actor.Type == platform.ActorAnonymous {
		return &Error{Kind: KindAuthenticationFailure, Code: "unauthenticated", Message: "authentication is required", HTTPStatus: http.StatusUnauthorized}
	}
	connectionID := profile.ID
	if connectionID == "" {
		connectionID = profile.Name
	}
	if err := app.AuthorizeConnection(ctx, actor, op.Capability, connectionID, profile.WritesAllowed()); err != nil {
		kind := KindAuthorizationFailure
		if errors.Is(err, platform.ErrPolicy) {
			kind = KindReadOnlyRestriction
		}
		return &Error{Kind: kind, Code: "forbidden", Message: "access denied: " + err.Error(), HTTPStatus: http.StatusForbidden}
	}
	return nil
}

func validateBody(op Operation, body []byte) ([]byte, error) {
	if len(body) > 64<<20 {
		return nil, &Error{Kind: KindValidation, Code: "request_too_large", Message: "request body exceeds 64 MiB", HTTPStatus: http.StatusRequestEntityTooLarge}
	}
	switch op.BodyFormat {
	case BodyJSON:
		trimmed := strings.TrimSpace(string(body))
		if trimmed == "" {
			return []byte("{}"), nil
		}
		var probe any
		if err := json.Unmarshal(body, &probe); err != nil {
			return nil, &Error{Kind: KindInvalidQuery, Code: "invalid_json", Message: "request body is not valid JSON", HTTPStatus: http.StatusBadRequest}
		}
		return body, nil
	case BodyNDJSON:
		if len(strings.TrimSpace(string(body))) == 0 {
			return nil, &Error{Kind: KindValidation, Code: "body_required", Message: "operation " + op.Name + " requires a request body", HTTPStatus: http.StatusBadRequest}
		}
		return body, nil
	default:
		return body, nil
	}
}

func mergeQuery(defaults, query map[string]string) map[string]string {
	out := map[string]string{}
	for k, v := range defaults {
		out[k] = v
	}
	for k, v := range query {
		if strings.TrimSpace(k) != "" {
			out[k] = v
		}
	}
	return out
}

func bodyHasErrors(raw []byte) bool {
	var probe struct {
		Errors bool `json:"errors"`
	}
	return json.Unmarshal(raw, &probe) == nil && probe.Errors
}

// Execute runs one registered operation through the full authorization,
// read-only, capability, execution, and audit pipeline.
func (m *Manager) Execute(ctx context.Context, req Request) (*Response, error) {
	op, ok := OperationByName(req.Operation)
	if !ok {
		oe := &Error{Kind: KindUnsupportedOperation, Code: "unsupported_operation", Message: fmt.Sprintf("unknown or unsupported OpenSearch operation %q", req.Operation), HTTPStatus: http.StatusNotFound}
		// Audit unknown-operation attempts when the connection can be resolved.
		// No provider request is issued.
		if profile, err := m.resolveProfile(req.Connection); err == nil {
			unknown := Operation{Name: req.Operation, Class: commonmodels.OperationUnknown}
			m.recordBlocked(ctx, profile, unknown, req.Operation, req.Body, oe)
		}
		return nil, oe
	}
	profile, err := m.resolveProfile(req.Connection)
	if err != nil {
		return nil, err
	}
	path, err := BuildPath(op, req.Params)
	if err != nil {
		return nil, err
	}
	body, err := validateBody(op, req.Body)
	if err != nil {
		return nil, err
	}
	writable := profile.WritesAllowed()
	accessMode := authorization.AccessModeFromAllowWrites(writable)
	operationClass := authorization.ClassifyOperation(string(op.Class))
	if op.Class == ClassMutation && !accessMode.AllowsOperationClass(operationClass) {
		oe := commonErrorReadOnly(profile.Name, op.Name)
		m.recordBlocked(ctx, profile, op, path, body, oe)
		return nil, oe
	}
	if err := authorizeCapability(ctx, profile, op); err != nil {
		m.recordBlocked(ctx, profile, op, path, body, AsError(err))
		return nil, err
	}
	caps, err := m.ensureCapabilities(ctx, profile)
	if err != nil {
		m.recordBlocked(ctx, profile, op, path, body, AsError(err))
		return nil, err
	}
	if op.Requires != "" && !caps.Has(op.Requires) {
		oe := capabilityError(op)
		m.recordBlocked(ctx, profile, op, path, body, oe)
		return nil, oe
	}
	c, err := m.clientFor(profile)
	if err != nil {
		oe := AsError(err)
		m.recordBlocked(ctx, profile, op, path, body, oe)
		return nil, err
	}
	handle, err := m.beginAudit(ctx, profile, op, path, body)
	if err != nil {
		return nil, err
	}
	query := mergeQuery(op.DefaultQuery, req.Query)
	raw, duration, err := c.do(ctx, op.Method, path, query, body, op.BodyFormat)
	if err != nil {
		oe := AsError(err)
		m.finishAudit(ctx, handle, profile, op, path, auditStatusForError(oe), 0, duration, oe)
		return nil, oe
	}
	if raw.status < 200 || raw.status >= 300 {
		oe := mapHTTPError(op, raw)
		m.finishAudit(ctx, handle, profile, op, path, auditStatusForError(oe), raw.status, duration, oe)
		return nil, oe
	}
	resp := &Response{
		Operation:   op.Name,
		Class:       op.Class,
		Capability:  string(op.Capability),
		AllowWrites: profile.WritesAllowed(),
		Method:      op.Method,
		Path:        path,
		StatusCode:  raw.status,
		Body:        encodeBodyForJSONResponse(raw.body),
		DurationMS:  duration,
	}
	if op.Name == "documents.bulk" || op.Name == "documents.bulk_index" {
		resp.PartialFailure = bodyHasErrors(raw.body)
	}
	status := "success"
	var finishErr *Error
	if resp.PartialFailure {
		status = "failure"
		finishErr = &Error{Kind: KindPartialBulkFailure, Code: "partial_bulk_failure", Message: "one or more bulk items failed", HTTPStatus: http.StatusOK}
	}
	m.finishAudit(ctx, handle, profile, op, path, status, raw.status, duration, finishErr)
	return resp, nil
}

func commonErrorReadOnly(connection, operation string) *Error {
	return &Error{
		Kind:       KindReadOnlyRestriction,
		Code:       "read_only_connection",
		Message:    fmt.Sprintf("connection %q is read-only; operation %s is blocked", connection, operation),
		HTTPStatus: http.StatusForbidden,
	}
}

func auditStatusForError(err *Error) string {
	if err == nil {
		return "success"
	}
	switch err.Kind {
	case KindReadOnlyRestriction, KindAuthorizationFailure, KindAuthenticationFailure, KindCapabilityUnavailable, KindUnsupportedOperation:
		return "denied"
	case KindTimeout:
		if err.Code == "request_cancelled" {
			return "cancelled"
		}
		return "timeout"
	default:
		return "failure"
	}
}

type auditHandle struct {
	startedAt   time.Time
	execID      uuid.UUID
	execStarted bool
	app         *platform.App
	actor       platform.Actor
	hasActor    bool
	requestID   uuid.UUID
	hasReqID    bool
	protocol    string
}

func auditQueryText(op Operation, path string, body []byte) string {
	text := op.Method + " " + path
	if len(body) > 0 {
		b := body
		if len(b) > 16<<10 {
			b = b[:16<<10]
		}
		text += "\n" + string(b)
	}
	return text
}

func (m *Manager) beginAudit(ctx context.Context, profile *config.Profile, op Operation, path string, body []byte) (*auditHandle, error) {
	h := &auditHandle{startedAt: time.Now(), protocol: platform.ProtocolFromContext(ctx)}
	if h.protocol == "" {
		h.protocol = "http"
	}
	if app, ok := platform.AppFromContext(ctx); ok && app != nil {
		if actor, ok := platform.ActorFromContext(ctx); ok && actor.Type != "" && actor.Type != platform.ActorAnonymous {
			h.app = app
			h.actor = actor
			h.hasActor = true
			if reqID, ok := platform.RequestIDFromContext(ctx); ok {
				h.requestID = reqID
				h.hasReqID = true
				connectionID := profile.ID
				if connectionID == "" {
					connectionID = profile.Name
				}
				id, err := app.StartExecution(ctx, actor, reqID, h.protocol, connectionID, profile.Name, "", "opensearch:"+op.Name, auditQueryText(op, path, body))
				if err != nil {
					return nil, &Error{Kind: KindOpenSearchRequest, Code: "audit_unavailable", Message: "audit persistence unavailable", HTTPStatus: http.StatusServiceUnavailable}
				}
				h.execID = id
				h.execStarted = true
			}
		}
	}
	return h, nil
}

func openSearchOperationEvent(profile *config.Profile, opName, class, capability, path, method, status, protocol string, httpStatus int, durationMS int64, oe *Error, actor platform.Actor, hasActor bool, reqID, execID *uuid.UUID, metadata audit.Metadata) audit.Event {
	connectionID := profile.ID
	if connectionID == "" {
		connectionID = profile.Name
	}
	meta := audit.Metadata{
		"class":        class,
		"capability":   capability,
		"method":       method,
		"path":         path,
		"http_status":  httpStatus,
		"allow_writes": profile.WritesAllowed(),
	}
	for k, v := range metadata {
		meta[k] = v
	}
	eventType := audit.EventTypeOperationExecuted
	if status == string(audit.StatusDenied) {
		eventType = audit.EventTypeOperationDenied
	} else if status != string(audit.StatusSuccess) && status != "timeout" && status != "cancelled" {
		eventType = audit.EventTypeOperationFailed
	}
	errCode, errMessage, errKind := "", "", ""
	if oe != nil {
		errKind = string(oe.Kind)
		errCode = oe.Code
		if errCode == "" {
			errCode = errKind
		}
		errMessage = oe.Message
		meta["error_kind"] = errKind
		if oe.Code != "" {
			meta["error_code"] = oe.Code
		}
		meta["error"] = oe.Message
	}
	operationCategory := audit.OperationCategoryRead
	action := audit.ActionRead
	if class != string(ClassRead) {
		operationCategory = audit.OperationCategoryMutation
		action = audit.ActionWrite
	}
	authInfo := &audit.AuthorizationInfo{
		ConfiguredAccessMode: string(authorization.AccessModeFromAllowWrites(profile.WritesAllowed())),
		RequestedOperation:   capability,
		Allowed:              status == string(audit.StatusSuccess) || status == string(audit.StatusFailure) || status == string(audit.StatusPending),
		Mutating:             class == string(ClassMutation),
		ErrorCode:            errCode,
		Reason:               errMessage,
	}
	if authInfo.Allowed {
		authInfo.Decision = "allowed"
	} else {
		authInfo.Decision = "denied"
	}
	input := audit.Input{
		EventType:           eventType,
		Status:              audit.Status(status),
		Protocol:            protocol,
		RequestID:           reqID,
		ExecutionID:         execID,
		DurationMS:          &durationMS,
		HTTPStatus:          httpStatus,
		ErrorKind:           errKind,
		ErrorCode:           errCode,
		ErrorMessage:        errMessage,
		ConnectionID:        connectionID,
		ConnectionName:      profile.Name,
		IntegrationID:       IntegrationID,
		IntegrationCategory: string(commonmodels.CategorySearch),
		IntegrationType:     IntegrationID,
		Provider:            IntegrationID,
		OperationID:         opName,
		OperationName:       opName,
		OperationCategory:   operationCategory,
		Resource:            path,
		Action:              action,
		Class:               class,
		Capability:          capability,
		AllowWrites:         profile.WritesAllowed(),
		Metadata:            meta,
		Authorization:       authInfo,
	}
	if hasActor {
		input.ActorType = string(actor.Type)
		input.Subject = actor.Subject
		input.Username = actor.Username
		input.ClientID = actor.ClientID
		input.Roles = actor.Roles
		input.AuthMethod = actor.AuthMethod
	}
	ev, err := audit.BuildEvent(input)
	if err != nil {
		log.Printf("opensearch audit event build failed: %v", err)
	}
	ev.Path = path
	return audit.Normalize(ev)
}

func (m *Manager) finishAudit(ctx context.Context, h *auditHandle, profile *config.Profile, op Operation, path, status string, httpStatus int, durationMS int64, oe *Error) {
	if h == nil {
		return
	}
	connectionID := profile.ID
	if connectionID == "" {
		connectionID = profile.Name
	}
	var errCode, errDetails string
	if oe != nil {
		errCode = oe.Code
		if errCode == "" {
			errCode = string(oe.Kind)
		}
		errDetails = oe.Message
	}
	if h.execStarted && h.app != nil {
		fctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		_ = h.app.FinishExecution(fctx, h.execID, platform.ExecutionFinish{
			Status: status, ErrorCode: errCode, ErrorDetails: errDetails,
			TimedOut: status == "timeout", Cancelled: status == "cancelled",
		})
		cancel()
	}
	var reqPtr, execPtr *uuid.UUID
	if h.hasReqID {
		id := h.requestID
		reqPtr = &id
	}
	if h.execStarted {
		id := h.execID
		execPtr = &id
	}
	eventStatus := status
	switch status {
	case "success":
		eventStatus = string(audit.StatusSuccess)
	case "denied":
		eventStatus = string(audit.StatusDenied)
	case "timeout", "cancelled", "failure":
		eventStatus = string(audit.StatusFailure)
	}
	ev := openSearchOperationEvent(profile, op.Name, string(op.Class), string(op.Capability), path, op.Method, eventStatus, h.protocol, httpStatus, durationMS, oe, h.actor, h.hasActor, reqPtr, execPtr, nil)
	if h.hasActor && h.app != nil {
		if err := h.app.Persist(ctx, ev); err != nil {
			log.Printf("opensearch audit append failed: %v", err)
		}
		return
	}
	m.appendLocalAudit(ev)
}

func (m *Manager) recordBlocked(ctx context.Context, profile *config.Profile, op Operation, path string, body []byte, oe *Error) {
	if oe == nil {
		oe = &Error{Kind: KindAuthorizationFailure, Message: "operation blocked"}
	}
	status := auditStatusForError(oe)
	h := &auditHandle{startedAt: time.Now(), protocol: platform.ProtocolFromContext(ctx)}
	if h.protocol == "" {
		h.protocol = "http"
	}
	connectionID := profile.ID
	if connectionID == "" {
		connectionID = profile.Name
	}
	if app, ok := platform.AppFromContext(ctx); ok && app != nil {
		if actor, ok := platform.ActorFromContext(ctx); ok && actor.Type != "" && actor.Type != platform.ActorAnonymous {
			h.app = app
			h.actor = actor
			h.hasActor = true
			if reqID, ok := platform.RequestIDFromContext(ctx); ok {
				h.requestID = reqID
				h.hasReqID = true
				_, _ = app.RecordDeniedExecution(ctx, actor, reqID, h.protocol, connectionID, profile.Name, "opensearch:"+op.Name, auditQueryText(op, path, body), oe.Code, oe.Message)
			}
		}
	}
	m.finishAudit(ctx, h, profile, op, path, status, oe.HTTPStatus, 0, oe)
}

func (m *Manager) appendLocalAudit(rec audit.Event) {
	if m.localAudit == nil {
		m.localAudit = audit.NewMemoryPersister(maxLocalAuditRecords)
	}
	_ = m.localAudit.Persist(context.Background(), rec)
}

// Profile returns a sanitized profile after verifying connection view rights.
func (m *Manager) Profile(ctx context.Context, connection string) (*config.Profile, error) {
	profile, err := m.resolveProfile(connection)
	if err != nil {
		return nil, err
	}
	if err := authorizeCapability(ctx, profile, syntheticReadOp("connection.view", authorization.CapOpenSearchConnectionView)); err != nil {
		return nil, err
	}
	sanitized := *profile
	sanitized.Credentials.Password = ""
	sanitized.Credentials.APIKey = ""
	return &sanitized, nil
}

// UpdateConnection applies a partial update, including access mode changes,
// with store compare-and-swap semantics and audit logging.
func (m *Manager) UpdateConnection(ctx context.Context, connection string, rawPatch []byte) (*config.Profile, error) {
	existing, err := m.resolveProfile(connection)
	if err != nil {
		return nil, err
	}
	if err := authorizeCapability(ctx, existing, syntheticReadOp("connection.manage", authorization.CapOpenSearchConnectionManage)); err != nil {
		return nil, err
	}
	patch, err := parseUpdatePatch(rawPatch)
	if err != nil {
		return nil, err
	}
	snap, err := m.store.Load()
	if err != nil {
		return nil, &Error{Kind: KindConnectionFailure, Code: "store_unavailable", Message: "could not load connection store", HTTPStatus: http.StatusServiceUnavailable}
	}
	base, ok := findStoredProfile(snap.Config, connection)
	if !ok {
		return nil, &Error{Kind: KindConnectionNotFound, Code: "connection_not_found", Message: fmt.Sprintf("connection %q was not found", connection), HTTPStatus: http.StatusNotFound}
	}
	draft := *base
	draft.Credentials = base.Credentials
	if base.AWS != nil {
		awsCopy := *base.AWS
		draft.AWS = &awsCopy
	}
	oldWrites := existing.WritesAllowed()
	if patch.AllowWrites != nil {
		draft.AllowWrites = *patch.AllowWrites
	}
	if patch.Endpoint != nil {
		draft.Connection.Endpoint = strings.TrimSpace(*patch.Endpoint)
	}
	if patch.DeploymentType != nil {
		draft.Connection.DeploymentType = strings.TrimSpace(*patch.DeploymentType)
	}
	if patch.AuthType != nil {
		draft.Connection.AuthType = strings.TrimSpace(*patch.AuthType)
	}
	if patch.User != nil {
		draft.Connection.User = strings.TrimSpace(*patch.User)
	}
	if patch.Password != nil && *patch.Password != "" {
		draft.Credentials.Password = *patch.Password
	}
	if patch.APIKey != nil && *patch.APIKey != "" {
		draft.Credentials.APIKey = *patch.APIKey
	}
	if patch.AWSProfile != nil || patch.AWSRegion != nil {
		if draft.AWS == nil {
			draft.AWS = &config.AWSConfig{}
		}
		if patch.AWSProfile != nil {
			draft.AWS.Profile = strings.TrimSpace(*patch.AWSProfile)
		}
		if patch.AWSRegion != nil {
			draft.AWS.Region = strings.TrimSpace(*patch.AWSRegion)
		}
	}
	if patch.RequestTimeoutSeconds != nil {
		draft.Connection.RequestTimeoutSeconds = *patch.RequestTimeoutSeconds
	}
	if patch.ConnectionTimeoutSeconds != nil {
		draft.Connection.ConnectionTimeoutSeconds = *patch.ConnectionTimeoutSeconds
	}
	if patch.TLSInsecureSkipVerify != nil {
		draft.Connection.TLSInsecureSkipVerify = *patch.TLSInsecureSkipVerify
	}
	fp, err := store.Fingerprint(base)
	if err != nil {
		return nil, &Error{Kind: KindValidation, Code: "fingerprint_failed", Message: err.Error(), HTTPStatus: http.StatusInternalServerError}
	}
	baseID := base.ID
	baseName := base.Name
	saved, err := m.store.Save(store.Update{
		ExpectedRevision: snap.Revision,
		Profile:          baseName,
		BaseFingerprint:  fp,
		Base:             base,
		Draft:            &draft,
		Mutate: func(c *config.Config) error {
			for i := range c.Profiles {
				if c.Profiles[i].ID == baseID || (baseID == "" && c.Profiles[i].Name == baseName) {
					c.Profiles[i] = draft
					return nil
				}
			}
			return fmt.Errorf("connection %q was removed", baseName)
		},
	})
	if err != nil {
		return nil, &Error{Kind: KindValidation, Code: "save_failed", Message: err.Error(), HTTPStatus: http.StatusBadRequest}
	}
	updated := draft
	if p, ok := findStoredProfile(saved.Config, baseID); ok {
		updated = *p
	}
	newWrites := updated.WritesAllowed()
	m.auditConnectionUpdate(ctx, &updated, oldWrites, newWrites)
	sanitized := updated
	sanitized.Credentials.Password = ""
	sanitized.Credentials.APIKey = ""
	return &sanitized, nil
}

func (m *Manager) auditConnectionUpdate(ctx context.Context, profile *config.Profile, oldWrites, newWrites bool) {
	operation := "opensearch.connection.update"
	if oldWrites != newWrites {
		operation = "opensearch.allow_writes.update"
	}
	protocol := platform.ProtocolFromContext(ctx)
	if protocol == "" {
		protocol = "http"
	}
	meta := audit.Metadata{"old_allow_writes": oldWrites, "new_allow_writes": newWrites}
	connectionID := profile.ID
	if connectionID == "" {
		connectionID = profile.Name
	}
	input := audit.Input{
		EventType:           audit.EventTypeConfigurationChanged,
		Status:              audit.StatusSuccess,
		Protocol:            protocol,
		ConnectionID:        connectionID,
		ConnectionName:      profile.Name,
		IntegrationID:       IntegrationID,
		IntegrationCategory: string(commonmodels.CategorySearch),
		IntegrationType:     IntegrationID,
		Provider:            IntegrationID,
		OperationID:         operation,
		OperationName:       operation,
		OperationCategory:   audit.OperationCategoryConfig,
		Resource:            connectionID,
		Action:              audit.ActionManage,
		Class:               string(ClassMutation),
		Capability:          string(authorization.CapOpenSearchConnectionManage),
		AllowWrites:         newWrites,
		Metadata:            meta,
	}
	app, hasApp := platform.AppFromContext(ctx)
	actor, hasActor := platform.ActorFromContext(ctx)
	if hasApp && app != nil && hasActor && actor.Type != "" && actor.Type != platform.ActorAnonymous {
		input.ActorType = string(actor.Type)
		input.Subject = actor.Subject
		input.ClientID = actor.ClientID
		input.Username = actor.Username
		input.Roles = actor.Roles
		input.AuthMethod = actor.AuthMethod
		if reqID, ok := platform.RequestIDFromContext(ctx); ok {
			input.RequestID = &reqID
		}
	}
	ev, err := audit.BuildEvent(input)
	if err != nil {
		log.Printf("opensearch audit event build failed: %v", err)
		return
	}
	if hasApp && app != nil && hasActor && actor.Type != "" && actor.Type != platform.ActorAnonymous {
		if err := app.Persist(ctx, ev); err != nil {
			log.Printf("opensearch audit append failed: %v", err)
		}
		return
	}
	m.appendLocalAudit(ev)
}

// Capabilities returns the discovered capability registry for a connection.
func (m *Manager) Capabilities(ctx context.Context, connection string) (*Capabilities, error) {
	profile, err := m.resolveProfile(connection)
	if err != nil {
		return nil, err
	}
	if err := authorizeCapability(ctx, profile, syntheticReadOp("capabilities", authorization.CapOpenSearchConnectionView)); err != nil {
		return nil, err
	}
	return m.ensureCapabilities(ctx, profile)
}

// Audit returns recent OpenSearch audit events for a connection.
func (m *Manager) Audit(ctx context.Context, connection string, limit int) ([]audit.Event, error) {
	profile, err := m.resolveProfile(connection)
	if err != nil {
		return nil, err
	}
	if err := authorizeCapability(ctx, profile, syntheticReadOp("audit.read", authorization.CapOpenSearchAuditRead)); err != nil {
		return nil, err
	}
	if limit <= 0 || limit > 200 {
		limit = 100
	}
	connectionID := profile.ID
	if connectionID == "" {
		connectionID = profile.Name
	}
	if app, ok := platform.AppFromContext(ctx); ok && app != nil {
		page, err := app.ListAudit(ctx, platform.RequestFilter{
			ConnectionID: connectionID,
			EventTypes: []string{
				string(audit.EventOperationExecuted), string(audit.EventOperationFailed),
				string(audit.EventOperationDenied), string(audit.EventOperationRequested),
				string(audit.EventConfigurationChanged), string(audit.EventAuthorizationEvaluated),
			},
			Limit: limit,
		})
		if err != nil {
			return nil, &Error{Kind: KindOpenSearchRequest, Code: "audit_unavailable", Message: "could not load audit history", HTTPStatus: http.StatusInternalServerError}
		}
		return append([]audit.Event(nil), page.Items...), nil
	}
	if m.localAudit == nil {
		return []audit.Event{}, nil
	}
	out := make([]audit.Event, 0, limit)
	for _, rec := range m.localAudit.List() {
		if rec.ConnectionID != connectionID && rec.ConnectionName != profile.Name {
			continue
		}
		out = append(out, rec)
		if len(out) >= limit {
			break
		}
	}
	return out, nil
}

// DiscoverCapabilities implements the common discovery contract using the
// standardized capability registry and Discovery model.
func (m *Manager) DiscoverCapabilities(ctx context.Context, connection string) (capabilities.Discovery, error) {
	caps, err := m.Capabilities(ctx, connection)
	if err != nil {
		return capabilities.Discovery{}, err
	}
	return caps.ToDiscovery(), nil
}

// ToDiscovery projects provider-specific discovery details into the common
// capability discovery model.
func (c Capabilities) ToDiscovery() capabilities.Discovery {
	meta := commonmodels.Metadata{
		"distribution":    c.Distribution,
		"cluster_name":    c.ClusterName,
		"cluster_uuid":    c.ClusterUUID,
		"deployment_type": c.DeploymentType,
		"plugins":         c.Plugins,
	}
	return capabilities.Discovery{
		IntegrationID: IntegrationID,
		Version:       c.Version,
		Provider:      IntegrationID,
		Features:      c.Features,
		Metadata:      meta,
		DiscoveredAt:  c.DiscoveredAt,
	}.Normalize()
}

// UpdatePatchPublic exposes patch parsing for tests.
func ParseUpdatePatch(raw []byte) (UpdatePatch, error) { return parseUpdatePatch(raw) }

// Wait for test server readiness helper.
var _ = errors.Is
