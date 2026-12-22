package ui

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/ls30378/vimsapp/internal/plugin"
	"github.com/ls30378/vimsapp/internal/store"
)

// What plugins do with messages: look at a draft before it is sent, read and colour the open
// chat, and send when the user acts.

const (
	sendPerm   = "messages.send"
	sendWithin = 10 * time.Second       // after the key or command: a plugin may first have to fetch something
	draftWait  = 3 * time.Second        // for all plugins together to look at a draft
	maxOut     = 1 << 16                // bytes of a text from a plugin
	maxRead    = 1 << 20                // bytes of text vimsapp.messages returns
	readTime   = 500 * time.Millisecond // before Enter sends what a plugin changed: it may be pressed twice
)

// draftAsk is a draft the user pressed Enter on, while plugins look at it. It stays in the input.
type draftAsk struct {
	chat  string
	raw   string // the draft as it was
	text  string // what would be sent
	files int
}

// draftText is a text that Enter sends without asking plugins.
type draftText struct{ chat, text string }

// draftChange is what is known of a draft that a plugin wrote some of.
type draftChange struct {
	by string
	at time.Time
}

type draftCheckedMsg struct {
	ask  *draftAsk
	text string
	by   string // the last plugin that changed it
	err  error
}

type pluginMark struct {
	color string
	ref   plugin.Ref
}

// cleanOut cleans a text from a plugin that may be sent. What the user can't see goes, as it could
// carry something hidden; only what joins the parts of an emoji stays, unlike in text.Clean.
func cleanOut(s string) (string, error) {
	if len(s) > maxOut {
		return "", errors.New("the text is too long")
	}
	tone := func(r rune) bool { return r >= 0x1f3fb && r <= 0x1f3ff }
	emoji := func(r rune) bool { return r > 0x2000 && (unicode.Is(unicode.So, r) || tone(r)) }
	rs := []rune(newlines.Replace(s))
	var out []rune
	for i, r := range rs {
		var last rune
		if len(out) > 0 {
			last = out[len(out)-1]
		}
		switch {
		case r == '\n':
		case r == '\t':
			r = ' '
		case tone(r):
			if !emoji(last) || tone(last) {
				continue
			}
		case r == 0xfe0f && emoji(last):
		case r == 0x200d && (emoji(last) || last == 0xfe0f) && i+1 < len(rs) && emoji(rs[i+1]):
		case unicode.In(r, unicode.Cc, unicode.Cf, unicode.Variation_Selector, unicode.Other_Default_Ignorable_Code_Point):
			continue
		}
		out = append(out, r)
	}
	return strings.TrimSpace(string(out)), nil
}

func chatArg(c *store.Chat) map[string]any {
	return map[string]any{"id": c.JID, "name": c.Name, "group": c.Group}
}

func msgArg(c *store.Chat, msg *store.Msg) map[string]any {
	return map[string]any{"chat": chatArg(c), "id": msg.ID, "sender": msg.SenderName, "from_me": msg.FromMe,
		"text": msg.Text, "time": msg.TS.Unix()}
}

// askPlugins lets plugins look at the draft before it is sent as text. It reports false if
// there is nothing to wait for.
func (m *model) askPlugins(typed string) (tea.Cmd, bool) {
	p, c := m.plug, m.openChatPtr()
	if p == nil || c == nil || typed == "" {
		return nil, false
	}
	if p.asking != nil && strings.HasPrefix(string(m.draft), p.asking.raw) {
		return nil, true // Enter again: it is still being looked at
	}
	p.asking = nil
	known := p.checked == draftText{c.JID, typed}
	p.checked = draftText{}
	if known {
		return nil, false
	}
	var refs []plugin.Ref
	for _, e := range p.events {
		if e.name == evDraft && p.mgr.May(e.ref, readPerm) {
			refs = append(refs, e.ref)
		}
	}
	if len(refs) == 0 {
		return nil, false
	}
	ask := &draftAsk{chat: c.JID, raw: string(m.draft), text: typed, files: len(m.files)}
	p.asking, m.status = ask, "plugins are looking at your text…"
	chat := chatArg(c)
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), draftWait)
		defer cancel()
		out := draftCheckedMsg{ask: ask, text: typed}
		for _, ref := range refs {
			if !p.mgr.May(ref, readPerm) { // it may have been turned off meanwhile
				continue
			}
			s, err := p.mgr.Ask(ctx, ref, out.text, chat)
			if err == nil && strings.TrimSpace(s) != out.text {
				s, err = cleanOut(s)
				if err == nil && s != "" && s != out.text {
					out.text, out.by = s, ref.Plugin
				}
			}
			if err != nil {
				out.err = fmt.Errorf("plugin %s %w", ref.Plugin, err)
				return out
			}
		}
		return out
	}, true
}

