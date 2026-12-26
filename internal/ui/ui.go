// Package ui is the terminal interface: a Bubble Tea model with vim-style modes, an
// IRC-style three-column layout, themes and an emoji picker.
package ui

import (
	"bytes"
	"context"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/ls30378/vimsapp/internal/attach"
	"github.com/ls30378/vimsapp/internal/clipboard"
	"github.com/ls30378/vimsapp/internal/notify"
	"github.com/ls30378/vimsapp/internal/store"
	"github.com/ls30378/vimsapp/internal/text"
	"github.com/ls30378/vimsapp/internal/theme"
	"github.com/ls30378/vimsapp/internal/whatsapp"
	"github.com/mdp/qrterminal/v3"
)

// Backend is what the UI needs from WhatsApp. Commands it returns run outside the UI
// goroutine and report back with the message types of package whatsapp.
type Backend interface {
	LoadChats() ([]*store.Chat, error)
	ChatName(ctx context.Context, jid string) string
	Send(chat, typed string) tea.Cmd
	SendFile(chat, path, caption string) tea.Cmd
	MarkRead(chat string, msgs []store.Msg) tea.Cmd
	Members(chat string) tea.Cmd
	RequestHistory(chat string, oldest store.Msg) tea.Cmd
}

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
	{"i", "write a message (INSERT)"}, {"Ctrl-v", "attach the copied picture"}, {"Alt-Enter", "new line (or Ctrl-j)"}, {":smi", "emoji while writing: Tab, Enter"}, {":history", "older messages (or k at the top)"}, {"Esc", "back to NORMAL"}, {"/", "search chats"},
	{":", "all commands, type to search"}, {":3", "open chat 3"}, {"Space p", "keys from plugins"}, {":plugin", "plugins"},
	{"Ctrl-d / u", "scroll half page"}, {"?", "toggle this help"},
}

type tickMsg time.Time

// notifyFailMsg reports that a desktop notification could not be shown
type notifyFailMsg struct{ err error }

func tick() tea.Cmd { return tea.Tick(15*time.Second, func(t time.Time) tea.Msg { return tickMsg(t) }) }

// blinkMsg is the next step of the blinking for a new message
type blinkMsg struct{}

const (
	blinkEvery = 500 * time.Millisecond
	blinkSteps = 8 // even: the first and the last step are lit
)

func blinkTick() tea.Cmd {
	return tea.Tick(blinkEvery, func(time.Time) tea.Msg { return blinkMsg{} })
}

type model struct {
	wa       Backend
	st       *store.Store // the UI reads chats from and resets unread counts in the cache
	cfg      *theme.Config
	themes   map[string]theme.Theme
	themeIDs []string

	w, h      int
	login     bool
	qr        string
	pairCode  string
	connected bool

	chats   []*store.Chat
	selJID  string
	openJID string
	focusOn string // "list" or "chat"
	mode    string // NORMAL INSERT COMMAND SEARCH THEME
	draft   []rune
	cmd     []rune
	filter  string
	scroll  int          // lines of the open chat below the screen
	place   readingPlace // what stays put while scrolled up
	help    bool
	status  string
	leader  bool
	leaderP bool // Space p was pressed: the next key is a plugin's
	pendG   bool
	pick    int
	prevTh  string
	typing  map[string]time.Time
	unsent  map[string]string // drafts kept per chat while another chat is open

	// emoji suggestions while typing ":name" in INSERT mode
	emoMatches []emojiEntry
	emoSel     int
	emoStart   int // where the ":" is in the draft
	emoClosed  int // the ":" whose suggestions were closed with Esc, or -1
	emoQuery   string

	limits      map[string]int           // chats showing more than the usual 400 messages
	histAsk     map[string]time.Time     // chats waiting for older messages from the phone
	files       []attach.File            // attached to the draft of the open chat
	unsentFiles map[string][]attach.File // and to the unsent drafts of other chats
	outbox      []outFile                // being sent, one at a time: the first is on its way
	texts       int                      // how many texts are being sent
	sending     []*delivery              // the same texts and files, until their outcome is dealt with
	maybeSent   map[string]bool          // chats whose unsent draft may have arrived: WhatsApp never answered

	newFrom   string          // ID of the open chat's first unread message when it was opened
	toNew     bool            // the next draw starts at the "new messages" line if what follows doesn't fit
	cmdChats  []*store.Chat   // the chats as listed when ":" was pressed: new messages must not move them
	cmdSel    int             // highlighted row of the command list, -1 for none
	maxScroll int             // how far the open chat can scroll up, as last drawn
	atTop     bool            // the open chat is scrolled to its oldest message
	histDone  map[string]bool // chats whose start has been reached

	plug *plugins // nil if plugins can't be used

	notify     func(title, body string) error
	clip       clip   // the desktop's clipboard, for Ctrl-v
	dataDir    string // the data folder, or "" if the interface may not write there
	quitting   bool   // vimsapp is about to end
	stopAll    bool   // and doesn't go on in the background
	blurred    bool   // the terminal said it lost focus; stays false if it never reports focus
	notifyWarn bool   // a failed notification was already reported

	newJID    string // chat of the new message the screen draws attention to, or ""
	blinkLeft int    // steps still to blink; after that it stays lit until a key is pressed
	blinking  bool   // a blinkMsg is on its way
}

