package whatsapp

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/ls30378/vimsapp/internal/store"
	"github.com/ls30378/vimsapp/internal/text"

	tea "github.com/charmbracelet/bubbletea"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/proto/waHistorySync"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	waLog "go.mau.fi/whatsmeow/util/log"
	"google.golang.org/protobuf/proto"
)

// Messages the client sends into the Bubble Tea program.
type (
	QRMsg       string
	PairCodeMsg string
	LoggedInMsg struct{}
	StatusMsg   string
	ConnMsg     bool
	ReloadMsg   struct{}
	NewMsg      struct {
		M     store.Msg
		Alert bool // worth a notification: just arrived, from someone else, in a chat that isn't muted
	}
	TypingMsg struct {
		Chat string
		On   bool
	}
	MembersMsg struct {
		Chat    string
		Members []string
	}
	// HistoryMsg reports older messages the phone sent on request, per chat
	HistoryMsg struct {
		Got   map[string]int   // messages the phone sent per chat (new or already cached)
		Empty map[string]bool  // chats the phone had nothing older for: their start
		Err   map[string]error // chats whose messages could not be saved: nothing concluded
	}
	// HistoryFailMsg reports that a request for older messages could not be sent
	HistoryFailMsg struct {
		Chat string
		Err  error
	}
	SentMsg struct {
		M    store.Msg
		Chat string
		Text string // what was typed, returned to the input line if sending fails
		Err  error
	}
)

// Client wraps the whatsmeow client: it turns WhatsApp events into store.Msg values, keeps the
// local store current and forwards everything to the UI through send.
type Client struct {
	cli  *whatsmeow.Client
	st   *store.Store
	send func(tea.Msg)
	log  waLog.Logger

	mu     sync.Mutex
	groups map[string]string // group JID -> subject

	busy   sync.RWMutex // held for reading while an event is handled
	closed bool

	statusMu sync.Mutex              // held while saving a message of mine or a receipt for one
	early    map[string]store.Status // receipts that came before their message was saved, by message ID
}

// SetSender sets where events go: the Bubble Tea program's Send.
func (w *Client) SetSender(send func(tea.Msg)) { w.send = send }

func New(cli *whatsmeow.Client, st *store.Store, log waLog.Logger) *Client {
	w := &Client{cli: cli, st: st, log: log, groups: map[string]string{}, early: map[string]store.Status{}, send: func(tea.Msg) {}}
	// If vimsapp ends between decrypting a message and saving it, WhatsApp sends it again, but it
	// can't be decrypted twice. So whatsmeow keeps the text until the handler below says it's done.
	cli.EnableDecryptedEventBuffer = true
	cli.AddEventHandlerWithSuccessStatus(func(evt any) bool {
		w.busy.RLock()
		defer w.busy.RUnlock()
		if w.closed {
			return false // a message comes again, next time
		}
		w.handle(evt)
		return true
	})
	return w
}

// Close waits for the events being handled and takes no more. Call it after disconnecting and
// before closing the stores.
func (w *Client) Close() {
	w.busy.Lock()
	defer w.busy.Unlock()
	w.closed = true
}

func (w *Client) handle(evt any) {
	ctx := context.Background()
	switch e := evt.(type) {
	case *events.Message:
		m, ok := w.convert(ctx, e)
		if !ok {
			return
		}
		w.ensureChat(ctx, m.Chat, e.Info.IsGroup)
		added, err := w.save(&m)
		if err != nil {
			w.log.Errorf("save message: %v", err)
		}
		if added > 0 && !m.FromMe { // only new messages count; the UI resets it if the chat is open
			if err := w.st.AddUnread(m.Chat); err != nil {
				w.log.Errorf("unread count: %v", err)
			}
		}
		// if saving failed we can't tell whether it is new: better a repeat than a missed message
		isNew := added > 0 || err != nil
		w.send(NewMsg{M: m, Alert: isNew && justCame(m, time.Now()) && !w.muted(ctx, e.Info.Chat)})
	case *events.Receipt:
		w.receipt(ctx, e)
	case *events.MarkChatAsRead:
		w.markedRead(ctx, e)
	case *events.HistorySync:
		w.importHistory(ctx, e)
	case *events.ChatPresence:
		chat := w.normalize(ctx, e.Chat).String()
		w.send(TypingMsg{Chat: chat, On: e.State == types.ChatPresenceComposing})
	case *events.Connected:
		w.send(ConnMsg(true))
		go w.loadGroups(ctx)
	case *events.Disconnected:
		w.send(ConnMsg(false))
	case *events.LoggedOut:
		w.send(StatusMsg("logged out from the phone: delete the session and relink"))
	case *events.PairSuccess:
		w.send(LoggedInMsg{})
	}
}