// draftChecked sends the draft if plugins left it as it was. What they changed goes in the input
// for the user to see: only Enter sends it, as reading is all these plugins were allowed.
func (m *model) draftChecked(msg draftCheckedMsg) tea.Cmd {
	p := m.plug
	if p.asking == nil || p.asking != msg.ask {
		return nil // too late: the user went on without it
	}
	ask := p.asking
	p.asking = nil
	since, same := strings.CutPrefix(string(m.draft), ask.raw) // since: what was typed after Enter
	switch {
	case !same || len(m.files) != ask.files:
		m.status = "not sent, because you changed it · Enter sends it"
	case msg.err != nil:
		p.checked = draftText{ask.chat, ask.text}
		m.status = "not sent: " + brief(msg.err.Error(), 100) + " · Enter sends your text as it is"
	case msg.text != ask.text:
		draft, before, marked := string(m.draft), p.changed[ask.chat], m.changedBy() != ""
		p.changed[ask.chat] = draftChange{msg.by, time.Now()}
		m.setDraft(msg.text + since)
		if !m.changeFits() { // the user couldn't check it, so it's not worth losing their own text
			m.setDraft(draft)
			if p.changed[ask.chat] = before; !marked {
				delete(p.changed, ask.chat)
			}
			p.checked = draftText{ask.chat, ask.text}
			m.status = "not sent: what the plugin " + msg.by + " made of it doesn't fit here · Enter sends your text as it is"
			return nil
		}
		p.checked = draftText{ask.chat, msg.text}
		m.status = "changed by the plugin " + msg.by + " · Enter sends it"
	default:
		status := m.status
		cmd := m.sendDraft(ask.text)
		if strings.HasPrefix(status, "send to ") { // word of a failure in another chat, since Enter
			m.status = status
		}
		m.setDraft(since)
		return cmd
	}
	return nil
}

// setDraft replaces the draft. Emoji suggestions were for the old one.
func (m *model) setDraft(s string) {
	m.draft = []rune(s)
	m.emoMatches, m.emoSel, m.emoQuery, m.emoClosed = nil, 0, "", -1
}

// draftEdited is called after each key. An edit of the text that plugins are looking at means it
// must not be sent any more; typing on after it is fine.
func (m *model) draftEdited() {
	p := m.plug
	if p == nil {
		return
	}
	if a := p.asking; a != nil && (!strings.HasPrefix(string(m.draft), a.raw) || len(m.files) != a.files) {
		p.asking = nil
		m.status = "not sent, because you changed it · Enter sends it"
	}
	if p.checked.chat == m.openJID && p.checked.text != strings.TrimSpace(string(m.draft)) {
		p.checked = draftText{}
	}
	if len(m.draft) == 0 {
		delete(p.changed, m.openJID)
	}
}

// changedBy is the plugin that wrote some of the draft in the input, or "".
func (m *model) changedBy() string {
	if m.plug == nil {
		return ""
	}
	return m.plug.changed[m.openJID].by
}

// seen reports whether the user could read all that a plugin made of the draft. If not, it says
// why Enter does nothing.
func (m *model) seen() bool {
	if m.changedBy() == "" {
		return true
	}
	if !m.changeFits() {
		m.status = "not sent: a plugin changed it and it doesn't fit here · make the window larger, or Ctrl-u"
		return false
	}
	c := m.plug.changed[m.openJID]
	if time.Since(c.at) >= readTime {
		return true
	}
	c.at = time.Now() // Enter was for the text before; it may be held down
	m.plug.changed[m.openJID] = c
	return false
}