// New returns the program's model. login shows the QR screen until the phone links.
func New(wa Backend, st *store.Store, cfg *theme.Config, themes map[string]theme.Theme, order []string, login bool) tea.Model {
	return newModel(wa, st, cfg, themes, order, login)
}

func newModel(wa Backend, st *store.Store, cfg *theme.Config, themes map[string]theme.Theme, order []string, login bool) *model {
	m := &model{wa: wa, st: st, cfg: cfg, themes: themes, themeIDs: order, login: login, focusOn: "list", mode: "NORMAL",
		typing: map[string]time.Time{}, unsent: map[string]string{}, unsentFiles: map[string][]attach.File{}, maybeSent: map[string]bool{}, emoClosed: -1, limits: map[string]int{}, histAsk: map[string]time.Time{}, histDone: map[string]bool{}, notify: notify.Send, clip: clipboard.Desktop{}}
	if !cfg.ShowList {
		m.focusOn = "chat" // the list is hidden, so the keys work on the messages
	}
	if login {
		m.status = "not linked yet"
	}
	return m
}

func (m *model) Init() tea.Cmd {
	return tea.Batch(func() tea.Msg { return whatsapp.ReloadMsg{} }, tick(), func() tea.Msg { return pluginsStartMsg{} })
}

// th is the theme in use. While its plugin isn't running a plugin's theme is missing, and the
// question about a plugin is never shown in colours that a plugin chose and could hide it with.
func (m *model) th() theme.Theme {
	t, ok := m.themes[m.cfg.Theme]
	if !ok || (m.plug != nil && m.plug.ask != nil) {
		return theme.Builtin["whatsapp"]
	}
	return t
}

// ---------- chat bookkeeping ----------

func (m *model) visible() []*store.Chat {
	f := strings.ToLower(m.filter)
	var out []*store.Chat
	for _, c := range m.chats {
		if f == "" || strings.Contains(strings.ToLower(c.Name), f) {
			out = append(out, c)
		}
	}
	return out
}

