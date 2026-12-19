package server

import (
	"context"
	"crypto/subtle"
	"encoding/base64"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/ghrushneshr25/querion/internal/platform"
	"github.com/modelcontextprotocol/go-sdk/auth"
)

func (d *Daemon) platformWorker() {
	defer d.workerWG.Done()
	if d.platform == nil {
		return
	}
	interval := d.platform.Cfg.RetentionInterval
	if interval <= 0 {
		interval = 6 * time.Hour
	}
	first := time.NewTimer(time.Minute)
	defer first.Stop()
	select {
	case <-d.workerCtx.Done():
		return
	case <-first.C:
	}
	run := func() {
		ctx, cancel := context.WithTimeout(d.workerCtx, 10*time.Minute)
		defer cancel()
		if _, err := d.platform.RunRetention(ctx); err != nil && ctx.Err() == nil {
			d.logError("retention", err)
		}
	}
	run()
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-d.workerCtx.Done():
			return
		case <-ticker.C:
			run()
		}
	}
}

func (d *Daemon) protect(v auth.TokenVerifier, h http.Handler) http.Handler {
	if d.platform != nil {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if !d.hostOK(r) {
				writeError(w, http.StatusForbidden, "host", "forbidden host")
				return
			}
			if r.URL.Query().Get("token") != "" || r.URL.Query().Get("access_token") != "" {
				writeError(w, http.StatusUnauthorized, "auth", "tokens must not be sent in the query string")
				return
			}
			isMCP := r.URL.Path == "/mcp"
			protocol := "mcp"
			if !isMCP {
				protocol = "http"
			}
			ah := r.Header.Get("Authorization")
			lowerAH := strings.ToLower(ah)
			var actor platform.Actor
			var err error
			switch {
			case strings.HasPrefix(lowerAH, "basic "):
				if !isMCP {
					w.Header().Set("WWW-Authenticate", `Bearer realm="querion"`)
					writeError(w, http.StatusUnauthorized, "unauthorized", "control endpoints require the daemon admin token")
					return
				}
				decoded, decErr := base64.StdEncoding.DecodeString(strings.TrimSpace(ah[len("Basic "):]))
				if decErr != nil {
					writeError(w, http.StatusUnauthorized, "unauthorized", "invalid authorization header")
					return
				}
				parts := strings.SplitN(string(decoded), ":", 2)
				if len(parts) != 2 {
					writeError(w, http.StatusUnauthorized, "unauthorized", "invalid client credentials")
					return
				}
				actor, err = d.platform.AuthenticateMCPCredential(r.Context(), parts[0], parts[1])
			case strings.HasPrefix(lowerAH, "bearer "):
				raw := strings.TrimSpace(ah[len("Bearer "):])
				if raw == "" {
					w.Header().Set("WWW-Authenticate", `Bearer realm="querion"`)
					writeError(w, http.StatusUnauthorized, "unauthorized", "client credentials required")
					return
				}
				d.mu.RLock()
				adminToken := d.tokens.Admin
				d.mu.RUnlock()
				if subtle.ConstantTimeCompare([]byte(raw), []byte(adminToken)) == 1 {
					if isMCP {
						w.Header().Set("WWW-Authenticate", `Bearer realm="querion"`)
						writeError(w, http.StatusUnauthorized, "unauthorized", "internal admin token is not accepted for MCP")
						return
					}
					actor = platform.Actor{Type: platform.ActorServiceAccount, Subject: "internal-control", ClientID: "querion-daemon", DisplayName: "Internal control", Roles: []string{"admin"}, Scopes: map[string]bool{"*": true}, AuthMethod: "internal"}
				} else if isMCP {
					actor, err = d.platform.AuthenticateBearer(r.Context(), raw)
				} else {
					w.Header().Set("WWW-Authenticate", `Bearer realm="querion"`)
					writeError(w, http.StatusUnauthorized, "unauthorized", "control endpoints require the daemon admin token")
					return
				}
			default:
				w.Header().Set("WWW-Authenticate", `Bearer realm="querion"`)
				if isMCP {
					writeError(w, http.StatusUnauthorized, "unauthorized", "client credentials required")
				} else {
					writeError(w, http.StatusUnauthorized, "unauthorized", "control endpoints require the daemon admin token")
				}
				return
			}
			if err != nil {
				w.Header().Set("WWW-Authenticate", `Bearer realm="querion"`)
				_ = d.platform.AppendAudit(r.Context(), platform.AuditEvent{EventType: "auth", Operation: protocol + ".authenticate", Status: "failure", Protocol: protocol, ActorType: "service_account", Subject: "anonymous", ClientID: "anonymous"})
				writeError(w, http.StatusUnauthorized, "unauthorized", "invalid client credentials")
				return
			}
			ip, _, _ := net.SplitHostPort(r.RemoteAddr)
			meta := platform.AuthMeta{SourceIP: ip, UserAgent: r.UserAgent()}
			reqID, err := d.platform.StartRequest(r.Context(), protocol, r.Method+" "+r.URL.Path, r.URL.Path, meta)
			if err != nil {
				writeError(w, http.StatusServiceUnavailable, "audit_unavailable", "activity persistence unavailable")
				return
			}
			ctx := d.platform.EnrichContext(r.Context(), actor, reqID)
			ctx = platform.WithRequestID(ctx, reqID)
			ctx = platform.WithProtocol(ctx, protocol)
			ctx, outcome := platform.WithRequestOutcome(ctx)
			r = r.WithContext(ctx)
			hw := &statusWriter{ResponseWriter: w, status: http.StatusOK}
			defer func() {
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
				if err := d.platform.FinishRequestBounded(ctx, reqID, actor, status, hw.status, "", errCode, errDetails); err != nil {
					d.logError("activity", err)
				}
			}()
			h.ServeHTTP(hw, r)
		})
	}
	inner := auth.RequireBearerToken(v, &auth.RequireBearerTokenOptions{AllowMissingExpiration: true})(h)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !d.hostOK(r) {
			writeError(w, http.StatusForbidden, "host", "forbidden host")
			return
		}
		if r.URL.Query().Get("token") != "" || r.URL.Query().Get("access_token") != "" {
			writeError(w, http.StatusUnauthorized, "auth", "tokens must not be sent in the query string")
			return
		}
		inner.ServeHTTP(&challengeWriter{ResponseWriter: w}, r)
	})
}

func (w *statusWriter) WriteHeader(code int) {
	w.status = code
	w.ResponseWriter.WriteHeader(code)
}

func (w *statusWriter) Flush() {
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (w *statusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (w *challengeWriter) WriteHeader(code int) {
	if code == http.StatusUnauthorized {
		w.Header().Set("WWW-Authenticate", "Bearer")
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *challengeWriter) Flush() {
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (w *challengeWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func outcomeRankLower(current, minimum string) bool {
	rank := func(s string) int {
		switch s {
		case "denied":
			return 4
		case "timeout", "cancelled", "failure":
			return 3
		case "success":
			return 1
		default:
			return 0
		}
	}
	return rank(current) < rank(minimum)
}
