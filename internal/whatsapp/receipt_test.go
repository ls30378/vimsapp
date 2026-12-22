package whatsapp

import (
	"path/filepath"
	"testing"

	"github.com/ls30378/vimsapp/internal/store"
	"go.mau.fi/whatsmeow/proto/waWeb"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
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
