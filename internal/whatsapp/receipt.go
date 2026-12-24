package whatsapp

import (
	"context"
	"time"

	"github.com/ls30378/vimsapp/internal/store"
	"go.mau.fi/whatsmeow/proto/waWeb"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
)

// ReceiptMsg reports that messages of mine were delivered or read.
type ReceiptMsg struct {
	Chat   string
	IDs    []string
	Status store.Status
}

// ReadElsewhereMsg reports that I read a chat on another device, such as the phone.
type ReadElsewhereMsg struct {
	Chat   string
	Unread int // at most this many are still unread
}

// receiptStatus says what a receipt means for my messages; Unknown for one to ignore. In a
// group it would only speak for one member, so messages there stay at sent.
func receiptStatus(e *events.Receipt) store.Status {
	if e.IsFromMe || e.IsGroup || skipChat(e.Chat) {
		return store.Unknown
	}
	switch e.Type {
	case types.ReceiptTypeDelivered:
		return store.Delivered
	case types.ReceiptTypeRead, types.ReceiptTypePlayed:
		return store.Read
	}
	return store.Unknown
}

// readByMe reports whether a receipt says that I read messages on another device.
func readByMe(e *events.Receipt) bool {
	return e.IsFromMe && !skipChat(e.Chat) && (e.Type == types.ReceiptTypeRead || e.Type == types.ReceiptTypeReadSelf)
}

// markedRead takes "mark as read" from another device. Marking as unread there adds no messages,
// so it changes nothing here.
func (w *Client) markedRead(ctx context.Context, e *events.MarkChatAsRead) {
	if !e.Action.GetRead() || skipChat(e.JID) {
		return
	}
	until := e.Timestamp
	if s := e.Action.GetMessageRange().GetLastMessageTimestamp(); s > 0 {
		until = time.Unix(s, 0)
	}
	chat := w.normalize(ctx, e.JID).String()
	unread, ok, err := w.st.ReadUntil(chat, until)
	w.readElsewhere(chat, unread, ok, err)
}

func (w *Client) readElsewhere(chat string, unread int, ok bool, err error) {
	if err != nil {
		w.log.Errorf("unread count: %v", err)
	}
	if ok {
		w.send(ReadElsewhereMsg{Chat: chat, Unread: unread})
	}
}

func (w *Client) receipt(ctx context.Context, e *events.Receipt) {
	if readByMe(e) {
		chat := w.normalize(ctx, e.Chat).String()
		unread, ok, err := w.st.ReadTo(chat, e.MessageIDs)
		w.readElsewhere(chat, unread, ok, err)
		return
	}
	status := receiptStatus(e)
	if status == store.Unknown {
		return
	}
	chat := w.normalize(ctx, e.Chat).String()
	if err := w.saveReceipt(chat, e.MessageIDs, status); err != nil {
		w.log.Errorf("save receipt: %v", err)
	}
	w.send(ReceiptMsg{Chat: chat, IDs: e.MessageIDs, Status: status})
}

// maxEarly bounds the receipts kept for messages that may never come, such as old ones the
// phone sent before this device was linked.
const maxEarly = 1000

func (w *Client) saveReceipt(chat string, ids []string, status store.Status) error {
	w.statusMu.Lock()
	defer w.statusMu.Unlock()
	missing, err := w.st.SetStatus(chat, ids, status)
	for _, id := range missing {
		if len(w.early) >= maxEarly {
			clear(w.early)
		}
		w.early[id] = max(w.early[id], status)
	}
	return err
}

// save stores a message. For one of mine it first applies a receipt that was faster: the
// other phone can confirm a message before the server's answer to sending it is handled.
func (w *Client) save(m *store.Msg) (int, error) {
	if m.FromMe {
		w.statusMu.Lock()
		defer w.statusMu.Unlock()
		m.Status = max(m.Status, w.early[m.ID])
		delete(w.early, m.ID)
	}
	return w.st.SaveMsgs([]store.Msg{*m})
}

// statusOf is a message's status when it arrives. Only history from the phone knows more
// than that it was sent.
func statusOf(e *events.Message) store.Status {
	switch {
	case !e.Info.IsFromMe:
		return store.Unknown
	case e.Info.IsGroup || e.SourceWebMsg == nil:
		return store.Sent
	}
	switch s := e.SourceWebMsg.GetStatus(); {
	case s >= waWeb.WebMessageInfo_READ:
		return store.Read
	case s == waWeb.WebMessageInfo_DELIVERY_ACK:
		return store.Delivered
	case s == waWeb.WebMessageInfo_SERVER_ACK:
		return store.Sent
	}
	return store.Unknown // not given, still waiting or failed
}
