package server

import (
	"context"
	"net"
	"net/http"
	"time"

	activitylog "github.com/ghrushneshr25/querion/internal/activity"
	"github.com/ghrushneshr25/querion/internal/platform"
)

// personalActivityMiddleware records MCP requests and attaches the Personal
// activity recorder to the request context so tool calls record executions.
func (d *Daemon) personalActivityMiddleware(protocol string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if d.activity == nil {
			next.ServeHTTP(w, r)
			return
		}
		actor := platform.Actor{
			Type: platform.ActorUser, Subject: "personal", Username: "local",
			DisplayName: "Personal user", ClientID: "local",
			Roles: []string{"admin"}, Scopes: map[string]bool{"*": true}, AuthMethod: "personal",
		}
		ip, _, _ := net.SplitHostPort(r.RemoteAddr)
		meta := platform.AuthMeta{SourceIP: ip, UserAgent: r.UserAgent(), ClientID: actor.ClientID, Protocol: protocol}
		reqID, err := d.activity.StartRequest(r.Context(), protocol, r.Method+" "+r.URL.Path, r.URL.Path, meta)
		if err != nil {
			d.logError("activity", err)
			next.ServeHTTP(w, r)
			return
		}
		ctx := platform.WithActor(r.Context(), actor)
		ctx = platform.WithRequestID(ctx, reqID)
		ctx = platform.WithProtocol(ctx, protocol)
		ctx = activitylog.WithRecorder(ctx, d.activity)
		ctx, outcome := platform.WithRequestOutcome(ctx)
		r = r.WithContext(ctx)
		hw := &statusWriter{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(hw, r)
		status := "success"
		errCode, errDetails := "", ""
		if outcomeStatus, code, details := outcome.Get(); outcomeStatus != "" {
			status, errCode, errDetails = outcomeStatus, code, details
		}
		if hw.status >= 400 {
			if status == "success" || outcomeRankLower(status, "failure") {
				status = "failure"
			}
			if hw.status == http.StatusForbidden || hw.status == http.StatusUnauthorized {
				status = "denied"
			}
		}
		fctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 5*time.Second)
		defer cancel()
		if err := d.activity.FinishRequest(fctx, reqID, actor, status, hw.status, "", errCode, errDetails); err != nil {
			d.logError("activity", err)
		}
	})
}
