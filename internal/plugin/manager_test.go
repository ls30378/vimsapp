package plugin

import (
	"bufio"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

type fixture struct {
	*Manager
	t      *testing.T
	grants *Grants
	mu     sync.Mutex
	calls  []string
	fns    []Ref
}

func (f *fixture) called() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return strings.Join(f.calls, " ")
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	g, err := LoadGrants(filepath.Join(t.TempDir(), "plugins.json"))
	if err != nil {
		t.Fatal(err)
	}
	f := &fixture{t: t, grants: g}
	note := func(name string) func(context.Context, Call) (any, error) {
		return func(_ context.Context, c Call) (any, error) {
			f.mu.Lock()
			defer f.mu.Unlock()
			by := ":app"
			if c.Action != nil {
				by = ":" + c.Action.Chat
			}
			f.calls = append(f.calls, name+by)
			return name, nil
		}
	}
	funcs := map[string]Func{
		"free": {Free, note("free")},
		"fn": {Free, func(_ context.Context, c Call) (any, error) {
			var r FnRef
			err := c.Decode(&r)
			f.mu.Lock()
			defer f.mu.Unlock()
			f.fns = append(f.fns, c.Ref(r))
			return nil, err
		}},
		"hang": {Free, func(ctx context.Context, _ Call) (any, error) { <-ctx.Done(); return nil, ctx.Err() }},
		"bug":  {Free, func(context.Context, Call) (any, error) { panic("oops") }},
		"run": {func(c Call) (string, error) {
			var p string
			err := c.Decode(&p)
			return "run:" + p, err
		}, note("run")},
	}
	for p := range fixed {
		funcs[p] = Func{Need(p), note(p)}
	}
	f.Manager = NewManager(os.Args[0], g, funcs)
	t.Cleanup(f.Close)
	return f
}

func (f *fixture) start(name, src string, perms ...string) {
	f.t.Helper()
	p := &Plugin{Manifest: Manifest{Name: name, Permissions: perms}, Files: map[string]string{"init.lua": src}}
	if err := f.grants.Enable(p.Manifest); err != nil {
		f.t.Fatal(err)
	}
	if err := f.Start(p); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fixture) until(what string, ok func() bool) {
	f.t.Helper()
	for end := time.Now().Add(20 * time.Second); !ok(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			f.t.Fatalf("timed out waiting for %s; calls %q", what, f.called())
		}
	}
}

func (f *fixture) waitFns(n int) {
	f.t.Helper()
	f.until("functions", func() bool { f.mu.Lock(); defer f.mu.Unlock(); return len(f.fns) == n })
}

func (f *fixture) logged(name, s string) func() bool {
	return func() bool { return strings.Contains(strings.Join(f.Log(name), "\n"), s) }
}

func (f *fixture) failed(name, why string) func() bool {
	return func() bool {
		s, _ := f.Status(name)
		return s.State == Failed && strings.Contains(s.Reason, why)
	}
}

func TestEveryPermissionIsChecked(t *testing.T) {
	t.Parallel()
	for perm := range fixed {
		f := newFixture(t)
		src := `print(pcall(function() return vimsapp.` + perm + `() end)) print("end")`
		f.start("without", src)
		f.start("with", src, perm)
		f.until("both", func() bool { return f.logged("without", "end")() && f.logged("with", "end")() })
		if got := f.called(); got != perm+":app" || !f.logged("without", "needs the permission "+perm)() {
			t.Errorf("%s: called %q, log %q", perm, got, f.Log("without"))
		}
	}
	f := newFixture(t)
	f.start("runs", `vimsapp.run("date") print(pcall(function() vimsapp.run("bash") end)) print(pcall(function() vimsapp.nothing() end)) print("end")`, "run:date")
	f.until("end", f.logged("runs", "end"))
	if got := f.called(); got != "run:app" || !f.logged("runs", "needs the permission run:bash")() || !f.logged("runs", "no such function")() {
		t.Errorf("called %q, log %q", got, f.Log("runs"))
	}
}

func TestPermissionTakenAwayWhileRunning(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.start("p", `vimsapp.fn(function() vimsapp.notify() end)`, "notify")
	f.waitFns(1)
	if err := f.grants.Forget("p"); err != nil {
		t.Fatal(err)
	}
	if err := f.Invoke(f.fns[0], &Action{}); err != nil {
		t.Fatal(err)
	}
	f.until("the refusal", f.logged("p", "refused notify,"))
	if f.called() != "" {
		t.Fatal(f.called())
	}
}

