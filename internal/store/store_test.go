package store

import (
	"bytes"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

// Runs the real queries against SQLite: the loaders had a broken ORDER BY that only
// showed up at runtime.
func TestStoreLoadsChatsInOrder(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "m.db"))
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
	for jid, want := range map[string]string{"b@g.us": "Group", "a@s.whatsapp.net": "", "nobody": ""} {
		if name, err := st.ChatName(jid); err != nil || name != want {
			t.Fatalf("name of %s: %q, %v", jid, name, err)
		}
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

func TestAnOldCacheKeepsItsMessages(t *testing.T) {
	path := filepath.Join(t.TempDir(), "m.db")
	// in WAL mode, as Open has left every cache: several Opens that switch to WAL at once
	// can fail with "database is locked"
	db, err := sql.Open("sqlite", "file:"+path+"?_pragma=journal_mode(WAL)")
	if err != nil {
		t.Fatal(err)
	}
	// as created before the status column existed
	if _, err := db.Exec(schema + `INSERT INTO messages (chat, id, from_me, ts, text) VALUES ('a', 'old', 1, 1700000000, 'hello')`); err != nil {
		t.Fatal(err)
	}
	db.Close()
	errs := make(chan error)
	for range 4 { // several at once: the upgrade must hold even without the lock on the data folder
		go func() { _, err := Open(path); errs <- err }()
	}
	for range 4 {
		if err := <-errs; err != nil {
			t.Fatal(err)
		}
	}
	for range 2 { // and with nothing left to do
		st, err := Open(path)
		if err != nil {
			t.Fatal(err)
		}
		msgs, err := st.LoadChatMsgs("a", 10)
		if err != nil || len(msgs) != 1 || msgs[0].Text != "hello" || msgs[0].Status != Unknown {
			t.Fatalf("%+v, %v", msgs, err)
		}
		st.Close()
	}
}

func TestStatusOnlyMovesUp(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "m.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if _, err := st.SaveMsgs([]Msg{{Chat: "a", ID: "mine", FromMe: true, Status: Sent}, {Chat: "a", ID: "theirs"}}); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ set, want Status }{{Read, Read}, {Delivered, Read}, {Sent, Read}} {
		missing, err := st.SetStatus("a", []string{"mine", "theirs", "gone"}, c.set)
		if err != nil || !slices.Equal(missing, []string{"theirs", "gone"}) {
			t.Fatalf("missing %q, %v", missing, err)
		}
		if got, err := st.MsgStatus("a", "mine"); err != nil || got != c.want {
			t.Fatalf("after %d: %d, %v", c.set, got, err)
		}
	}
	if got, err := st.MsgStatus("a", "gone"); err != nil || got != Unknown {
		t.Fatalf("%d, %v", got, err)
	}
	chats, err := st.LoadChats(5)
	if err != nil || len(chats) != 1 || chats[0].Msgs[0].Status != Read || chats[0].Msgs[1].Status != Unknown {
		t.Fatalf("%+v, %v", chats, err)
	}
}

func TestUnreadChats(t *testing.T) {
	path := filepath.Join(t.TempDir(), "m.db")
	want := func(when string, want int) {
		t.Helper()
		if n, err := UnreadChats(path); err != nil || n != want {
			t.Fatalf("%s: %d, %v, want %d", when, n, err, want)
		}
	}
	want("no cache", 0)
	st, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	want("no chats", 0)
	for jid, n := range map[string]int{"a@s.whatsapp.net": 2, "b@g.us": 3, "read@g.us": 0, "empty@g.us": 7} {
		if err := st.SetUnread(jid, n); err != nil {
			t.Fatal(err)
		}
		if jid == "empty@g.us" { // not in the chat list
			continue
		}
		if _, err := st.SaveMsgs([]Msg{{Chat: jid, ID: "1", TS: time.Unix(1, 0), Text: "x"}, {Chat: jid, ID: "2", TS: time.Unix(2, 0), Text: "y"}}); err != nil {
			t.Fatal(err)
		}
	}
	want("while it is open", 2)

	// what a crash leaves behind: a program that could write would tidy up the -wal file
	crashed := filepath.Join(t.TempDir(), "m.db")
	before := map[string][]byte{}
	for _, end := range []string{"", "-wal"} {
		b, err := os.ReadFile(path + end)
		if err != nil || len(b) == 0 {
			t.Fatalf("%s%s: %d bytes, %v", path, end, len(b), err)
		}
		if err := os.WriteFile(crashed+end, b, 0o600); err != nil {
			t.Fatal(err)
		}
		before[end] = b
	}
	if n, err := UnreadChats(crashed); err != nil || n != 2 {
		t.Fatalf("after a crash: %d, %v", n, err)
	}
	for end, b := range before {
		if now, err := os.ReadFile(crashed + end); err != nil || !bytes.Equal(now, b) {
			t.Errorf("m.db%s was changed (%v)", end, err)
		}
	}

	tx, err := st.db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(`UPDATE chats SET unread = 9`); err != nil {
		t.Fatal(err)
	}
	want("while something is being written", 2)
	if err := tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	want("after it was closed", 2) // SQLite has removed the -wal and -shm files
}

func TestReadingElsewhereLowersUnread(t *testing.T) {
	at := func(id string, sec int64, mine bool) Msg {
		return Msg{Chat: "a", ID: id, FromMe: mine, TS: time.Unix(sec, 0), Text: id}
	}
	msgs := []Msg{at("1", 10, false), at("2", 20, false), at("3", 20, false), at("mine", 25, true), at("4", 30, false)}
	for name, c := range map[string]struct {
		unread int
		read   func(*Store) (int, bool, error)
		want   int
		ok     bool
	}{
		"the last one":            {4, func(s *Store) (int, bool, error) { return s.ReadTo("a", []string{"4"}) }, 0, true},
		"all, in any order":       {4, func(s *Store) (int, bool, error) { return s.ReadTo("a", []string{"4", "1", "?"}) }, 0, true},
		"two came later":          {4, func(s *Store) (int, bool, error) { return s.ReadTo("a", []string{"2"}) }, 2, true},
		"an old one, never up":    {1, func(s *Store) (int, bool, error) { return s.ReadTo("a", []string{"1"}) }, 1, true},
		"unknown message":         {4, func(s *Store) (int, bool, error) { return s.ReadTo("a", []string{"?"}) }, 4, false},
		"another chat":            {4, func(s *Store) (int, bool, error) { return s.ReadTo("b", []string{"4"}) }, 4, false},
		"until a time":            {4, func(s *Store) (int, bool, error) { return s.ReadUntil("a", time.Unix(20, 0)) }, 1, true},
		"until a time, elsewhere": {4, func(s *Store) (int, bool, error) { return s.ReadUntil("b", time.Unix(99, 0)) }, 4, false},
	} {
		t.Run(name, func(t *testing.T) {
			s, err := Open(filepath.Join(t.TempDir(), "m.db"))
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			if _, err := s.SaveMsgs(msgs); err != nil {
				t.Fatal(err)
			}
			if err := s.SetUnread("a", c.unread); err != nil {
				t.Fatal(err)
			}
			got, ok, err := c.read(s)
			if err != nil || ok != c.ok || ok && got != c.want {
				t.Fatalf("returned %d, %v, %v", got, ok, err)
			}
			if n, err := s.Unread("a"); err != nil || n != c.want {
				t.Fatalf("stored %d, %v; want %d", n, err, c.want)
			}
		})
	}
}
