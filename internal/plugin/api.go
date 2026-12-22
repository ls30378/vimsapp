package plugin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync/atomic"
	"time"
)

// Action is something the user did, a key or a command, that made a plugin run.
type Action struct {
	Chat string // the chat that was open
	At   time.Time
	used atomic.Bool
}

// Use reports whether the plugin may still do something in the user's name for this action:
// once, and only shortly after it. A nil Action, for events and timers, allows nothing.
func (a *Action) Use(within time.Duration) bool {
	return a != nil && time.Since(a.At) <= within && a.used.CompareAndSwap(false, true)
}

// Call is a plugin asking for something.
type Call struct {
	Plugin string
	Action *Action // nil unless the user made the plugin run
	Args   []json.RawMessage

	instance int64
}

// Func is a function plugins can ask for.
//
// Do runs on the goroutine that serves the plugin, and Stop and Close wait for it. So it must
// not call them, and whatever it waits for, also handing work to the interface, it has to give
// up when ctx is done.
type Func struct {
	Perm func(Call) (string, error) // the permission this call needs; see Need and Free
	Do   func(ctx context.Context, c Call) (any, error)
}

// Need is the Perm of a function that always needs the same permission.
func Need(perm string) func(Call) (string, error) {
	return func(Call) (string, error) { return perm, nil }
}

// Free is the Perm of a function every plugin may use.
func Free(Call) (string, error) { return "", nil }

// FnRef is a Lua function among the arguments of a call. The app keeps it as a Ref.
type FnRef struct {
	Fn int `json:"$fn"`
}

// Ref is a function of a running plugin, for Manager.Invoke. It ends with that run: after a
// restart the same number may be another function.
type Ref struct {
	Plugin   string
	instance int64
	fn       int
}

// Instance is the run the function belongs to, as in Status.
func (r Ref) Instance() int64 { return r.instance }

func (c Call) Ref(f FnRef) Ref { return Ref{Plugin: c.Plugin, instance: c.instance, fn: f.Fn} }

// Decode reads the arguments into the pointers in to. Missing ones keep their value.
func (c Call) Decode(to ...any) error {
	if len(c.Args) > len(to) {
		return fmt.Errorf("takes at most %d arguments", len(to))
	}
	for i, raw := range c.Args {
		if err := json.Unmarshal(raw, to[i]); err != nil {
			var bad *json.UnmarshalTypeError
			if errors.As(err, &bad) {
				return fmt.Errorf("argument %d can't be a %s", i+1, bad.Value)
			}
			return fmt.Errorf("argument %d: %w", i+1, err)
		}
	}
	return nil
}