func TestStartNeedsApproval(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	if err := f.Start(&Plugin{Manifest: Manifest{Name: "p"}}); err == nil {
		t.Fatal("started without the user's yes")
	}
	f.start("p", `vimsapp.hang()`)
	if err := f.Start(&Plugin{Manifest: Manifest{Name: "p"}}); err == nil {
		t.Fatal("started twice")
	}
}

func TestInvokeTellsWhoCausedIt(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	src := `vimsapp.fn(function(a, b) vimsapp.free() print(a, b.x) end)`
	f.start("p", src)
	f.waitFns(1)
	for _, a := range []*Action{{Chat: "ana"}, nil} {
		if err := f.Invoke(f.fns[0], a, "hi", map[string]int{"x": 7}); err != nil {
			t.Fatal(err)
		}
	}
	f.until("both calls", func() bool { return f.called() == "free:ana free:app" })
	f.until("the log", f.logged("p", "> hi 7"))
	f.Stop("p")
	f.start("p", src)
	f.waitFns(2)
	if err := f.Invoke(f.fns[0], &Action{}); err == nil {
		t.Fatal("a function of the earlier run still works")
	}
	if err := f.Invoke(Ref{Plugin: "other"}, nil); err == nil {
		t.Fatal("there is no such plugin")
	}
}

func TestAnActionIsUsedOnceAndSoon(t *testing.T) {
	a := &Action{At: time.Now()}
	if !a.Use(time.Minute) || a.Use(time.Minute) {
		t.Fatal("once")
	}
	if (&Action{At: time.Now().Add(-time.Hour)}).Use(time.Minute) || (*Action)(nil).Use(time.Minute) {
		t.Fatal("too late, or not the user")
	}
}

func TestTurningOffWorksAtOnce(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.start("p", `vimsapp.fn(function() vimsapp.notify() end)`, "notify")
	f.waitFns(1)
	if err := f.grants.Disable("p"); err != nil {
		t.Fatal(err)
	}
	if err := f.Invoke(f.fns[0], &Action{}); err != nil {
		t.Fatal(err)
	}
	f.until("the refusal", f.logged("p", "refused notify,"))
	if f.called() != "" {
		t.Fatal(f.called())
	}
}

// Nobody reads Changes here, as while the interface is busy.
func TestAPluginNeverWaitsForTheInterface(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	for range 5 {
		f.start("p", `vimsapp.free()`)
		f.Stop("p")
	}
	select {
	case <-f.Changes():
	default:
		t.Fatal("no change was told")
	}
}

func TestTimeLimitAndBugs(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.limit = 300 * time.Millisecond
	f.start("late", `vimsapp.hang()`)
	f.until("the limit", f.failed("late", "didn't finish within"))
	f.limit = callLimit
	f.start("odd", `print(pcall(function() vimsapp.bug() end)) print("end")`)
	f.until("end", f.logged("odd", "> end"))
	if !f.logged("odd", "bug in vimsapp, in bug: oops")() {
		t.Fatal(f.Log("odd"))
	}
}

func TestPrintingCannotHideWhatHappened(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.start("p", `pcall(function() vimsapp.notify() end)
		for i = 1, 800 do print(string.rep("x", 500)) end
		print("end") error("oh no")`)
	f.until("the end", f.failed("p", "oh no"))
	if !f.logged("p", "refused notify,")() || len(f.Log("p")) > maxLogRows {
		t.Fatal(f.Log("p"))
	}
	if s, _ := f.Status("p"); strings.Contains(s.Reason, "traceback") {
		t.Fatal(s.Reason)
	}
}

func TestABadPluginStopsAlone(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.start("good", `vimsapp.fn(function() vimsapp.free() end)`)
	f.start("slow", `string.find(string.rep("a", 3000), ".-.-.-.-b")`)
	f.start("wrong", `error("oh no")`)
	f.start("often", `vimsapp.fn(function() error("again") end)`)
	f.until("slow", f.failed("slow", "took longer than 2s"))
	f.until("wrong", f.failed("wrong", "oh no"))
	f.waitFns(2)
	good, often := f.fns[0], f.fns[1]
	if good.Plugin != "good" {
		good, often = often, good
	}
	for range maxErrors {
		if err := f.Invoke(often, nil); err != nil {
			t.Fatal(err)
		}
	}
	f.until("often", f.failed("often", "5 times in a row"))
	if err := f.Invoke(often, nil); err == nil {
		t.Fatal("it is stopped")
	}
	if err := f.Invoke(good, &Action{Chat: "ana"}); err != nil {
		t.Fatal(err)
	}
	f.until("good", func() bool { return f.called() == "free:ana" })
	f.start("wrong", `print("fixed")`)
	f.until("a new start", f.logged("wrong", "fixed"))
}

