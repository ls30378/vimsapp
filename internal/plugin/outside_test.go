package plugin

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func callWith(args ...any) Call {
	c := Call{Plugin: "p"}
	for _, a := range args {
		b, err := json.Marshal(a)
		if err != nil {
			panic(err)
		}
		c.Args = append(c.Args, b)
	}
	return c
}

func TestRunHasNoShell(t *testing.T) {
	t.Parallel()
	v, err := run(t.Context(), callWith("printf", "%s|", "$HOME; ls", "`id`", "*"))
	if got := v.(map[string]any); err != nil || got["out"] != "$HOME; ls|`id`|*|" || got["code"] != 0 {
		t.Fatal(v, err)
	}
	v, err = run(t.Context(), callWith("sh", "-c", "echo no >&2; exit 3"))
	if got := v.(map[string]any); err != nil || got["err"] != "no\n" || got["code"] != 3 {
		t.Fatal(v, err)
	}
	for _, c := range []Call{callWith(), callWith("/bin/date"), callWith("../date"), callWith("date -u"), callWith("-x"), callWith([]string{"date"})} {
		if perm, err := runPerm(c); err == nil {
			t.Errorf("%s: %s", c.Args, perm)
		}
	}
	if perm, err := runPerm(callWith("date", "-u")); err != nil || perm != "run:date" {
		t.Fatal(perm, err)
	}
	if _, err := run(t.Context(), callWith("no-such-program-here")); err == nil || !strings.Contains(err.Error(), "not installed") {
		t.Fatal(err)
	}
}

