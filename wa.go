package main

import (
	"context"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/proto/waHistorySync"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	waLog "go.mau.fi/whatsmeow/util/log"
	"google.golang.org/protobuf/proto"
)

// Messages the WhatsApp side sends into the Bubble Tea program.
type (
	qrMsg       string
	pairCodeMsg string
	loggedInMsg struct{}
	statusMsg   string
	connMsg     bool
	reloadMsg   struct{}
	newMsg      struct{ m Msg }
	typingMsg   struct {
		chat string
		on   bool
	}
	membersMsg struct {
		chat    string
		members []string
	}
	// historyMsg reports older messages the phone sent on request, per chat
	historyMsg struct {
		got   map[string]int   // messages the phone sent per chat (new or already cached)
		empty map[string]bool  // chats the phone had nothing older for: their start
		err   map[string]error // chats whose messages could not be saved: nothing concluded
	}
	// historyFailMsg reports that a request for older messages could not be sent
	historyFailMsg struct {
		chat string
		err  error
	}
	sentMsg struct {
		m    Msg
		chat string
		text string // what was typed, returned to the input line if sending fails
		err  error
	}
)

// WA wraps the whatsmeow client: it turns WhatsApp events into Msg values, keeps the
// local store current and forwards everything to the UI through send.
type WA struct {
	cli  *whatsmeow.Client
	st   *Store
	send func(tea.Msg)
	log  waLog.Logger

	mu     sync.Mutex
	groups map[string]string // group JID -> subject
}

func NewWA(cli *whatsmeow.Client, st *Store, log waLog.Logger) *WA {
	w := &WA{cli: cli, st: st, log: log, groups: map[string]string{}, send: func(tea.Msg) {}}
	cli.AddEventHandler(w.handle)
	return w
}

func (w *WA) handle(evt any) {
	ctx := context.Background()
	switch e := evt.(type) {
	case *events.Message:
		m, ok := w.convert(ctx, e)
		if !ok {
			return
		}
		w.ensureChat(ctx, m.Chat, e.Info.IsGroup)
		added, err := w.st.SaveMsgs([]Msg{m})
		if err != nil {
			w.log.Errorf("save message: %v", err)
		}
		if added > 0 && !m.FromMe { // only new messages count; the UI resets it if the chat is open
			if err := w.st.AddUnread(m.Chat); err != nil {
				w.log.Errorf("unread count: %v", err)
			}
		}
		w.send(newMsg{m})
	case *events.HistorySync:
		w.importHistory(ctx, e)
	case *events.ChatPresence:
		chat := w.normalize(ctx, e.Chat).String()
		w.send(typingMsg{chat: chat, on: e.State == types.ChatPresenceComposing})
	case *events.Connected:
		w.send(connMsg(true))
		go w.loadGroups(ctx)
	case *events.Disconnected:
		w.send(connMsg(false))
	case *events.LoggedOut:
		w.send(statusMsg("logged out from the phone: delete the session and relink"))
	case *events.PairSuccess:
		w.send(loggedInMsg{})
	}
}

func (w *WA) loadGroups(ctx context.Context) {
	groups, err := w.cli.GetJoinedGroups(ctx)
	if err != nil {
		w.log.Warnf("joined groups: %v", err)
		return
	}
	w.mu.Lock()
	for _, g := range groups {
		w.groups[g.JID.String()] = cleanLine(g.Name)
	}
	w.mu.Unlock()
	for _, g := range groups {
		_ = w.st.SetChat(g.JID.String(), cleanLine(g.Name), true)
	}
	w.send(reloadMsg{})
}

// normalize maps hidden-user (LID) JIDs to phone-number JIDs when the mapping is known,
// so one person does not show up as two chats.
func (w *WA) normalize(ctx context.Context, jid types.JID) types.JID {
	jid = jid.ToNonAD()
	if jid.Server == types.HiddenUserServer {
		if pn, err := w.cli.Store.LIDs.GetPNForLID(ctx, jid); err == nil && !pn.IsEmpty() {
			return pn.ToNonAD()
		}
	}
	return jid
}

func skipChat(jid types.JID) bool {
	return jid.Server == types.BroadcastServer || jid.Server == types.NewsletterServer || jid.IsEmpty()
}

func (w *WA) convert(ctx context.Context, e *events.Message) (Msg, bool) {
	if skipChat(e.Info.Chat) {
		return Msg{}, false
	}
	text := clean(textOf(e.Message))
	if text == "" {
		return Msg{}, false
	}
	chat := w.normalize(ctx, e.Info.Chat)
	sender := w.normalize(ctx, e.Info.Sender)
	name := "you"
	if !e.Info.IsFromMe {
		name = cleanLine(e.Info.PushName)
		if n := w.contactName(ctx, sender); n != "" {
			name = n
		}
		if name == "" {
			name = "+" + sender.User
		}
	}
	return Msg{Chat: chat.String(), ID: e.Info.ID, Sender: sender.String(), SenderName: firstWord(name, e.Info.IsGroup),
		FromMe: e.Info.IsFromMe, TS: e.Info.Timestamp, Text: text}, true
}

