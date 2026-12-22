package whatsapp

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"go.mau.fi/whatsmeow"
)

func TestMaybeSent(t *testing.T) {
	const took = time.Millisecond
	for name, c := range map[string]struct {
		send, resp time.Duration
		err        error
		want       bool
	}{
		"no answer in time":              {took, 0, context.DeadlineExceeded, true},
		"no answer, the library's limit": {took, 0, whatsmeow.ErrMessageTimedOut, true},
		"time ran out while writing":     {took, 0, fmt.Errorf("failed to send message node: %w", context.DeadlineExceeded), true},
		"connection lost while waiting":  {took, took, &whatsmeow.DisconnectedError{Action: "message send"}, true},
		"not back online for the retry":  {took, took, whatsmeow.ErrNotConnected, true},
		"time ran out before sending":    {0, 0, context.DeadlineExceeded, false},
		"offline":                        {took, 0, fmt.Errorf("failed to send message node: %w", whatsmeow.ErrNotConnected), false},
		"refused":                        {took, took, fmt.Errorf("%w 479", whatsmeow.ErrServerReturnedError), false},
		"logged out":                     {0, 0, whatsmeow.ErrNotLoggedIn, false},
	} {
		var resp whatsmeow.SendResponse
		resp.DebugTimings.Send, resp.DebugTimings.Resp = c.send, c.resp
		if got := maybeSent(resp, c.err); got != c.want {
			t.Errorf("%s: %v", name, got)
		}
	}
	var maybe *MaybeSentError
	if err := short(&MaybeSentError{context.DeadlineExceeded}); !errors.As(err, &maybe) || !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("the kind of error is lost: %v", err)
	}
}
