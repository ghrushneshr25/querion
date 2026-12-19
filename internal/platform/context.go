package platform

import (
	"context"

	"github.com/google/uuid"
)

type ctxKey int

const (
	ctxActor ctxKey = iota + 1
	ctxApp
	ctxRequestID
	ctxProtocol
)

func WithActor(ctx context.Context, actor Actor) context.Context {
	return context.WithValue(ctx, ctxActor, actor)
}

func ActorFromContext(ctx context.Context) (Actor, bool) {
	a, ok := ctx.Value(ctxActor).(Actor)
	return a, ok
}

func WithApp(ctx context.Context, app *App) context.Context {
	return context.WithValue(ctx, ctxApp, app)
}

func AppFromContext(ctx context.Context) (*App, bool) {
	a, ok := ctx.Value(ctxApp).(*App)
	return a, ok
}

func WithRequestID(ctx context.Context, id uuid.UUID) context.Context {
	return context.WithValue(ctx, ctxRequestID, id)
}

func RequestIDFromContext(ctx context.Context) (uuid.UUID, bool) {
	id, ok := ctx.Value(ctxRequestID).(uuid.UUID)
	return id, ok && id != uuid.Nil
}

// WithProtocol attaches the request protocol ("mcp", "http", ...) to ctx.
func WithProtocol(ctx context.Context, protocol string) context.Context {
	return context.WithValue(ctx, ctxProtocol, protocol)
}

// ProtocolFromContext returns the request protocol attached to ctx.
func ProtocolFromContext(ctx context.Context) string {
	p, _ := ctx.Value(ctxProtocol).(string)
	return p
}

// EnrichContext attaches the platform app, authenticated actor, and request id.
func (a *App) EnrichContext(ctx context.Context, actor Actor, requestID uuid.UUID) context.Context {
	ctx = WithApp(ctx, a)
	ctx = WithActor(ctx, actor)
	if requestID != uuid.Nil {
		ctx = WithRequestID(ctx, requestID)
	}
	return ctx
}