// firstWord keeps group logs readable: "Ana Kelmendi" becomes "Ana" in a group.
func firstWord(name string, group bool) string {
	if !group {
		return name
	}
	if i := strings.IndexByte(name, ' '); i > 0 {
		return name[:i]
	}
	return name
}

func textOf(m *waE2E.Message) string {
	if m == nil {
		return ""
	}
	withCaption := func(kind, caption string) string {
		if caption == "" {
			return kind
		}
		return kind + " " + caption
	}
	switch {
	case m.GetConversation() != "":
		return m.GetConversation()
	case m.GetExtendedTextMessage() != nil:
		return m.GetExtendedTextMessage().GetText()
	case m.GetImageMessage() != nil:
		return withCaption("[image]", m.GetImageMessage().GetCaption())
	case m.GetVideoMessage() != nil:
		return withCaption("[video]", m.GetVideoMessage().GetCaption())
	case m.GetAudioMessage() != nil:
		return "[voice message]"
	case m.GetDocumentMessage() != nil:
		return "[document] " + m.GetDocumentMessage().GetFileName()
	case m.GetStickerMessage() != nil:
		return "[sticker]"
	case m.GetContactMessage() != nil:
		return "[contact] " + m.GetContactMessage().GetDisplayName()
	case m.GetLocationMessage() != nil:
		return "[location]"
	case m.GetPollCreationMessage() != nil:
		return "[poll] " + m.GetPollCreationMessage().GetName()
	}
	return "" // reactions, edits, receipts and other protocol messages are not shown yet
}

func (w *WA) contactName(ctx context.Context, jid types.JID) string {
	c, err := w.cli.Store.Contacts.GetContact(ctx, jid)
	if err != nil || !c.Found {
		return ""
	}
	for _, n := range []string{c.FullName, c.FirstName, c.PushName, c.BusinessName} {
		if n != "" {
			return cleanLine(n)
		}
	}
	return ""
}

// ensureChat stores a name for a chat the first time it is seen.
func (w *WA) ensureChat(ctx context.Context, jid string, group bool) {
	_ = w.st.SetChat(jid, w.ChatName(ctx, jid), group)
}

// ChatName resolves a display name: group subject, saved contact, push name, then the number.
func (w *WA) ChatName(ctx context.Context, jidStr string) string {
	jid, err := types.ParseJID(jidStr)
	if err != nil {
		return jidStr
	}
	if jid.Server == types.GroupServer {
		w.mu.Lock()
		name, ok := w.groups[jidStr]
		w.mu.Unlock()
		if ok {
			return name
		}
		return ""
	}
	if n := w.contactName(ctx, jid); n != "" {
		return n
	}
	return ""
}

func (w *WA) importHistory(ctx context.Context, e *events.HistorySync) {
	onDemand := e.Data.GetSyncType() == waHistorySync.HistorySync_ON_DEMAND
	total := 0
	reply := historyMsg{got: map[string]int{}, empty: map[string]bool{}, err: map[string]error{}}
	for _, conv := range e.Data.GetConversations() {
		var batch []Msg
		raw, err := types.ParseJID(conv.GetID())
		if err != nil || skipChat(raw) {
			continue
		}
		chat := w.normalize(ctx, raw)
		name := cleanLine(conv.GetName())
		if name == "" {
			name = cleanLine(conv.GetDisplayName())
		}
		if name == "" {
			name = w.ChatName(ctx, chat.String())
		}
		// an answer to a request for older messages is about the past: it must not
		// change the chat's name or unread count
		if !onDemand {
			_ = w.st.SetChat(chat.String(), name, chat.Server == types.GroupServer)
			if n := int(conv.GetUnreadCount()); n > 0 {
				_ = w.st.SetUnread(chat.String(), n)
			}
		}
		for _, hm := range conv.GetMessages() {
			ev, err := w.cli.ParseWebMessage(raw, hm.GetMessage())
			if err != nil {
				continue
			}
			if m, ok := w.convert(ctx, ev); ok {
				batch = append(batch, m)
			}
		}
		if _, err := w.st.SaveMsgs(batch); err != nil {
			w.log.Errorf("save history: %v", err)
			reply.err[chat.String()] = err
		}
		reply.got[chat.String()] += len(batch)
		if len(conv.GetMessages()) == 0 {
			reply.empty[chat.String()] = true
		}
		total += len(batch)
	}
	if onDemand {
		w.send(reply)
		return
	}
	w.send(statusMsg(fmt.Sprintf("history sync: %d messages", total)))
	w.send(reloadMsg{})
}

// historyBatch is how many older messages one request asks the phone for (whatsmeow's advice).
const historyBatch = 50

