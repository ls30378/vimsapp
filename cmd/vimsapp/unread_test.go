package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ls30378/vimsapp/internal/store"
)

func TestUnreadPrintsOnlyANumber(t *testing.T) {
	dir := t.TempDir()
	want := func(dir, want string) {
		t.Helper()
		var out strings.Builder
		if err := printUnread(&out, dir); err != nil || out.String() != want {
			t.Fatalf("got %q, %v, want %q", out.String(), err, want)
		}
	}
	none := filepath.Join(dir, "none")
	want(none, "0\n")
	if _, err := os.Stat(none); !os.IsNotExist(err) {
		t.Fatalf("the data folder must not be made: %v", err)
	}

	release := lock(t, dir) // a vimsapp is running
	defer release()
	st, err := store.Open(filepath.Join(dir, cacheFile))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if _, err := st.SaveMsgs([]store.Msg{{Chat: "a@s.whatsapp.net", ID: "1", TS: time.Now(), Text: "hi"}}); err != nil {
		t.Fatal(err)
	}
	if err := st.SetUnread("a@s.whatsapp.net", 12); err != nil {
		t.Fatal(err)
	}
	want(dir, "12\n")
}

// The real program: asking for the count neither starts vimsapp nor moves the data of wa-tui.
func TestUnreadTouchesNothing(t *testing.T) {
	home := t.TempDir()
	if err := os.Mkdir(filepath.Join(home, oldName), 0o700); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(os.Args[0], "-unread")
	cmd.Env = append(os.Environ(), playEnv+"=main", "HOME="+home, "XDG_DATA_HOME="+home, "XDG_CONFIG_HOME="+home)
	if out, err := cmd.CombinedOutput(); err != nil || string(out) != "0\n" {
		t.Fatalf("%q, %v", out, err)
	}
	left, err := os.ReadDir(home)
	if err != nil || len(left) != 1 || left[0].Name() != oldName {
		t.Fatalf("the folder now has %v (%v)", left, err)
	}
}