func TestProgramsAreLimited(t *testing.T) {
	t.Parallel()
	mark := filepath.Join(t.TempDir(), "mark")
	begin := time.Now()
	_, _, _, err := execute(t.Context(), 300*time.Millisecond, "sh", "-c", "(sleep 1.5; touch "+mark+") & wait")
	if err == nil || !strings.Contains(err.Error(), "took longer") || time.Since(begin) > 5*time.Second {
		t.Fatal(err, time.Since(begin))
	}
	if _, _, _, err := execute(t.Context(), 20*time.Second, "yes"); err == nil || !strings.Contains(err.Error(), "wrote more") {
		t.Fatal(err)
	}
	// one that leaves something running, as when it opens a window, is done when it ends itself
	out, _, _, err := execute(t.Context(), 20*time.Second, "sh", "-c", "sleep 3 & echo hi")
	if err != nil || string(out) != "hi\n" {
		t.Fatalf("%q %v", out, err)
	}
	// also when the time is up while we wait for what it left running
	if out, _, _, err := execute(t.Context(), 300*time.Millisecond, "sh", "-c", "echo sent; sleep 3 &"); err != nil || string(out) != "sent\n" {
		t.Fatalf("%q %v", out, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	time.AfterFunc(100*time.Millisecond, cancel)
	if _, _, _, err := execute(ctx, 20*time.Second, "sleep", "10"); err == nil {
		t.Fatal("it should end with the plugin")
	}
	if _, _, _, err := execute(t.Context(), 5*time.Second, "sh", "-c", ": </dev/tty"); err != nil {
		t.Fatal(err)
	} else if _, _, code, _ := execute(t.Context(), 5*time.Second, "sh", "-c", ": </dev/tty"); code == 0 {
		t.Fatal("it can get to the terminal")
	}
	time.Sleep(time.Until(begin.Add(2500 * time.Millisecond)))
	if _, err := os.Stat(mark); err == nil {
		t.Fatal("what the program started went on")
	}
}

func TestOnlyPublicAddresses(t *testing.T) {
	t.Parallel()
	for _, s := range []string{"127.0.0.1", "10.1.2.3", "172.16.0.1", "192.168.1.1", "169.254.169.254", "100.64.0.1", "0.0.0.0", "224.0.0.1", "255.255.255.255",
		"::", "::1", "fe80::1", "fe80::1%eth0", "fc00::1", "fd7a:115c:a1e0::1", "ff02::1", "::ffff:127.0.0.1", "::ffff:192.168.1.1", "::127.0.0.1",
		"64:ff9b::7f00:1", "64:ff9b::c0a8:101", "64:ff9b:1::1", "2002:7f00:1::", "2001::1", "2001:db8::1"} {
		if public(netip.MustParseAddr(s)) {
			t.Errorf("%s counts as public", s)
		}
	}
	for _, s := range []string{"1.1.1.1", "140.82.121.4", "172.32.0.1", "::ffff:1.1.1.1", "2606:4700::1111", "2a00:1450::1", "64:ff9b::101:101"} {
		if !public(netip.MustParseAddr(s)) {
			t.Errorf("%s doesn't count as public", s)
		}
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	_, port, _ := net.SplitHostPort(l.Addr().String())
	for _, host := range []string{"127.0.0.1", "localhost"} {
		if c, err := dialPublic(t.Context(), "tcp", net.JoinHostPort(host, port)); err == nil {
			c.Close()
			t.Fatalf("connected to %s", host)
		} else if !strings.Contains(err.Error(), "local network") {
			t.Fatal(err)
		}
	}
}

func TestFetch(t *testing.T) {
	t.Parallel()
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Set-Cookie", "a=b")
		switch r.URL.Path {
		case "/echo":
			b, _ := io.ReadAll(r.Body)
			w.WriteHeader(http.StatusTeapot)
			_, _ = io.WriteString(w, r.Method+" "+r.Header.Get("X-Key")+" "+string(b)+r.Header.Get("Cookie"))
		case "/here":
			http.Redirect(w, r, "/echo", http.StatusFound)
		case "/away":
			http.Redirect(w, r, "https://other.example.com/echo", http.StatusFound)
		case "/plain":
			http.Redirect(w, r, "http://example.com/echo", http.StatusFound)
		case "/odd":
			w.Header().Set("Location", "https://exampl\u0117.com/echo")
			w.WriteHeader(http.StatusFound)
		case "/loop":
			http.Redirect(w, r, "/loop", http.StatusFound)
		case "/big":
			_, _ = w.Write(make([]byte, maxBody+1))
		}
	}))
	defer srv.Close()
	tr := srv.Client().Transport.(*http.Transport).Clone() // it trusts the server's certificate for example.com
	client := newClient(func(ctx context.Context, network, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, srv.Listener.Addr().String())
	}, tr)
	for path, want := range map[string]string{
		"/away": "isn't approved", "/plain": "isn't approved", "/odd": "isn't approved", "/loop": "too many times", "/big": "larger than",
	} {
		if v, err := fetch(t.Context(), client, callWith("https://example.com"+path+"?key=secret")); err == nil || !strings.Contains(err.Error(), want) || strings.Contains(err.Error(), "secret") {
			t.Errorf("%s: %v %v", path, v, err)
		}
	}
	for range 2 { // the second time without a cookie
		v, err := fetch(t.Context(), client, callWith("https://EXAMPLE.com/echo", map[string]any{"method": "POST", "headers": map[string]string{"X-Key": "k"}, "body": "hi"}))
		if got, _ := v.(map[string]any); err != nil || got["status"] != 418 || got["body"] != "POST k hi" {
			t.Fatal(v, err)
		}
	}
	if v, err := fetch(t.Context(), client, callWith("https://example.com/here", map[string]any{})); err != nil || v.(map[string]any)["body"] != "GET  " {
		t.Fatal(v, err)
	}

	for u, want := range map[string]string{"https://example.com/x": "net:example.com", "https://Example.com:443": "net:example.com", "https://127.0.0.1/": "net:127.0.0.1"} {
		if perm, err := fetchPerm(callWith(u)); err != nil || perm != want {
			t.Errorf("%s: %s %v", u, perm, err)
		}
	}
	for _, u := range []string{"http://example.com", "https://example.com:8443", "https://a:b@example.com", "https://", "file:///etc/passwd", "example.com", "https://example.com\n",
		"https://ex\u0130mple.com", "https://ex%C4%B0mple.com", "https://\u212aey.example.com"} {
		if perm, err := fetchPerm(callWith(u)); err == nil {
			t.Errorf("%s: %s", u, perm)
		}
	}
	if _, err := fetchPerm(callWith("https://example.com", map[string]any{"method": "CONNECT"})); err == nil {
		t.Error("CONNECT")
	}
}

func TestOutsideFromLua(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.funcs = Outside()
	f.start("p", `
		print(vimsapp.run("printf", "a%s", "b").out)
		print(pcall(function() vimsapp.run("id") end))
		print(pcall(function() vimsapp.fetch("https://example.org") end))
		print(pcall(function() vimsapp.media() end))
		local v = vimsapp.json.decode('{"list": [1, {"x": "deep"}]}')
		print(v.list[2].x, vimsapp.json.encode({1, "two"}))
		print(pcall(function() vimsapp.json.decode("{") end))
		print("end")`, "run:printf", "net:example.com")
	f.until("the end", f.logged("p", "> end"))
	log := strings.Join(f.Log("p"), "\n")
	for _, want := range []string{"> ab", "the permission run:id", "the permission net:example.org", "the permission media.read", `> deep [1,"two"]`, "that is not JSON"} {
		if !strings.Contains(log, want) {
			t.Errorf("no %q in\n%s", want, log)
		}
	}
}