// RequestHistory asks the phone for the messages before oldest in a chat. The phone must be
// online; its answer arrives later as an on-demand history sync (importHistory).
func (w *WA) RequestHistory(chat string, oldest Msg) tea.Cmd {
	return func() tea.Msg {
		jid, err := types.ParseJID(chat)
		if err != nil {
			return statusMsg("older messages: " + err.Error())
		}
		info := &types.MessageInfo{
			MessageSource: types.MessageSource{Chat: jid, IsFromMe: oldest.FromMe},
			ID:            oldest.ID,
			Timestamp:     oldest.TS,
		}
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if _, err := w.cli.SendPeerMessage(ctx, w.cli.BuildHistorySyncRequest(info, historyBatch)); err != nil {
			return historyFailMsg{chat: chat, err: err}
		}
		return nil
	}
}

// LoadChats reads chats from the store and fills in names it can resolve now.
func (w *WA) LoadChats() ([]*Chat, error) {
	chats, err := w.st.LoadChats(400)
	if err != nil {
		return nil, err
	}
	ctx := context.Background()
	for _, c := range chats {
		if c.Name == "" {
			c.Name = w.ChatName(ctx, c.JID)
		}
		if c.Name == "" {
			if jid, err := types.ParseJID(c.JID); err == nil {
				c.Name = "+" + jid.User
			}
		}
		if strings.HasSuffix(c.JID, "@"+types.GroupServer) {
			c.Group = true
		}
	}
	return chats, nil
}

func (w *WA) Send(chat, text string) tea.Cmd {
	return func() tea.Msg {
		jid, err := types.ParseJID(chat)
		if err != nil {
			return sentMsg{chat: chat, text: text, err: err}
		}
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		resp, err := w.cli.SendMessage(ctx, jid, &waE2E.Message{Conversation: proto.String(text)})
		if err != nil {
			return sentMsg{chat: chat, text: text, err: err}
		}
		m := Msg{Chat: chat, ID: resp.ID, Sender: w.cli.Store.GetJID().ToNonAD().String(), SenderName: "you", FromMe: true, TS: resp.Timestamp, Text: clean(text)}
		if _, err := w.st.SaveMsgs([]Msg{m}); err != nil {
			w.log.Errorf("save sent message: %v", err)
		}
		return sentMsg{m: m}
	}
}

// MarkRead sends read receipts for the given incoming messages. The caller resets the
// stored unread count itself, on the UI goroutine, so a reload can't bring it back.
func (w *WA) MarkRead(chat string, msgs []Msg) tea.Cmd {
	return func() tea.Msg {
		chatJID, err := types.ParseJID(chat)
		if err != nil || len(msgs) == 0 {
			return nil
		}
		bySender := map[string][]types.MessageID{}
		for _, m := range msgs {
			bySender[m.Sender] = append(bySender[m.Sender], m.ID)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		for s, ids := range bySender {
			sender := types.EmptyJID
			if chatJID.Server == types.GroupServer {
				sender, _ = types.ParseJID(s)
			}
			if err := w.cli.MarkRead(ctx, ids, time.Now(), chatJID, sender); err != nil {
				w.log.Warnf("mark read: %v", err)
			}
		}
		return nil
	}
}

func (w *WA) Members(chat string) tea.Cmd {
	return func() tea.Msg {
		jid, err := types.ParseJID(chat)
		if err != nil || jid.Server != types.GroupServer {
			return nil
		}
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		info, err := w.cli.GetGroupInfo(ctx, jid)
		if err != nil {
			return statusMsg("members: " + err.Error())
		}
		var names []string
		for _, p := range info.Participants {
			pj := w.normalize(ctx, p.JID)
			n := w.contactName(ctx, pj)
			if pj.User == w.cli.Store.GetJID().User {
				n = "You"
			}
			if n == "" {
				n = "+" + pj.User
			}
			names = append(names, n)
		}
		return membersMsg{chat: chat, members: names}
	}
}

// fileLogger writes whatsmeow's logs to a file; stdout belongs to the TUI.
type fileLogger struct {
	f      *os.File
	module string
	mu     *sync.Mutex
}

func newFileLogger(path string) (waLog.Logger, error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, err
	}
	return &fileLogger{f: f, module: "wa", mu: &sync.Mutex{}}, nil
}

func (l *fileLogger) out(level, msg string, args ...any) {
	l.mu.Lock()
	defer l.mu.Unlock()
	fmt.Fprintf(l.f, "%s [%s %s] %s\n", time.Now().Format("15:04:05.000"), l.module, level, fmt.Sprintf(msg, args...))
}
func (l *fileLogger) Warnf(msg string, args ...any)  { l.out("WARN", msg, args...) }
func (l *fileLogger) Errorf(msg string, args ...any) { l.out("ERROR", msg, args...) }
func (l *fileLogger) Infof(msg string, args ...any)  { l.out("INFO", msg, args...) }
func (l *fileLogger) Debugf(string, ...any)          {}
func (l *fileLogger) Sub(module string) waLog.Logger {
	return &fileLogger{f: l.f, module: l.module + "/" + module, mu: l.mu}
}