// alertFor is how old a message may be and still notify. After being offline, WhatsApp
// delivers everything missed at once; those only show as unread.
const alertFor = 2 * time.Minute

// justCame reports whether a message is from someone else and recent enough to notify.
func justCame(m store.Msg, now time.Time) bool {
	return !m.FromMe && now.Sub(m.TS) < alertFor
}

// muted reports whether a chat was muted or archived on the phone. The setting may be stored
// under the chat's phone-number JID or its hidden-user (LID) JID, so both are checked.
func (w *Client) muted(ctx context.Context, chat types.JID) bool {
	jids := []types.JID{chat.ToNonAD()}
	if pn := w.normalize(ctx, chat); pn != jids[0] {
		jids = append(jids, pn)
	} else if pn.Server == types.DefaultUserServer {
		if lid, err := w.cli.Store.LIDs.GetLIDForPN(ctx, pn); err == nil && !lid.IsEmpty() {
			jids = append(jids, lid.ToNonAD())
		}
	}
	for _, jid := range jids {
		s, err := w.cli.Store.ChatSettings.GetChatSettings(ctx, jid)
		if err != nil {
			w.log.Warnf("chat settings: %v", err)
			continue
		}
		if quiet(s, time.Now()) {
			return true
		}
	}
	return false
}

func quiet(s types.LocalChatSettings, now time.Time) bool {
	return s.Archived || s.MutedUntil.After(now)
}

func (w *Client) loadGroups(ctx context.Context) {
	groups, err := w.cli.GetJoinedGroups(ctx)
	if err != nil {
		w.log.Warnf("joined groups: %v", err)
		return
	}
	w.mu.Lock()
	for _, g := range groups {
		w.groups[g.JID.String()] = text.CleanLine(g.Name)
	}
	w.mu.Unlock()
	for _, g := range groups {
		_ = w.st.SetChat(g.JID.String(), text.CleanLine(g.Name), true)
	}
	w.send(ReloadMsg{})
}

