package tools

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/ghrushneshr25/querion/internal/activity"
	apperrors "github.com/ghrushneshr25/querion/internal/common/errors"
	"github.com/ghrushneshr25/querion/internal/config"
	"github.com/ghrushneshr25/querion/internal/db"
	"github.com/ghrushneshr25/querion/internal/platform"
	"github.com/google/uuid"
)

type platformExec struct {
	app     *platform.App
	rec     activity.Recorder
	actor   platform.Actor
	execID  uuid.UUID
	started bool
}

func platformFromContext(ctx context.Context) (*platform.App, platform.Actor, bool) {
	app, ok := platform.AppFromContext(ctx)
	if !ok || app == nil {
		return nil, platform.Actor{}, false
	}
	actor, ok := platform.ActorFromContext(ctx)
	if !ok || actor.Type == platform.ActorAnonymous {
		return nil, platform.Actor{}, false
	}
	return app, actor, true
}

func mustQuote(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

func profileConnectionID(p *config.Profile) string {
	if p == nil {
		return ""
	}
	if p.ID != "" {
		return p.ID
	}
	return p.Name
}

func actorProfileNameFilter(ctx context.Context, profiles []config.Profile) func([]string) []string {
	app, actor, ok := platformFromContext(ctx)
	if !ok {
		return nil
	}
	idByName := make(map[string]string, len(profiles))
	for _, p := range profiles {
		idByName[p.Name] = p.ID
	}
	return func(names []string) []string {
		accessible, err := app.AccessibleConnectionIDs(ctx, actor)
		if err != nil {
			return nil
		}
		if accessible == nil {
			return names
		}
		allowed := make(map[string]bool, len(accessible))
		for _, id := range accessible {
			allowed[id] = true
		}
		out := make([]string, 0, len(names))
		for _, name := range names {
			if allowed[idByName[name]] {
				out = append(out, name)
			}
		}
		return out
	}
}

func unknownProfileMessage(names []string) string {
	if len(names) == 0 {
		return "profile not configured; no profiles are configured"
	}
	return "profile not configured; available profiles: " + strings.Join(names, ", ")
}

// prepareToolProfile resolves a profile name (including single-profile
// omission) without connecting and limits unknown-profile messages to names
// the current platform actor can access.
func prepareToolProfile(ctx context.Context, manager *db.Manager, requested string) (context.Context, *config.Profile, error) {
	profiles := manager.Profiles()
	var chosen *config.Profile
	if requested != "" {
		for i := range profiles {
			if profiles[i].Name == requested {
				cp := profiles[i]
				chosen = &cp
				break
			}
		}
	} else if len(profiles) == 1 {
		cp := profiles[0]
		chosen = &cp
	}
	filter := actorProfileNameFilter(ctx, profiles)
	if filter != nil {
		ctx = db.WithUnknownProfileFilter(ctx, filter)
	}
	if chosen == nil {
		names := make([]string, 0, len(profiles))
		for _, p := range profiles {
			names = append(names, p.Name)
		}
		if filter != nil {
			names = filter(names)
		}
		return ctx, nil, apperrors.New(apperrors.KindUnknownProfile, requested, unknownProfileMessage(names))
	}
	return ctx, chosen, nil
}

// authorizeAndStart enforces scope + connection ACL and inserts a running
// execution record before target DB access. It returns (nil, nil) when no
// platform context is present (legacy/test mode).
func authorizeAndStart(ctx context.Context, connectionID, connectionName, database, opType, sql string, capability platform.Capability, allowWrites bool) (*platformExec, error) {
	app, actor, ok := platformFromContext(ctx)
	if !ok {
		rec, hasRec := activity.FromContext(ctx)
		if !hasRec {
			return nil, nil
		}
		personalActor, hasActor := platform.ActorFromContext(ctx)
		if !hasActor || personalActor.Type == "" || personalActor.Type == platform.ActorAnonymous {
			personalActor = platform.Actor{
				Type: platform.ActorUser, Subject: "personal", Username: "local",
				DisplayName: "Personal user", ClientID: "local",
				Roles: []string{"admin"}, Scopes: map[string]bool{"*": true}, AuthMethod: "personal",
			}
		}
		actor = personalActor
		pe := &platformExec{rec: rec, actor: actor}
		reqID, hasReq := platform.RequestIDFromContext(ctx)
		if !hasReq {
			reqID = uuid.New()
		}
		protocol := platform.ProtocolFromContext(ctx)
		if protocol == "" {
			protocol = "mcp"
		}
		id, err := rec.StartExecution(ctx, actor, reqID, protocol, connectionID, connectionName, database, opType, sql)
		if err != nil {
			platform.MarkRequestOutcome(ctx, "failure", "audit_unavailable", err.Error())
			return pe, apperrors.New(apperrors.KindDatabase, connectionName, "audit persistence unavailable: "+err.Error())
		}
		pe.execID = id
		pe.started = true
		return pe, nil
	}
	pe := &platformExec{app: app, rec: app, actor: actor}
	reqID, hasReq := platform.RequestIDFromContext(ctx)
	if err := app.AuthorizeConnection(ctx, actor, capability, connectionID, allowWrites); err != nil {
		platform.MarkRequestOutcome(ctx, "denied", "forbidden", err.Error())
		if hasReq {
			_, _ = app.RecordDeniedExecution(ctx, actor, reqID, "mcp", connectionID, connectionName, opType, sql, "forbidden", err.Error())
		}
		_ = app.AppendAudit(ctx, platform.AuditEvent{EventType: "authorization", Operation: opType, Status: "denied", Protocol: "mcp",
			ActorType: string(actor.Type), Subject: actor.Subject, ClientID: actor.ClientID, ConnectionID: connectionID,
			Metadata: json.RawMessage(`{"error":` + mustQuote(err.Error()) + `}`)})
		if errors.Is(err, platform.ErrPolicy) {
			return pe, apperrors.New(apperrors.KindPolicy, connectionName, err.Error())
		}
		return pe, apperrors.New(apperrors.KindPolicy, connectionName, "access denied: "+err.Error())
	}
	if !hasReq {
		return pe, nil
	}
	id, err := app.StartExecution(ctx, actor, reqID, "mcp", connectionID, connectionName, database, opType, sql)
	if err != nil {
		platform.MarkRequestOutcome(ctx, "failure", "audit_unavailable", err.Error())
		return pe, apperrors.New(apperrors.KindDatabase, connectionName, "audit persistence unavailable: "+err.Error())
	}
	pe.execID = id
	pe.started = true
	return pe, nil
}

func recordPolicyDenied(ctx context.Context, pe *platformExec, connectionID, connectionName, opType, sql string, err error) {
	if pe == nil || pe.rec == nil {
		return
	}
	platform.MarkRequestOutcome(ctx, "denied", "policy_denied", err.Error())
	if pe.started {
		pe.finish(ctx, "denied", nil, nil, "policy_denied", err.Error())
	} else if reqID, hasReq := platform.RequestIDFromContext(ctx); hasReq {
		_, _ = pe.rec.RecordDeniedExecution(ctx, pe.actor, reqID, "mcp", connectionID, connectionName, opType, sql, "policy", err.Error())
	}
	_ = pe.rec.AppendAudit(ctx, platform.AuditEvent{EventType: "authorization", Operation: opType, Status: "denied", Protocol: "mcp",
		ActorType: string(pe.actor.Type), Subject: pe.actor.Subject, ClientID: pe.actor.ClientID, ConnectionID: connectionID,
		Metadata: json.RawMessage(`{"error":` + mustQuote(err.Error()) + `}`)})
}

func execFailureStatus(ctx context.Context) string {
	switch ctx.Err() {
	case context.DeadlineExceeded:
		return "timeout"
	case context.Canceled:
		return "cancelled"
	default:
		return "failure"
	}
}

func (pe *platformExec) finish(ctx context.Context, status string, rows *int64, affected *int64, errorCode, errorDetails string) {
	if pe == nil || pe.rec == nil || !pe.started || pe.execID == uuid.Nil {
		return
	}
	fctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	_ = pe.rec.FinishExecution(fctx, pe.execID, platform.ExecutionFinish{
		Status: status, RowsReturned: rows, RowsAffected: affected,
		ErrorCode: errorCode, ErrorDetails: errorDetails,
		TimedOut: status == "timeout", Cancelled: status == "cancelled",
	})
}

// AuthorizeListProfiles checks the caller's connection.read scope and returns
// the connection IDs visible to it. A nil slice means all connections (admin
// or non-platform mode).
func AuthorizeListProfiles(ctx context.Context) (*platform.App, platform.Actor, []string, error) {
	app, actor, ok := platformFromContext(ctx)
	if !ok {
		return nil, platform.Actor{}, nil, nil
	}
	if err := app.Authz.Authorize(actor, platform.CapConnectionRead, platform.Resource{}); err != nil {
		_ = app.AppendAudit(ctx, platform.AuditEvent{EventType: "authorization", Operation: "list_profiles", Status: "denied", Protocol: "mcp",
			ActorType: string(actor.Type), Subject: actor.Subject, ClientID: actor.ClientID})
		return app, actor, nil, apperrors.New(apperrors.KindPolicy, "", "access denied: "+err.Error())
	}
	accessible, err := app.AccessibleConnectionIDs(ctx, actor)
	if err != nil {
		return app, actor, nil, err
	}
	return app, actor, accessible, nil
}