func (m *model) chat(jid string) *store.Chat {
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

func (m *model) selIndex(list []*store.Chat) int {
	for i, c := range list {
		if c.JID == m.selJID {
			return i
		}
	}
	return 0
}

// openSelected opens the chat that is highlighted in the list, or says why there is none. If the
// help covers the list, it only shows the list: opening marks a chat as read.
func (m *model) openSelected() (cmd tea.Cmd, ok bool) {
	if m.help && m.w < listW+1+30 {
		m.help = false
		return nil, false
	}
	list := m.visible()
	if len(list) == 0 {
		m.status = "no chats yet"
		if m.filter != "" {
			m.status = "no chat matches /" + text.CleanLine(m.filter) + " · Esc shows all"
		}
		return nil, false
	}
	return m.openChat(list[m.selIndex(list)].JID), true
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

func (m *model) clearUnread(c *store.Chat) {
	c.Unread = 0
	if c.JID == m.newJID {
		m.newJID = ""
	}
	if err := m.st.SetUnread(c.JID, 0); err != nil {
		m.status = "unread count: " + err.Error()
	}
}

// historyWait is how long to wait for the phone to answer a request for older messages.
const historyWait = 30 * time.Second

// loadOlder asks the phone for the messages before the oldest one shown in the open chat.
func (m *model) loadOlder() tea.Cmd {
	c := m.openChatPtr()
	if c == nil {
		m.status = "open a chat first"
		return nil
	}
	if len(c.Msgs) == 0 {
		return nil
	}
	if m.histDone[c.JID] {
		m.status = "this is the start of the chat"
		return nil
	}
	if at, ok := m.histAsk[c.JID]; ok && time.Since(at) < historyWait {
		m.status = "still waiting for older messages from your phone…"
		return nil
	}
	m.histAsk[c.JID] = time.Now()
	m.status = "asking your phone for older messages…"
	return m.wa.RequestHistory(c.JID, c.Msgs[0])
}

// applyHistory shows older messages the phone sent: each chat's window grows by what came.
// Only a reply with no messages at all marks the start of a chat; a failed save or a batch
// the cache already had says nothing about that.
func (m *model) applyHistory(reply whatsapp.HistoryMsg) tea.Cmd {
	unknown := false
	failed := ""
	defer func() { // an error must not be hidden by another chat's success message
		if failed != "" {
			m.status = failed
		}
	}()
	for chat, n := range reply.Got {
		if err := reply.Err[chat]; err != nil { // only this chat failed; the others still count
			delete(m.histAsk, chat)
			failed = "older messages: could not save: " + text.CleanLine(err.Error())
			continue
		}
		_, asked := m.histAsk[chat]
		delete(m.histAsk, chat)
		c := m.chat(chat)
		if c == nil {
			unknown = true
			continue
		}
		limit := max(m.limits[chat], len(c.Msgs)) + n
		m.limits[chat] = limit
		msgs, err := m.st.LoadChatMsgs(chat, limit)
		if err != nil {
			failed = "older messages: " + text.CleanLine(err.Error())
			continue
		}
		c.Msgs = msgs
		if asked && reply.Empty[chat] {
			m.histDone[chat] = true
		}
		if asked && chat == m.openJID {
			switch {
			case reply.Empty[chat]:
				m.status = "no older messages: this is the start of the chat"
			case n == 0:
				m.status = "the phone sent nothing readable this time · k to try again"
			default:
				m.status = fmt.Sprintf("loaded %d older messages", n)
			}
		}
	}
	if unknown {
		return func() tea.Msg { return whatsapp.ReloadMsg{} }
	}
	return nil
}

// keepLoaded widens a chat's window by what a reload brought, so that the oldest messages, which
// may be the ones being read, don't drop out of it.
func (m *model) keepLoaded(old, reloaded *store.Chat) {
	if len(old.Msgs) == 0 {
		return
	}
	last := old.Msgs[len(old.Msgs)-1].ID
	if i := slices.IndexFunc(reloaded.Msgs, func(o store.Msg) bool { return o.ID == last }); i >= 0 {
		m.limits[old.JID] = max(m.limits[old.JID], len(old.Msgs)+len(reloaded.Msgs)-1-i)
	}
}

// joinDrafts merges two pieces of unsent text so neither is lost.
func joinDrafts(a, b string) string {
	switch {
	case a == "":
		return b
	case b == "":
		return a
	}
	return a + " " + b
}

// park keeps text as the unsent draft of a chat that isn't open, merged with any already there.
func (m *model) park(jid, text string) {
	if jid == "" || text == "" {
		return
	}
	m.unsent[jid] = joinDrafts(m.unsent[jid], text)
}

// switchDraft moves the input to another chat: the current draft is parked with the chat
// it was typed in, and the new chat's parked draft comes back.
func (m *model) switchDraft(jid string) {
	if jid == m.openJID {
		return
	}
	m.leaveChat()
	m.park(m.openJID, string(m.draft))
	m.emoMatches, m.emoClosed, m.emoSel, m.emoQuery = nil, -1, 0, ""
	m.draft = []rune(m.unsent[jid])
	delete(m.unsent, jid)
	m.parkFiles(m.openJID, m.files)
	m.files = m.unsentFiles[jid]
	delete(m.unsentFiles, jid)
}

func (m *model) openChat(jid string) tea.Cmd {
	c := m.chat(jid)
	if c == nil {
		return nil
	}
	m.switchDraft(jid)
	if jid != m.openJID {
		m.newFrom = ""
		m.pluginEvent(evChatOpened, c, nil)
	}
	m.openJID, m.selJID, m.focusOn, m.scroll, m.help = jid, jid, "chat", 0, false
	if jid == m.newJID {
		m.newJID = ""
	}
	unread := c.Unread > 0
	cmds := []tea.Cmd{m.readOpen()}
	m.toNew = unread && m.newFrom != "" // only opening asks for this: readOpen is called at other times too
	if c.Group && c.Members == nil {
		cmds = append(cmds, m.wa.Members(jid))
	}
	return tea.Batch(cmds...)
}

// readOpen marks the unread messages of the open chat as read.
func (m *model) readOpen() tea.Cmd {
	c := m.openChatPtr()
	if c == nil || c.Unread == 0 {
		return nil
	}
	var unread []store.Msg
	for i := len(c.Msgs) - 1; i >= 0 && len(unread) < c.Unread; i-- {
		if !c.Msgs[i].FromMe {
			unread = append(unread, c.Msgs[i])
		}
	}
	if n := len(unread); n > 0 {
		m.newFrom = unread[n-1].ID // the oldest one
	}
	m.clearUnread(c)
	return m.wa.MarkRead(c.JID, unread)
}

// closeChat leaves no chat open, as at the start: only the user opens one, since that marks it
// as read.
func (m *model) closeChat() {
	m.switchDraft("")
	m.openJID, m.newFrom, m.toNew, m.scroll = "", "", false, 0
	m.status = "the chat you had open is gone"
	if m.mode == "INSERT" {
		m.mode = "NORMAL"
	}
	if m.cfg.ShowList {
		m.focusOn = "list"
	}
}

func (m *model) stepChat(d int) tea.Cmd {
	if len(m.chats) == 0 {
		return nil
	}
	i := m.indexOf(m.openJID)
	if i < 0 && d < 0 {
		i = 0 // none is open: K starts at the last one, as J does at the first
	}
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
	covered := m.covered()
	_, cmd := m.update(msg)
	if m.scroll == 0 { // at the bottom, as after G, sending or opening a chat: follow what comes
		m.place = readingPlace{}
	}
	if covered && !m.quitting && m.chatShown() { // what came in behind the other page is on screen now
		cmd = tea.Batch(cmd, m.readOpen())
	}
	return m, cmd
}

// covered reports whether the help, a page or question about plugins, or the list of commands
// hides messages. That list lies over the newest ones.
func (m *model) covered() bool {
	return m.help || m.mode == "COMMAND" || (m.plug != nil && (m.plug.ask != nil || m.plug.page != ""))
}

// chatShown reports whether the user is looking at the messages of the open chat.
func (m *model) chatShown() bool {
	return m.openJID != "" && m.focusOn == "chat" && !m.covered()
}

func (m *model) update(msg tea.Msg) (tea.Model, tea.Cmd) {
	debugMsg(m, msg)
	switch msg := msg.(type) {
	case *delivery:
		return m, m.sent(msg)
	case tea.WindowSizeMsg:
		m.w, m.h = msg.Width, msg.Height
	case tickMsg:
		for chat, at := range m.histAsk {
			if time.Since(at) > historyWait {
				delete(m.histAsk, chat)
				m.status = "no older messages came: the phone must be online, or there are none"
			}
		}
		return m, tick()
	case whatsapp.HistoryMsg:
		return m, m.applyHistory(msg)
	case whatsapp.HistoryFailMsg:
		delete(m.histAsk, msg.Chat) // nothing is pending, so a retry may go out at once
		m.status = "older messages: " + text.CleanLine(msg.Err.Error())
	case whatsapp.QRMsg:
		var b bytes.Buffer
		qrterminal.GenerateHalfBlock(string(msg), qrterminal.L, &b)
		m.qr = b.String()
	case whatsapp.PairCodeMsg:
		m.pairCode = string(msg)
	case whatsapp.LoggedInMsg:
		m.login = false
		m.status = "linked · waiting for history sync from the phone"
	case whatsapp.ConnMsg:
		m.connected = bool(msg)
	case whatsapp.StatusMsg:
		m.status = string(msg)
	case whatsapp.ReloadMsg:
		chats, err := m.wa.LoadChats()
		if err != nil {
			m.status = "load chats: " + err.Error()
			break
		}
		for _, c := range chats { // keep members we already fetched
			if old := m.chat(c.JID); old != nil {
				c.Members = old.Members
				if c.JID == m.openJID && m.scroll > 0 {
					m.keepLoaded(old, c)
				}
			}
		}
		m.chats = chats
		for _, c := range m.chats { // keep the extra history loaded for a chat
			if limit := m.limits[c.JID]; limit > len(c.Msgs) {
				msgs, err := m.st.LoadChatMsgs(c.JID, limit)
				if err != nil {
					m.status = "load chats: " + text.CleanLine(err.Error())
					continue
				}
				c.Msgs = msgs
			}
		}
		m.sortChats()
		if m.openJID != "" && m.chat(m.openJID) == nil {
			m.closeChat()
		}
		if m.chat(m.selJID) == nil && len(m.chats) > 0 {
			m.selJID = m.chats[0].JID
		}
	case whatsapp.NewMsg:
		cmd := m.addMsg(msg.M)
		m.pluginEvent(evMessage, m.chat(msg.M.Chat), &msg.M)
		if msg.Alert {
			cmd = tea.Batch(cmd, m.alert(msg.M))
		}
		return m, cmd
	case notifyFailMsg:
		if !m.notifyWarn { // once is enough: it would fail the same way for every message
			m.notifyWarn = true
			m.status = "notifications: " + text.CleanLine(msg.err.Error()) + " · ringing the bell instead"
		}
	case pluginsStartMsg, pluginsChangedMsg, pluginDoneMsg, pluginCallMsg, pluginTickMsg, draftCheckedMsg, pluginGotMsg:
		return m, m.updatePlugins(msg)
	case blinkMsg:
		m.blinkLeft = max(m.blinkLeft-1, 0)
		if m.blinking = m.newJID != "" && m.blinkLeft > 0; m.blinking {
			return m, blinkTick()
		}
	case tea.FocusMsg:
		m.blurred = false
	case tea.BlurMsg:
		m.blurred = true
	case whatsapp.SentMsg:
		m.texts = max(m.texts-1, 0)
		if msg.Err != nil {
			m.giveBack(msg.Chat, msg.Text, nil, msg.Err)
			break
		}
		m.sentStatus()
		return m, m.addMsg(msg.M)
	case whatsapp.FileSentMsg:
		return m, m.fileSent(msg)
	case pastedMsg:
		return m, m.pasted(msg)
	case whatsapp.ReceiptMsg:
		if c := m.chat(msg.Chat); c != nil {
			for i := range c.Msgs {
				if c.Msgs[i].FromMe && slices.Contains(msg.IDs, c.Msgs[i].ID) {
					c.Msgs[i].Status = max(c.Msgs[i].Status, msg.Status)
				}
			}
		}
	case whatsapp.ReadElsewhereMsg:
		if c := m.chat(msg.Chat); c != nil {
			c.Unread = min(c.Unread, msg.Unread) // the event handler already stored it
			if c.Unread == 0 && c.JID == m.newJID {
				m.newJID = ""
			}
		}
	case whatsapp.TypingMsg:
		if msg.On {
			m.typing[msg.Chat] = time.Now().Add(typingFor)
		} else {
			delete(m.typing, msg.Chat)
		}
	case whatsapp.MembersMsg:
		if c := m.chat(msg.Chat); c != nil {
			c.Members = msg.Members
		}
	case tea.KeyMsg:
		if m.blinkLeft == 0 { // while it still blinks, someone typing may not have seen it
			m.newJID = ""
		}
		cmd := m.key(msg)
		if len(m.draft)+len(m.files) == 0 {
			delete(m.maybeSent, m.openJID)
		}
		m.draftEdited()
		return m, cmd
	}
	return m, nil
}

// alert shows a desktop notification for a new message and blinks on the screen, unless its
// chat is being looked at.
func (m *model) alert(msg store.Msg) tea.Cmd {
	c := m.chat(msg.Chat)
	if !m.cfg.Notify || c == nil || (!m.blurred && c.JID == m.openJID && m.chatShown()) {
		return nil
	}
	return tea.Batch(m.blink(c.JID), m.mark(), m.show(notify.Message(c.Name, c.Group, msg.SenderName, msg.Text)))
}

// blink draws attention to a new message in a chat: the top bar and the chat's row in the list.
func (m *model) blink(jid string) tea.Cmd {
	m.newJID, m.blinkLeft = jid, blinkSteps
	if m.blinking {
		return nil
	}
	m.blinking = true
	return blinkTick()
}

// lit reports whether a chat's new message is lit up right now, rather than between two blinks.
func (m *model) lit(jid string) bool {
	return jid != "" && jid == m.newJID && m.blinkLeft%2 == 0
}

// show shows a desktop notification.
func (m *model) show(title, body string) tea.Cmd {
	show := m.notify
	return func() tea.Msg {
		if err := show(title, body); err != nil {
			return notifyFailMsg{err}
		}
		return nil
	}
}

func (m *model) addMsg(msg store.Msg) tea.Cmd {
	c := m.chat(msg.Chat)
	if c == nil {
		c = &store.Chat{JID: msg.Chat, Group: strings.HasSuffix(msg.Chat, "@g.us")}
		c.Name = m.wa.ChatName(context.Background(), msg.Chat)
		if c.Name == "" {
			c.Name = "+" + strings.SplitN(msg.Chat, "@", 2)[0]
		}
		m.chats = append(m.chats, c)
		if m.selJID == "" {
			m.selJID = c.JID
		}
	}
	if msg.FromMe { // a receipt may have come between sending the message and showing it
		if st, err := m.st.MsgStatus(msg.Chat, msg.ID); err == nil {
			msg.Status = max(msg.Status, st)
		}
	}
	for i := len(c.Msgs) - 1; i >= 0 && i >= len(c.Msgs)-20; i-- {
		if c.Msgs[i].ID == msg.ID { // already shown, e.g. by a reload that raced this message
			if !msg.FromMe && c.JID == m.openJID && m.chatShown() {
				return m.readOpen()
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
	if c.JID == m.openJID && m.chatShown() {
		m.clearUnread(c)
		return m.wa.MarkRead(c.JID, []store.Msg{msg})
	}
	c.Unread++ // the event handler already stored it
	return nil
}
