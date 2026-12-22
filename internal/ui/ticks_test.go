package ui

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ls30378/vimsapp/internal/store"
	"github.com/ls30378/vimsapp/internal/whatsapp"
)

func TestTicksFollowReceipts(t *testing.T) {
	m := testModel(t)
	line := func() string {
		for _, l := range logOf(m) {
			if strings.HasSuffix(l, "on my way") {
				return strings.TrimSuffix(l, " │ on my way")
			}
		}
		return "no message"
	}
	msg := store.Msg{Chat: ana, ID: "1", FromMe: true, SenderName: "you", TS: time.Date(2026, 12, 18, 12, 0, 0, 0, time.Local), Text: "on my way", Status: store.Sent}
	m.Update(whatsapp.SentMsg{M: msg})
	if got := line(); got != "12:00 ✓ you" {
		t.Fatalf("sent: %q", got)
	}
	for _, c := range []struct {
		status store.Status
		want   string
	}{{store.Delivered, "12:00 ✓✓ you"}, {store.Read, "12:00 ✓✓ you"}, {store.Delivered, "12:00 ✓✓ you"}} {
		m.Update(whatsapp.ReceiptMsg{Chat: ana, IDs: []string{"0", "1"}, Status: c.status})
		if got := line(); got != c.want {
			t.Fatalf("status %d: %q", c.status, got)
		}
	}
	last := m.chats[slices.IndexFunc(m.chats, func(c *store.Chat) bool { return c.JID == ana })].Msgs
	if got := last[len(last)-1].Status; got != store.Read {
		t.Fatalf("a late delivery receipt took read back to %d", got)
	}
}

func TestAReceiptBeforeTheMessageIsShownCounts(t *testing.T) {
	m := testModel(t)
	msg := store.Msg{Chat: ana, ID: "1", FromMe: true, TS: time.Now(), Text: "hi", Status: store.Sent}
	if _, err := m.st.SaveMsgs([]store.Msg{msg}); err != nil {
		t.Fatal(err)
	}
	if _, err := m.st.SetStatus(ana, []string{"1"}, store.Read); err != nil {
		t.Fatal(err)
	}
	m.Update(whatsapp.ReceiptMsg{Chat: ana, IDs: []string{"1"}, Status: store.Read}) // nothing to mark yet
	m.Update(whatsapp.SentMsg{M: msg})
	msgs := m.chat(ana).Msgs
	if got := msgs[len(msgs)-1].Status; got != store.Read {
		t.Fatalf("status %d", got)
	}
}

func TestOnlyMyMessagesHaveTicks(t *testing.T) {
	m := testModel(t)
	m.Update(whatsapp.ReceiptMsg{Chat: ana, IDs: []string{m.chats[0].Msgs[0].ID, "unknown"}, Status: store.Read})
	m.Update(whatsapp.ReceiptMsg{Chat: "nobody", IDs: []string{"1"}, Status: store.Read})
	if s := screen(m); strings.Contains(s, "✓") {
		t.Fatalf("no ticks expected:\n%s", s)
	}
}