// normalize maps hidden-user (LID) JIDs to phone-number JIDs when the mapping is known,
// so one person does not show up as two chats.
func (w *Client) normalize(ctx context.Context, jid types.JID) types.JID {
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

func (w *Client) convert(ctx context.Context, e *events.Message) (store.Msg, bool) {
	if skipChat(e.Info.Chat) {
		return store.Msg{}, false
	}
	body := text.Clean(textOf(e.Message))
	if body == "" {
		return store.Msg{}, false
	}
	chat := w.normalize(ctx, e.Info.Chat)
	sender := w.normalize(ctx, e.Info.Sender)
	name := "you"
	if !e.Info.IsFromMe {
		name = text.CleanLine(e.Info.PushName)
		if n := w.contactName(ctx, sender); n != "" {
			name = n
		}
		if name == "" {
			name = "+" + sender.User
		}
	}
	return store.Msg{Chat: chat.String(), ID: e.Info.ID, Sender: sender.String(), SenderName: firstWord(name, e.Info.IsGroup),
		FromMe: e.Info.IsFromMe, TS: e.Info.Timestamp, Text: body, Status: statusOf(e)}, true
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
		if !m.GetAudioMessage().GetPTT() {
			return "[audio]"
		}
		return "[voice message]"
	case m.GetDocumentWithCaptionMessage().GetMessage() != nil:
		return textOf(m.GetDocumentWithCaptionMessage().GetMessage())
	case m.GetDocumentMessage() != nil:
		return withCaption("[document] "+m.GetDocumentMessage().GetFileName(), m.GetDocumentMessage().GetCaption())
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

func (w *Client) contactName(ctx context.Context, jid types.JID) string {
	c, err := w.cli.Store.Contacts.GetContact(ctx, jid)
	if err != nil || !c.Found {
		return ""
	}
	for _, n := range []string{c.FullName, c.FirstName, c.PushName, c.BusinessName} {
		if n != "" {
			return text.CleanLine(n)
		}
	}
	return ""
}

// ensureChat stores a name for a chat the first time it is seen.
func (w *Client) ensureChat(ctx context.Context, jid string, group bool) {
	_ = w.st.SetChat(jid, w.ChatName(ctx, jid), group)
}

// ChatName resolves a display name: group subject, saved contact, push name, then the number.
func (w *Client) ChatName(ctx context.Context, jidStr string) string {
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

func (w *Client) importHistory(ctx context.Context, e *events.HistorySync) {
	onDemand := e.Data.GetSyncType() == waHistorySync.HistorySync_ON_DEMAND
	total := 0
	reply := HistoryMsg{Got: map[string]int{}, Empty: map[string]bool{}, Err: map[string]error{}}
	for _, conv := range e.Data.GetConversations() {
		var batch []store.Msg
		raw, err := types.ParseJID(conv.GetID())
		if err != nil || skipChat(raw) {
			continue
		}
		chat := w.normalize(ctx, raw)
		name := text.CleanLine(conv.GetName())
		if name == "" {
			name = text.CleanLine(conv.GetDisplayName())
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
			reply.Err[chat.String()] = err
		}
		reply.Got[chat.String()] += len(batch)
		if len(conv.GetMessages()) == 0 {
			reply.Empty[chat.String()] = true
		}
		total += len(batch)
	}
	if onDemand {
		w.send(reply)
		return
	}
	w.send(StatusMsg(fmt.Sprintf("history sync: %d messages", total)))
	w.send(ReloadMsg{})
}

// historyBatch is how many older messages one request asks the phone for (whatsmeow's advice).
const historyBatch = 50

// RequestHistory asks the phone for the messages before oldest in a chat. The phone must be
// online; its answer arrives later as an on-demand history sync (importHistory).
func (w *Client) RequestHistory(chat string, oldest store.Msg) tea.Cmd {
	return func() tea.Msg {
		jid, err := types.ParseJID(chat)
		if err != nil {
			return StatusMsg("older messages: " + err.Error())
		}
		info := &types.MessageInfo{
			MessageSource: types.MessageSource{Chat: jid, IsFromMe: oldest.FromMe},
			ID:            oldest.ID,
			Timestamp:     oldest.TS,
		}
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if _, err := w.cli.SendPeerMessage(ctx, w.cli.BuildHistorySyncRequest(info, historyBatch)); err != nil {
			return HistoryFailMsg{Chat: chat, Err: err}
		}
		return nil
	}
}

// LoadChats reads chats from the store and fills in names it can resolve now.
func (w *Client) LoadChats() ([]*store.Chat, error) {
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

func (w *Client) Send(chat, typed string) tea.Cmd {
	return func() tea.Msg {
		jid, err := types.ParseJID(chat)
		if err != nil {
			return SentMsg{Chat: chat, Text: typed, Err: err}
		}
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		m, err := w.deliver(ctx, chat, jid, &waE2E.Message{Conversation: proto.String(typed)})
		if err != nil {
			return SentMsg{Chat: chat, Text: typed, Err: err}
		}
		return SentMsg{M: m}
	}
}

// MaybeSentError says that a message was handed to the connection, but WhatsApp's answer never
// came: it may have arrived, and sending it again could send it twice.
type MaybeSentError struct{ Err error }

func (e *MaybeSentError) Error() string { return e.Err.Error() }
func (e *MaybeSentError) Unwrap() error { return e.Err }

// maybeSent tells whether a message that failed may have arrived all the same.
func maybeSent(resp whatsmeow.SendResponse, err error) bool {
	t := resp.DebugTimings
	switch {
	case errors.Is(err, whatsmeow.ErrServerReturnedError):
		return false // it was refused
	case t.Resp > 0:
		return true // the connection was lost while waiting for the answer
	}
	return t.Send > 0 && (errors.Is(err, context.DeadlineExceeded) || errors.Is(err, whatsmeow.ErrMessageTimedOut))
}

// deliver sends a message and stores it as it will be shown.
func (w *Client) deliver(ctx context.Context, chat string, jid types.JID, msg *waE2E.Message) (store.Msg, error) {
	resp, err := w.cli.SendMessage(ctx, jid, msg)
	if err != nil {
		if maybeSent(resp, err) {
			err = &MaybeSentError{err}
		}
		return store.Msg{}, err
	}
	m := store.Msg{Chat: chat, ID: resp.ID, Sender: w.cli.Store.GetJID().ToNonAD().String(), SenderName: "you", FromMe: true, TS: resp.Timestamp, Text: text.Clean(textOf(msg)), Status: store.Sent}
	if _, err := w.save(&m); err != nil {
		w.log.Errorf("save sent message: %v", err)
	}
	return m, nil
}

// MarkRead sends read receipts for the given incoming messages. The caller resets the
// stored unread count itself, on the UI goroutine, so a reload can't bring it back.
func (w *Client) MarkRead(chat string, msgs []store.Msg) tea.Cmd {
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

func (w *Client) Members(chat string) tea.Cmd {
	return func() tea.Msg {
		jid, err := types.ParseJID(chat)
		if err != nil || jid.Server != types.GroupServer {
			return nil
		}
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		info, err := w.cli.GetGroupInfo(ctx, jid)
		if err != nil {
			return StatusMsg("members: " + err.Error())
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
		return MembersMsg{Chat: chat, Members: names}
	}
}
