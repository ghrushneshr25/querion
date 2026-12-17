package tools

import (
	"context"
	"time"
)

// callTimeout bounds one tool call from connect through row consumption. A long
// call blocks reload rather than letting two snapshots mix.
const callTimeout = 60 * time.Second

func callContext(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(ctx, callTimeout)
}
