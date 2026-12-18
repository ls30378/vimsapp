package main

import (
	"fmt"
	"path/filepath"
	"testing"
	"time"
)

// Runs the real queries against SQLite: the loaders had a broken ORDER BY that only
// showed up at runtime.
func TestStoreLoadsChatsInOrder(t *testing.T) {
	st, err := OpenStore(filepath.Join(t.TempDir(), "m.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ts := time.Unix(1_700_000_000, 0)
	var msgs []Msg
	for i := 0; i < 5; i++ { // same second: insertion order must win
		msgs = append(msgs, Msg{Chat: "a@s.whatsapp.net", ID: fmt.Sprint("m", i), TS: ts, Text: fmt.Sprint(i)})
	}
	msgs = append(msgs, Msg{Chat: "b@g.us", ID: "x", TS: ts.Add(time.Minute), Text: "hi"})
	if n, err := st.SaveMsgs(msgs); err != nil || n != 6 {
		t.Fatalf("saved %d err %v", n, err)
	}
	if n, _ := st.SaveMsgs(msgs[:1]); n != 0 {
		t.Fatal("a known message must not count as new")
	}
	if err := st.SetChat("b@g.us", "Group", true); err != nil {
		t.Fatal(err)
	}
	if err := st.AddUnread("b@g.us"); err != nil {
		t.Fatal(err)
	}

	chats, err := st.LoadChats(3)
	if err != nil {
		t.Fatal(err)
	}
	byJID := map[string]*Chat{}
	for _, c := range chats {
		byJID[c.JID] = c
	}
	a := byJID["a@s.whatsapp.net"]
	if a == nil || len(a.Msgs) != 3 || a.Msgs[0].Text != "2" || a.Msgs[2].Text != "4" {
		t.Fatalf("chat a: %+v", a)
	}
	if b := byJID["b@g.us"]; b == nil || b.Name != "Group" || !b.Group || b.Unread != 1 {
		t.Fatalf("chat b: %+v", b)
	}

	one, err := st.LoadChatMsgs("a@s.whatsapp.net", 4)
	if err != nil || len(one) != 4 || one[0].Text != "1" || one[3].Text != "4" {
		t.Fatalf("LoadChatMsgs: %v %+v", err, one)
	}
}
