package main

import (
	"bytes"
	"context"
	"sort"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/mdp/qrterminal/v3"
)

const (
	listW     = 26
	infoW     = 40
	nickW     = 12
	typingFor = 8 * time.Second
)

var keymap = [][2]string{
	{"j / k", "move down / up, scroll"}, {"gg / G", "top / bottom"}, {"l / Enter", "open chat"},
	{"h", "back to chat list"}, {"Space e", "show / hide chat list"}, {"Space i", "show / hide info panel"},
	{"Space t", "pick colour theme"}, {"T", "next colour theme"}, {"J / K", "next / previous chat"},
	{"i", "write a message (INSERT)"}, {"Esc", "back to NORMAL"}, {"/", "search chats"},
	{":", "command  :3  :b ana  :read  :q"}, {":colo", ":colo nord  :set nolist"},
	{"Ctrl-d / u", "scroll half page"}, {"?", "toggle this help"},
}

type tickMsg time.Time

func tick() tea.Cmd { return tea.Tick(15*time.Second, func(t time.Time) tea.Msg { return tickMsg(t) }) }

type model struct {
	wa       *WA
	cfg      *Config
	themes   map[string]Theme
	themeIDs []string

	w, h      int
	login     bool
	qr        string
	pairCode  string
	connected bool

	chats   []*Chat
	selJID  string
	openJID string
	focusOn string // "list" or "chat"
	mode    string // NORMAL INSERT COMMAND SEARCH THEME
	draft   []rune
	cmd     []rune
	filter  string
	scroll  int
	help    bool
	status  string
	leader  bool
	pendG   bool
	pick    int
	prevTh  string
	typing  map[string]time.Time
	unsent  map[string]string // drafts kept per chat while another chat is open
}

func newModel(wa *WA, cfg *Config, themes map[string]Theme, order []string, login bool) *model {
	if _, ok := themes[cfg.Theme]; !ok {
		cfg.Theme = "whatsapp"
	}
	m := &model{wa: wa, cfg: cfg, themes: themes, themeIDs: order, login: login, focusOn: "list", mode: "NORMAL",
		typing: map[string]time.Time{}, unsent: map[string]string{}, status: "? for keys"}
	if login {
		m.status = "not linked yet"
	}
	return m
}

func (m *model) Init() tea.Cmd {
	return tea.Batch(func() tea.Msg { return reloadMsg{} }, tick())
}

func (m *model) th() Theme { return m.themes[m.cfg.Theme] }

// ---------- chat bookkeeping ----------

func (m *model) visible() []*Chat {
	f := strings.ToLower(m.filter)
	var out []*Chat
	for _, c := range m.chats {
		if f == "" || strings.Contains(strings.ToLower(c.Name), f) {
			out = append(out, c)
		}
	}
	return out
}

func (m *model) chat(jid string) *Chat {
	for _, c := range m.chats {
		if c.JID == jid {
			return c
		}
	}
	return nil
}

func (m *model) indexOf(jid string) int {
	for i, c := range m.chats {
		if c.JID == jid {
			return i
		}
	}
	return -1
}

func (m *model) sortChats() {
	sort.SliceStable(m.chats, func(i, j int) bool { return m.chats[i].Last.After(m.chats[j].Last) })
}

func (m *model) selIndex(list []*Chat) int {
	for i, c := range list {
		if c.JID == m.selJID {
			return i
		}
	}
	return 0
}

func (m *model) moveSel(d int) {
	list := m.visible()
	if len(list) == 0 {
		return
	}
	i := m.selIndex(list) + d
	i = max(0, min(len(list)-1, i))
	m.selJID = list[i].JID
}

func (m *model) clearUnread(c *Chat) {
	c.Unread = 0
	if err := m.wa.st.SetUnread(c.JID, 0); err != nil {
		m.status = "unread count: " + err.Error()
	}
}

func (m *model) openChat(jid string) tea.Cmd {
	c := m.chat(jid)
	if c == nil {
		return nil
	}
	if jid != m.openJID {
		if len(m.draft) > 0 && m.openJID != "" { // keep an unsent draft with its chat
			m.unsent[m.openJID] = string(m.draft)
		}
		m.draft = []rune(m.unsent[jid])
		delete(m.unsent, jid)
	}
	m.openJID, m.selJID, m.focusOn, m.scroll, m.help = jid, jid, "chat", 0, false
	var cmds []tea.Cmd
	if c.Unread > 0 {
		var unread []Msg
		for i := len(c.Msgs) - 1; i >= 0 && len(unread) < c.Unread; i-- {
			if !c.Msgs[i].FromMe {
				unread = append(unread, c.Msgs[i])
			}
		}
		m.clearUnread(c)
		cmds = append(cmds, m.wa.MarkRead(jid, unread))
	}
	if c.Group && c.Members == nil {
		cmds = append(cmds, m.wa.Members(jid))
	}
	return tea.Batch(cmds...)
}