// changeFits reports whether all of a draft that a plugin changed is on screen.
func (m *model) changeFits() bool { return m.boxed() && len(m.draftRows()) <= m.inputLimit() }

// leaveChat is called before another chat opens. A draft plugins are looking at stays behind.
func (m *model) leaveChat() {
	p := m.plug
	if p == nil {
		return
	}
	p.markChat, p.marks = "", nil
	if p.asking != nil {
		p.asking = nil
		m.status = "not sent: you left the chat while plugins looked at your text · it is kept there"
	}
}

// pluginSend is vimsapp.send(text). It goes to the chat that was open when the user pressed the
// key or ran the command, once for each.
func (m *model) pluginSend(c plugin.Call) error {
	var s string
	if err := c.Decode(&s); err != nil {
		return err
	}
	s, err := cleanOut(s)
	switch {
	case err != nil:
		return err
	case s == "":
		return errors.New("needs a text")
	case c.Action != nil && c.Action.Chat == "":
		return errors.New("no chat is open")
	case !c.Action.Use(sendWithin):
		return fmt.Errorf("works once for each key or command of the plugin, within %s of it, and not from events or timers", sendWithin)
	}
	m.status = "sending for the plugin " + c.Plugin + "…"
	m.plug.next = m.sendText(c.Action.Chat, s)
	return nil
}

// pluginMessages is vimsapp.messages(): the open chat, oldest first, as much as fits.
func (m *model) pluginMessages(c plugin.Call) (any, error) {
	if err := c.Decode(); err != nil {
		return nil, err
	}
	out := []map[string]any{}
	chat := m.openChatPtr()
	if chat == nil {
		return out, nil
	}
	first, size := len(chat.Msgs), 0
	for first > 0 && len(chat.Msgs)-first < 1000 {
		if size += len(chat.Msgs[first-1].Text) + 200; size > maxRead {
			break
		}
		first--
	}
	for i := range chat.Msgs[first:] {
		out = append(out, msgArg(chat, &chat.Msgs[first+i]))
	}
	return out, nil
}

// markColors are the theme's colours a highlight can have. Any other could hide a message.
var markColors = []string{"active", "me", "unread", "warn", "search", "dim"}

// highlight is vimsapp.highlight(message, colour), and without a colour the end of it. Highlights
// last while the chat is open; for another chat it does nothing, as the user may just have left.
func (m *model) highlight(c plugin.Call) error {
	var msg struct {
		ID   string `json:"id"`
		Chat struct {
			ID string `json:"id"`
		} `json:"chat"`
	}
	var color string
	if err := c.Decode(&msg, &color); err != nil {
		return err
	}
	if msg.ID == "" || msg.Chat.ID == "" || (color != "" && !slices.Contains(markColors, color)) {
		return errors.New("needs a message and one of the colours " + strings.Join(markColors, ", "))
	}
	p := m.plug
	chat := m.openChatPtr()
	if chat == nil || chat.JID != msg.Chat.ID || !slices.ContainsFunc(chat.Msgs, func(o store.Msg) bool { return o.ID == msg.ID }) {
		return nil
	}
	if p.markChat != m.openJID {
		p.markChat, p.marks = m.openJID, map[string]pluginMark{}
	}
	if color != "" {
		p.marks[msg.ID] = pluginMark{color, c.Ref(plugin.FnRef{})}
	} else if p.marks[msg.ID].ref.Plugin == c.Plugin {
		delete(p.marks, msg.ID)
	}
	return nil
}

// textColor is the colour of a message's text.
func (m *model) textColor(msg store.Msg) string {
	t := m.th()
	if m.plug == nil || m.plug.markChat != msg.Chat {
		return t.Fg
	}
	switch m.plug.marks[msg.ID].color {
	case "active":
		return t.Active
	case "me":
		return t.Me
	case "unread":
		return t.Unread
	case "warn":
		return t.Warn
	case "search":
		return t.Search
	case "dim":
		return t.Dim
	}
	return t.Fg
}
