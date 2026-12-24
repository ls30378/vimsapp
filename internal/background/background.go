// Package background is what vimsapp does without a screen: it shows notifications for new
// messages. The WhatsApp client itself saves them and counts them as unread.
package background

import (
	"cmp"
	"context"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/ls30378/vimsapp/internal/notify"
	"github.com/ls30378/vimsapp/internal/store"
	"github.com/ls30378/vimsapp/internal/text"
	"github.com/ls30378/vimsapp/internal/whatsapp"
	waLog "go.mau.fi/whatsmeow/util/log"
)

// maxWaiting is how many notifications may wait for a slow notification service.
const maxWaiting = 50

// Receiver takes the client's events in place of the interface.
type Receiver struct {
	notify bool
	dir    string                   // the data folder, where it notes that a new message came, or ""
	name   func(chat string) string // a chat's display name, or "" if it isn't known
	log    waLog.Logger
	show   func(title, body string) error
	queue  chan store.Msg
	warned bool // a failed notification was already logged; only Run uses it
}

// New returns a receiver. notifications is the user's setting. In the data folder dir it notes
// when a new message came, for status bars.
func New(notifications bool, dir string, name func(chat string) string, log waLog.Logger) *Receiver {
	return &Receiver{notify: notifications, dir: dir, name: name, log: log, show: notify.Show, queue: make(chan store.Msg, maxWaiting)}
}

// Send takes an event, as the client's sender. It never waits: the client can't receive the next
// message until it returns.
func (r *Receiver) Send(msg tea.Msg) {
	m, ok := msg.(whatsapp.NewMsg)
	if !ok || !m.Alert || !r.notify {
		return
	}
	select {
	case r.queue <- m.M:
	default:
		r.log.Warnf("notification left out: %d are still waiting", maxWaiting)
	}
}

// Run shows the notifications, one after the other, until ctx ends. Those still waiting then are
// left out, so that whoever waits for Run waits for one at most.
func (r *Receiver) Run(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case m := <-r.queue:
			if ctx.Err() != nil { // select picks at random when both are ready
				return
			}
			r.alert(m)
		}
	}
}

// Flush shows what is still waiting, until ctx ends. Run must have ended.
func (r *Receiver) Flush(ctx context.Context) {
	for ctx.Err() == nil {
		select {
		case m := <-r.queue:
			r.alert(m)
		default:
			return
		}
	}
}

// Say shows a notification of vimsapp's own, if the user wants notifications.
func (r *Receiver) Say(title, body string) {
	if !r.notify {
		return
	}
	if err := r.show(title, body); err != nil {
		r.log.Warnf("notifications: %s", text.CleanLine(err.Error()))
	}
}

func (r *Receiver) alert(m store.Msg) {
	number, server, _ := strings.Cut(m.Chat, "@")
	name := r.name(m.Chat)
	if name == "" {
		name = "+" + number
	}
	var err error
	if r.dir != "" {
		err = notify.Mark(r.dir) // first: showing may take seconds
	}
	err = cmp.Or(r.show(notify.Message(name, server == "g.us", m.SenderName, m.Text)), err)
	if err != nil && !r.warned { // it would fail the same way for every message
		r.warned = true
		r.log.Warnf("notifications: %s", text.CleanLine(err.Error()))
	}
}
