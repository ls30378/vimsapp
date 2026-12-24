package main

import (
	"context"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/ls30378/vimsapp/internal/store"
	"github.com/ls30378/vimsapp/internal/whatsapp"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waAdv"
	"go.mau.fi/whatsmeow/proto/waE2E"
	wastore "go.mau.fi/whatsmeow/store"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	waLog "go.mau.fi/whatsmeow/util/log"
	"google.golang.org/protobuf/proto"
)

// linked makes a data folder with a made-up account.
func linked(t *testing.T) (dir string, device *wastore.Device) {
	t.Helper()
	dir = t.TempDir()
	c, err := openSession(context.Background(), dir, waLog.Noop)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	device = c.NewDevice()
	device.ID = &types.JID{User: "10000000000", Device: 5, Server: types.DefaultUserServer}
	device.Account = &waAdv.ADVSignedDeviceIdentity{Details: []byte{1}, AccountSignature: make([]byte, 64),
		AccountSignatureKey: make([]byte, 32), DeviceSignature: make([]byte, 64)}
	if err := device.Save(context.Background()); err != nil {
		t.Fatal(err)
	}
	return dir, device
}

// proxy stands between the tests and the network, so that they never reach WhatsApp. It takes
// connections and never answers, or refuses them.
func proxy(t *testing.T, answers bool) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	if answers {
		t.Cleanup(func() { l.Close() })
	} else {
		l.Close()
	}
	return "http://" + l.Addr().String()
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(15 * time.Second); !ok(); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("waited too long for %s", what)
		}
	}
}

// The real program, with networks that don't work.
func TestTheBackgroundStopsWhateverTheNetworkDoes(t *testing.T) {
	for name, hangs := range map[string]bool{"hangs": true, "is down": false} {
		t.Run(name, func(t *testing.T) {
			dir, _ := linked(t)
			cmd := exec.Command(os.Args[0], "-background", "-data", dir)
			cmd.Env = append(os.Environ(), playEnv+"=main", "HTTPS_PROXY="+proxy(t, hangs), "NO_PROXY=", "HOME="+t.TempDir(), "XDG_CONFIG_HOME="+t.TempDir())
			var out strings.Builder
			cmd.Stdout, cmd.Stderr = &out, &out
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			defer func() { _ = cmd.Process.Kill() }()
			logged := func(s string) bool {
				b, _ := os.ReadFile(filepath.Join(dir, "vimsapp.log"))
				return strings.Contains(string(b), s)
			}
			eventually(t, "the start", func() bool { return logged("started") })
			if !hangs {
				eventually(t, "a second attempt", func() bool { return logged("Error reconnecting") })
			}
			if err := cmd.Process.Signal(syscall.SIGHUP); err != nil { // its terminal closes
				t.Fatal(err)
			}
			time.Sleep(100 * time.Millisecond)
			start := time.Now()
			release, _, _, err := takeOver(dir, stopWait)
			if err != nil {
				t.Fatal(err)
			}
			defer release()
			if err := cmd.Wait(); err != nil {
				t.Errorf("%v: %s", err, out.String())
			}
			if took := time.Since(start); took > 5*time.Second {
				t.Errorf("took %v", took)
			}
			if _, err := os.Stat(filepath.Join(dir, cacheFile+"-wal")); err == nil {
				t.Error("the cache wasn't closed")
			}
		})
	}
}

// started is a log that tells when the background has started.
type started struct {
	waLog.Logger
	yes chan struct{}
}

func (s started) Infof(f string, _ ...any) {
	if f == "started" {
		close(s.yes)
	}
}

// receiving runs the background in this process and puts its notifications in a file.
type receiving struct {
	cli   *whatsmeow.Client
	st    *store.Store
	asked chan os.Signal
	ended chan error
	shown func() string
}

