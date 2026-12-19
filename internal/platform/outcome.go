package platform

import (
	"context"
	"sync"
	"time"

	"github.com/google/uuid"
)

// RequestOutcome carries a tool-level result from MCP handlers back to the
// HTTP request audit middleware, where the transport status alone would record
// tool errors as successful HTTP requests.
type RequestOutcome struct {
	mu      sync.Mutex
	status  string
	code    string
	details string
}

func outcomeRank(status string) int {
	switch status {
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

func (o *RequestOutcome) Set(status, code, details string) {
	if o == nil || status == "" {
		return
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	if outcomeRank(status) >= outcomeRank(o.status) {
		o.status = status
		o.code = code
		o.details = details
	}
}

func (o *RequestOutcome) Get() (string, string, string) {
	if o == nil {
		return "", "", ""
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.status, o.code, o.details
}

type requestOutcomeKey struct{}

// WithRequestOutcome attaches a mutable outcome recorder to ctx.
func WithRequestOutcome(ctx context.Context) (context.Context, *RequestOutcome) {
	o := &RequestOutcome{}
	return context.WithValue(ctx, requestOutcomeKey{}, o), o
}

// RequestOutcomeFromContext returns the recorder attached to ctx, if any.
func RequestOutcomeFromContext(ctx context.Context) *RequestOutcome {
	o, _ := ctx.Value(requestOutcomeKey{}).(*RequestOutcome)
	return o
}

// MarkRequestOutcome records a non-success outcome on the request in ctx.
func MarkRequestOutcome(ctx context.Context, status, code, details string) {
	if o := RequestOutcomeFromContext(ctx); o != nil {
		o.Set(status, code, details)
	}
}

// FinishRequestBounded completes a request row with a short timeout derived
// from ctx, so audit persistence cannot block request teardown indefinitely.
func (a *App) FinishRequestBounded(ctx context.Context, id uuid.UUID, actor Actor, status string, httpStatus int, connectionID, errorCode, errorDetails string) error {
	fctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	return a.FinishRequest(fctx, id, actor, status, httpStatus, connectionID, errorCode, errorDetails)
}