func (m *model) stepChat(d int) tea.Cmd {
	if len(m.chats) == 0 {
		return nil
	}
	i := m.indexOf(m.openJID)
	i = (i + d + len(m.chats)) % len(m.chats)
	return m.openChat(m.chats[i].JID)
}

func (m *model) setTheme(id string) {
	m.cfg.Theme = id
	m.saveCfg()
}

func (m *model) saveCfg() {
	if err := m.cfg.Save(); err != nil {
		m.status = "config: " + err.Error()
	}
}

func (m *model) toggleList() {
	m.cfg.ShowList = !m.cfg.ShowList
	if !m.cfg.ShowList {
		m.focusOn = "chat"
		m.status = "chat list hidden · Space e to show"
	} else {
		m.status = "chat list shown"
	}
	m.saveCfg()
}

// ---------- update ----------

func (m *model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	debugMsg(m, msg)
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.w, m.h = msg.Width, msg.Height
	case tickMsg:
		return m, tick()
	case qrMsg:
		var b bytes.Buffer
		qrterminal.GenerateHalfBlock(string(msg), qrterminal.L, &b)
		m.qr = b.String()
	case pairCodeMsg:
		m.pairCode = string(msg)
	case loggedInMsg:
		m.login = false
		m.status = "linked · waiting for history sync from the phone"
	case connMsg:
		m.connected = bool(msg)
	case statusMsg:
		m.status = string(msg)
	case reloadMsg:
		chats, err := m.wa.LoadChats()
		if err != nil {
			m.status = "load chats: " + err.Error()
			break
		}
		for _, c := range chats { // keep members we already fetched
			if old := m.chat(c.JID); old != nil {
				c.Members = old.Members
			}
		}
		m.chats = chats
		m.sortChats()
		if m.chat(m.openJID) == nil && len(m.chats) > 0 {
			m.openJID = m.chats[0].JID
		}
		if m.selJID == "" {
			m.selJID = m.openJID
		}
	case newMsg:
		return m, m.addMsg(msg.m)
	case sentMsg:
		if msg.err != nil {
			// give the text back to the chat it was meant for, so nothing is lost and
			// nothing lands in another chat's input
			reason := cleanLine(msg.err.Error())
			if msg.chat == m.openJID && len(m.draft) == 0 {
				m.draft = []rune(msg.text)
				m.mode = "NORMAL"
				m.status = "send failed: " + reason + " · i then Enter to retry"
			} else {
				m.unsent[msg.chat] = msg.text
				name := msg.chat
				if c := m.chat(msg.chat); c != nil {
					name = c.Name
				}
				m.status = "send to " + name + " failed: " + reason + " · text kept in that chat"
			}
			break
		}
		m.status = ""
		return m, m.addMsg(msg.m)
	case typingMsg:
		if msg.on {
			m.typing[msg.chat] = time.Now().Add(typingFor)
		} else {
			delete(m.typing, msg.chat)
		}
	case membersMsg:
		if c := m.chat(msg.chat); c != nil {
			c.Members = msg.members
		}
	case tea.KeyMsg:
		return m, m.key(msg)
	}
	return m, nil
}

func (m *model) addMsg(msg Msg) tea.Cmd {
	c := m.chat(msg.Chat)
	if c == nil {
		c = &Chat{JID: msg.Chat, Group: strings.HasSuffix(msg.Chat, "@g.us")}
		c.Name = m.wa.ChatName(context.Background(), msg.Chat)
		if c.Name == "" {
			c.Name = "+" + strings.SplitN(msg.Chat, "@", 2)[0]
		}
		m.chats = append(m.chats, c)
		if m.openJID == "" {
			m.openJID, m.selJID = c.JID, c.JID
		}
	}
	for i := len(c.Msgs) - 1; i >= 0 && i >= len(c.Msgs)-20; i-- {
		if c.Msgs[i].ID == msg.ID { // already shown, e.g. by a reload that raced this message
			if !msg.FromMe && c.JID == m.openJID && m.focusOn == "chat" && c.Unread > 0 {
				m.clearUnread(c)
			}
			return nil
		}
	}
	c.Msgs = append(c.Msgs, msg)
	if msg.TS.After(c.Last) {
		c.Last = msg.TS
	}
	delete(m.typing, msg.Chat)
	m.sortChats()
	if msg.FromMe {
		return nil
	}
	if c.JID == m.openJID && m.focusOn == "chat" {
		m.clearUnread(c)
		return m.wa.MarkRead(c.JID, []Msg{msg})
	}
	c.Unread++ // the event handler already stored it
	return nil
}
