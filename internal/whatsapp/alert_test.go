package whatsapp

import (
	"testing"
	"time"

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
