package whatsapp

import (
	"path/filepath"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/ls30378/vimsapp/internal/store"
	"go.mau.fi/whatsmeow/proto/waSyncAction"
	"go.mau.fi/whatsmeow/proto/waWeb"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	waLog "go.mau.fi/whatsmeow/util/log"
)

func TestReceiptStatus(t *testing.T) {
	user := types.NewJID("1", types.DefaultUserServer)
	direct := types.MessageSource{Chat: user, Sender: user}
	for name, c := range map[string]struct {
		src  types.MessageSource
		typ  types.ReceiptType
		want store.Status
	}{
		"delivered":            {direct, types.ReceiptTypeDelivered, store.Delivered},
		"read":                 {direct, types.ReceiptTypeRead, store.Read},
		"played":               {direct, types.ReceiptTypePlayed, store.Read},
		"could not decrypt":    {direct, types.ReceiptTypeRetry, store.Unknown},
		"read by me elsewhere": {direct, types.ReceiptTypeReadSelf, store.Unknown},
		"my other device":      {types.MessageSource{Chat: user, Sender: user, IsFromMe: true}, types.ReceiptTypeRead, store.Unknown},
		"group":                {types.MessageSource{Chat: types.NewJID("2", types.GroupServer), Sender: user, IsGroup: true}, types.ReceiptTypeRead, store.Unknown},
	} {
		if got := receiptStatus(&events.Receipt{MessageSource: c.src, Type: c.typ}); got != c.want {
			t.Errorf("%s: %d, want %d", name, got, c.want)
		}
	}
}

func TestAReceiptFasterThanItsMessageIsKept(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "m.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	w := &Client{st: st, early: map[string]store.Status{}}
	for _, s := range []store.Status{store.Read, store.Delivered} {
		if err := w.saveReceipt("a", []string{"1"}, s); err != nil {
			t.Fatal(err)
		}
	}
	m := store.Msg{Chat: "a", ID: "1", FromMe: true, Status: store.Sent}
	if _, err := w.save(&m); err != nil {
		t.Fatal(err)
	}
	if got, _ := st.MsgStatus("a", "1"); got != store.Read || m.Status != store.Read || len(w.early) != 0 {
		t.Fatalf("stored %d, returned %d, %d left over", got, m.Status, len(w.early))
	}
	for i := range maxEarly + 5 {
		if err := w.saveReceipt("a", []string{string(rune(0x4e00 + i))}, store.Read); err != nil {
			t.Fatal(err)
		}
	}
	if len(w.early) > maxEarly {
		t.Fatalf("%d receipts kept", len(w.early))
	}
}

func TestStatusOfArrivingMessages(t *testing.T) {
	msg := func(mine, group bool, web *waWeb.WebMessageInfo) *events.Message {
		return &events.Message{Info: types.MessageInfo{MessageSource: types.MessageSource{IsFromMe: mine, IsGroup: group}}, SourceWebMsg: web}
	}
	read := &waWeb.WebMessageInfo{Status: waWeb.WebMessageInfo_READ.Enum()}
	for name, c := range map[string]struct {
		e    *events.Message
		want store.Status
	}{
		"theirs":              {msg(false, false, read), store.Unknown},
		"mine, live":          {msg(true, false, nil), store.Sent},
		"mine, history":       {msg(true, false, read), store.Read},
		"mine, group history": {msg(true, true, read), store.Sent},
		"mine, not given":     {msg(true, false, &waWeb.WebMessageInfo{}), store.Unknown},
	} {
		if got := statusOf(c.e); got != c.want {
			t.Errorf("%s: %d, want %d", name, got, c.want)
		}
	}
}

func TestReadingOnAnotherDeviceLowersUnread(t *testing.T) {
	ana, me := types.NewJID("1", types.DefaultUserServer), types.NewJID("9", types.DefaultUserServer)
	fam := types.NewJID("2", types.GroupServer)
	receipt := func(chat types.JID, mine bool, typ types.ReceiptType, ids ...string) any {
		return &events.Receipt{MessageSource: types.MessageSource{Chat: chat, Sender: me, IsFromMe: mine, IsGroup: chat == fam}, Type: typ, MessageIDs: ids}
	}
	mark := func(read bool, until int64) any {
		a := &waSyncAction.MarkChatAsReadAction{Read: &read}
		if until > 0 {
			a.MessageRange = &waSyncAction.SyncActionMessageRange{LastMessageTimestamp: &until}
		}
		return &events.MarkChatAsRead{JID: ana, Timestamp: time.Unix(99, 0), Action: a}
	}
	for name, c := range map[string]struct {
		evt  any
		chat types.JID
		want int // of 3
		told bool
	}{
		"read":                       {receipt(ana, true, types.ReceiptTypeRead, "3"), ana, 0, true},
		"read, read receipts off":    {receipt(ana, true, types.ReceiptTypeReadSelf, "3"), ana, 0, true},
		"read in a group":            {receipt(fam, true, types.ReceiptTypeRead, "3"), fam, 0, true},
		"read up to an earlier one":  {receipt(ana, true, types.ReceiptTypeRead, "1"), ana, 2, true},
		"delivered to my phone":      {receipt(ana, true, types.ReceiptTypeDelivered, "3"), ana, 3, false},
		"read by somebody else":      {receipt(fam, false, types.ReceiptTypeRead, "3"), fam, 3, false},
		"a message it doesn't have":  {receipt(ana, true, types.ReceiptTypeRead, "?"), ana, 3, false},
		"marked as read":             {mark(true, 0), ana, 0, true},
		"marked as read, up to one":  {mark(true, 20), ana, 1, true},
		"marked as unread, no count": {mark(false, 0), ana, 3, false},
	} {
		t.Run(name, func(t *testing.T) {
			st, err := store.Open(filepath.Join(t.TempDir(), "m.db"))
			if err != nil {
				t.Fatal(err)
			}
			defer st.Close()
			chat := c.chat.String()
			for i, id := range []string{"1", "2", "3"} {
				if _, err := st.SaveMsgs([]store.Msg{{Chat: chat, ID: id, TS: time.Unix(int64(10*(i+1)), 0), Text: id}}); err != nil {
					t.Fatal(err)
				}
				if err := st.AddUnread(chat); err != nil {
					t.Fatal(err)
				}
			}
			var told []tea.Msg
			w := &Client{st: st, log: waLog.Noop, early: map[string]store.Status{}, send: func(m tea.Msg) {
				if _, ok := m.(ReadElsewhereMsg); ok {
					told = append(told, m)
				}
			}}
			w.handle(c.evt)
			if n, err := st.Unread(chat); err != nil || n != c.want {
				t.Fatalf("%d unread, %v; want %d", n, err, c.want)
			}
			if c.told != (len(told) == 1) || c.told && told[0] != (ReadElsewhereMsg{Chat: chat, Unread: c.want}) {
				t.Fatalf("told the interface %v", told)
			}
		})
	}
}