// desktop puts notifications in a file instead of on the screen.
func desktop(t *testing.T) (shown func() string) {
	t.Helper()
	bin := t.TempDir()
	file := filepath.Join(bin, "shown")
	script := "#!/bin/sh\nshift 3\nprintf '%s | %s\\n' \"$1\" \"$2\" >> '" + file + "'\n"
	if err := os.WriteFile(filepath.Join(bin, "notify-send"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	return func() string { s, _ := os.ReadFile(file); return string(s) }
}

func receive(t *testing.T) *receiving {
	t.Helper()
	shown := desktop(t)
	dir, device := linked(t)
	st, err := store.Open(filepath.Join(dir, cacheFile))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	b := &receiving{cli: whatsmeow.NewClient(device, waLog.Noop), st: st, asked: make(chan os.Signal, 1), ended: make(chan error, 1),
		shown: shown}
	if err := b.cli.SetProxyAddress(proxy(t, true)); err != nil {
		t.Fatal(err)
	}
	wa := whatsapp.New(b.cli, st, waLog.Noop)
	log := started{waLog.Noop, make(chan struct{})}
	go func() { b.ended <- runBackground(b.cli, wa, st, true, "", b.asked, log) }()
	<-log.yes // it connects only when all is in place, so no event comes before
	return b
}

func (b *receiving) event(evt any) (refused bool) {
	return b.cli.DangerousInternals().DispatchEvent(evt)
}

func (b *receiving) end(t *testing.T) error {
	t.Helper()
	select {
	case err := <-b.ended:
		return err
	case <-time.After(15 * time.Second):
		t.Fatal("it doesn't end")
		return nil
	}
}

func message(id string) *events.Message {
	group, mom := types.NewJID("123", types.GroupServer), types.NewJID("38344111222", types.DefaultUserServer)
	return &events.Message{Message: &waE2E.Message{Conversation: proto.String("dinner")}, Info: types.MessageInfo{ID: id, PushName: "Mom", Timestamp: time.Now(),
		MessageSource: types.MessageSource{Chat: group, Sender: mom, IsGroup: true}}}
}

func TestTheBackgroundSavesCountsAndNotifies(t *testing.T) {
	b := receive(t)
	if err := b.st.SetChat("123@g.us", "Family", true); err != nil {
		t.Fatal(err)
	}
	b.event(message("1"))
	b.event(message("1")) // it may come twice, but counts once
	eventually(t, "the notification", func() bool { return b.shown() != "" })
	b.asked <- syscall.SIGTERM
	if err := b.end(t); err != nil {
		t.Fatal(err)
	}
	if !b.event(message("2")) {
		t.Error("a message that comes too late must be refused, so that WhatsApp sends it again")
	}
	msgs, err := b.st.LoadChatMsgs("123@g.us", 10)
	if err != nil || len(msgs) != 1 {
		t.Errorf("saved %v, %v", msgs, err)
	}
	if n, err := b.st.Unread("123@g.us"); err != nil || n != 1 {
		t.Errorf("unread %d, %v", n, err)
	}
	if got := b.shown(); got != "Family | Mom: dinner\n" {
		t.Errorf("shown %q", got)
	}
}

func TestTheBackgroundEndsWhenThePhoneSignsItOut(t *testing.T) {
	b := receive(t)
	b.event(&events.LoggedOut{Reason: events.ConnectFailureLoggedOut})
	if err := b.end(t); err == nil || !strings.Contains(err.Error(), "open vimsapp") {
		t.Errorf("ended with %v", err)
	}
	if got := b.shown(); !strings.HasPrefix(got, "vimsapp has stopped | WhatsApp ended the connection") {
		t.Errorf("shown %q", got)
	}
}

// Decrypting a message and other work on the session go on side by side. A failure here would mean
// a message that comes late.
func TestTheSessionStoreTakesWorkSideBySide(t *testing.T) {
	_, device := linked(t)
	ctx := context.Background()
	var wg sync.WaitGroup
	for w := range 4 {
		wg.Go(func() {
			for i := range 10 {
				key := fmt.Sprintf("%d-%d", w, i)
				if err := device.EventBuffer.DoDecryptionTxn(ctx, func(ctx context.Context) error {
					if _, err := device.Sessions.GetSession(ctx, key); err != nil {
						return err
					}
					if err := device.Sessions.PutSession(ctx, key, []byte("s")); err != nil {
						return err
					}
					return device.EventBuffer.PutBufferedEvent(ctx, [32]byte{byte(w), byte(i)}, []byte("text"), time.Now())
				}); err != nil {
					t.Errorf("decrypting: %v", err)
				}
				if _, _, err := device.Contacts.PutPushName(ctx, types.NewJID(key, types.DefaultUserServer), "x"); err != nil {
					t.Errorf("a contact: %v", err)
				}
			}
		})
	}
	wg.Wait()
}