func TestAFloodIsSlowedDown(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.start("p", `while true do vimsapp.free() end`)
	time.Sleep(1500 * time.Millisecond)
	f.Stop("p")
	if n := len(strings.Fields(f.called())); n < askRate/2 || n > 4*askRate { // 200 saved up, and 1.5 seconds or some more
		t.Fatalf("%d calls", n)
	}
	f.start("q", `vimsapp.fn(function() end) vimsapp.hang()`)
	f.waitFns(1)
	var err error
	for range maxQueue + 1 {
		err = f.Invoke(f.fns[0], nil)
	}
	if err == nil || !strings.Contains(err.Error(), "busy") {
		t.Fatalf("calls pile up without a limit: %v", err)
	}
}

func TestStopAndClose(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	for _, n := range []string{"a", "b", "c"} {
		f.start(n, `vimsapp.free() vimsapp.hang()`)
	}
	f.until("all", func() bool { return len(strings.Fields(f.called())) == 3 })
	f.Stop("a")
	if s, _ := f.Status("a"); s.State != Off || s.Reason != "" {
		t.Fatalf("%+v", s)
	}
	f.Close()
	if s, _ := f.Status("b"); s.State != Off {
		t.Fatalf("%+v", s)
	}
	if err := f.Start(&Plugin{Manifest: Manifest{Name: "a"}}); err == nil {
		t.Fatal("started after Close")
	}
}

// When the app is killed it can't stop its plugins, so they have to notice.
func TestNoPluginOutlivesAKilledApp(t *testing.T) {
	t.Parallel()
	app := exec.Command(os.Args[0], "test-app", t.TempDir())
	out, err := app.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := app.Start(); err != nil {
		t.Fatal(err)
	}
	line, _ := bufio.NewReader(out).ReadString('\n')
	_ = app.Process.Kill()
	_ = app.Wait()
	pid, err := strconv.Atoi(strings.TrimSpace(line))
	if err != nil {
		t.Fatalf("%q: %v", line, err)
	}
	for end := time.Now().Add(10 * time.Second); !errors.Is(syscall.Kill(pid, 0), syscall.ESRCH); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(end) {
			_ = syscall.Kill(pid, syscall.SIGKILL)
			t.Fatal("the plugin is still running")
		}
	}
}

// testApp is the app for the test above: it runs one plugin and prints its process ID.
func testApp(dir string) {
	g, err := LoadGrants(filepath.Join(dir, "p.json"))
	if err != nil {
		panic(err)
	}
	p := &Plugin{Manifest: Manifest{Name: "p"}, Files: map[string]string{"init.lua": "vimsapp.hang()"}}
	if err := g.Enable(p.Manifest); err != nil {
		panic(err)
	}
	m := NewManager(os.Args[0], g, map[string]Func{"hang": {Free, func(context.Context, Call) (any, error) {
		kids, _ := exec.Command("pgrep", "-P", strconv.Itoa(os.Getpid()), "-f", HostArg).Output()
		os.Stdout.Write(kids)
		select {}
	}}})
	if err := m.Start(p); err != nil {
		panic(err)
	}
	select {}
}

func TestAskReturnsText(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.start("p", `vimsapp.fn(function(s) return s .. "!", "second" end)
		vimsapp.fn(function() return {1} end)
		vimsapp.fn(function() error("oh no") end)
		vimsapp.fn(function() vimsapp.hang() end)`)
	f.waitFns(4)
	for i, want := range []string{"hi\n!", ""} {
		if s, err := f.Ask(t.Context(), f.fns[i], "hi\n"); err != nil || s != want {
			t.Fatalf("%d: %q %v", i, s, err)
		}
	}
	if _, err := f.Ask(t.Context(), f.fns[2]); err == nil || err.Error() != "failed" {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	for _, want := range []string{"took too long", "is busy"} { // the second can't even start
		if _, err := f.Ask(ctx, f.fns[3]); err == nil || err.Error() != want {
			t.Fatalf("%v, want %s", err, want)
		}
	}
	ended := make(chan error)
	go func() { _, err := f.Ask(t.Context(), f.fns[0], "x"); ended <- err }()
	f.Stop("p")
	if err := <-ended; err == nil {
		t.Fatal("it has stopped")
	}
}