// A busctl that knows one player that works, one that hangs and one that has just ended.
const fakeBusctl = `#!/bin/sh
case "$*" in
*ListNames*) echo '{"type":"as","data":[["org.freedesktop.DBus","org.mpris.MediaPlayer2.stuck","org.mpris.MediaPlayer2.gone","org.mpris.MediaPlayer2.chromium.instance7",":1.0"]]}' ;;
*.stuck*) sleep 20 ;;
*.chromium.instance7*) echo '{"type":"s","data":"Playing"}'
	echo '{"type":"a{sv}","data":{"xesam:title":{"type":"s","data":"Te \"dua\"\u001b[2J"},"xesam:artist":{"type":"as","data":["A","B"]},"mpris:length":{"type":"x","data":1}}}' ;;
*) exit 1 ;;
esac
`

func TestMedia(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "busctl"), []byte(fakeBusctl), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	got, err := media(t.Context(), callWith())
	if err != nil || len(got) != 1 || got[0] != (player{"chromium", "playing", `Te "dua"[2J`, "A, B"}) {
		t.Fatalf("%+v %v", got, err)
	}
	t.Setenv("PATH", t.TempDir())
	if _, err := media(t.Context(), callWith()); err == nil || !strings.Contains(err.Error(), "busctl is not installed") {
		t.Fatal(err)
	}
}

func TestParsePlayer(t *testing.T) {
	t.Parallel()
	for in, want := range map[string]player{
		`{"data":"Paused"} {"data":{}}`: {State: "paused"},
		`{"data":"odd"} {"data":{"xesam:title":{"data":5},"xesam:artist":{"data":"A"}}}`: {State: "stopped", Artist: "A"},
	} {
		if p, ok := parsePlayer([]byte(in)); !ok || p != want {
			t.Errorf("%s: %+v %v", in, p, ok)
		}
	}
	for _, in := range []string{"", `{"data":"Playing"}`, `{"data":1} {"data":{}}`} {
		if _, ok := parsePlayer([]byte(in)); ok {
			t.Errorf("%q", in)
		}
	}
}

// With VIMSAPP_TEST_PLAYER set to its name, asks the media player that is running on the real D-Bus.
func TestRealPlayer(t *testing.T) {
	name := os.Getenv("VIMSAPP_TEST_PLAYER")
	if name == "" {
		t.Skip("VIMSAPP_TEST_PLAYER is not set")
	}
	got, err := media(t.Context(), callWith())
	if err != nil || len(got) != 1 || got[0].Player != name || got[0].State != "playing" || got[0].Title == "" {
		t.Fatalf("%+v %v", got, err)
	}
}

// The client plugins really get, and not one made for a test.
func TestFetchRefusesThisComputer(t *testing.T) {
	t.Parallel()
	if _, err := Outside()["fetch"].Do(t.Context(), callWith("https://127.0.0.1/")); err == nil || !strings.Contains(err.Error(), "local network") {
		t.Fatal(err)
	}
}

func TestStopEndsARunningProgram(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.funcs = Outside()
	mark := filepath.Join(t.TempDir(), "mark")
	f.start("p", `print("begin") vimsapp.run("sh", "-c", "touch `+mark+`; (sleep 1.5; touch `+mark+`2) & sleep 7")`, "run:sh")
	f.until("the program", func() bool { _, err := os.Stat(mark); return err == nil })
	begin := time.Now()
	f.Stop("p")
	if d := time.Since(begin); d > time.Second {
		t.Fatalf("stopping took %v", d)
	}
	time.Sleep(2 * time.Second)
	if _, err := os.Stat(mark + "2"); err == nil {
		t.Fatal("what the program started went on")
	}
}

func TestHungPlayersDoNotHideTheOthers(t *testing.T) {
	dir := t.TempDir()
	names := `"org.mpris.MediaPlayer2.chromium.instance7"` + strings.Repeat(`,"org.mpris.MediaPlayer2.stuck"`, 9)
	src := strings.Replace(fakeBusctl, `"org.freedesktop.DBus"`, names, 1)
	if err := os.WriteFile(filepath.Join(dir, "busctl"), []byte(src), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	if got, err := media(t.Context(), callWith()); err != nil || len(got) != 1 {
		t.Fatalf("%+v %v", got, err)
	}
}
