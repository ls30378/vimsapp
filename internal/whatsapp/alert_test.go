package whatsapp

import (
	"testing"
	"time"

	"github.com/ls30378/vimsapp/internal/store"
	"go.mau.fi/whatsmeow/types"
)

func TestMutedAndArchivedChatsAreQuiet(t *testing.T) {
	now := time.Now()
	for name, c := range map[string]struct {
		s    types.LocalChatSettings
		want bool
	}{
		"no settings":  {types.LocalChatSettings{}, false},
		"muted":        {types.LocalChatSettings{MutedUntil: now.Add(time.Hour)}, true},
		"mute expired": {types.LocalChatSettings{MutedUntil: now.Add(-time.Hour)}, false},
		"archived":     {types.LocalChatSettings{Archived: true}, true},
	} {
		if got := quiet(c.s, now); got != c.want {
			t.Errorf("%s: quiet = %v, want %v", name, got, c.want)
		}
	}
}

func TestOldAndOwnMessagesDontNotify(t *testing.T) {
	now := time.Now()
	for name, c := range map[string]struct {
		m    store.Msg
		want bool
	}{
		"new":                {store.Msg{TS: now.Add(-time.Second)}, true},
		"from a clock ahead": {store.Msg{TS: now.Add(time.Minute)}, true},
		"just under the age": {store.Msg{TS: now.Add(time.Second - alertFor)}, true},
		"missed while away":  {store.Msg{TS: now.Add(-alertFor)}, false},
		"mine":               {store.Msg{TS: now, FromMe: true}, false},
	} {
		if got := justCame(c.m, now); got != c.want {
			t.Errorf("%s: %v, want %v", name, got, c.want)
		}
	}
}
