package plugin

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"
)

// The test binary is also the plugin's process, as vimsapp is.
func TestMain(m *testing.M) {
	if len(os.Args) == 2 && os.Args[1] == HostArg {
		if err := Host(os.Stdin, os.Stdout); err != nil {
			os.Stderr.WriteString(err.Error())
			os.Exit(1)
		}
		os.Exit(0)
	}
	if len(os.Args) == 3 && os.Args[1] == "test-app" {
		testApp(os.Args[2])
	}
	os.Exit(m.Run())
}

type proc struct {
	*Conn
	t      *testing.T
	cmd    *exec.Cmd
	in     io.Closer
	stderr strings.Builder
	id     int64
	logs   []string
}

func start(t *testing.T) *proc {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	p := &proc{t: t, cmd: Command(ctx, os.Args[0])}
	in, err := p.cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := p.cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	p.cmd.Stderr = &p.stderr
	p.in, p.Conn = in, NewConn(out, in)
	if err := p.cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cancel(); in.Close(); _ = p.cmd.Wait() })
	return p
}

// send runs a load or call to its end, answering asks with answer.
func (p *proc) send(m Message, answer func(Message) Message) (Message, error) {
	p.t.Helper()
	p.id++
	m.ID = p.id
	if err := p.Write(m); err != nil {
		p.t.Fatal(err)
	}
	for {
		got, err := p.Read()
		if err != nil {
			return got, err
		}
		switch got.Type {
		case "log":
			p.logs = append(p.logs, got.Name)
		case "ask":
			a := Message{}
			if answer != nil {
				a = answer(got)
			}
			a.Type, a.ID = "answer", got.ID
			if err := p.Write(a); err != nil {
				p.t.Fatal(err)
			}
		case "result":
			if got.ID != m.ID {
				p.t.Fatalf("result %d for %d", got.ID, m.ID)
			}
			return got, nil
		}
	}
}

func (p *proc) load(src string, answer func(Message) Message) (Message, error) {
	p.t.Helper()
	return p.send(Message{Type: "load", Files: map[string]string{"init.lua": src}}, answer)
}

func TestPluginTalksToTheApp(t *testing.T) {
	t.Parallel()
	p := start(t)
	var asks []string
	answer := func(m Message) Message {
		b, _ := json.Marshal(m.Args)
		asks = append(asks, m.Name+string(b))
		if m.Name == "secret.read" {
			return Message{Error: "needs a permission"}
		}
		return Message{Args: []json.RawMessage{json.RawMessage(`{"name":"Ana","list":[1,2]}`)}}
	}
	res, err := p.send(Message{Type: "load", Files: map[string]string{
		"init.lua": `
			local u = require("util")
			vimsapp.command("hi", {desc = u.desc, n = {1, 2}}, function(who)
				local c = vimsapp.chat.current()
				print(who, c.name, c.list[2])
			end)
			print(pcall(function() vimsapp.secret.read() end))`,
		"util.lua": `return {desc = "says hi"}`,
	}}, answer)
	if err != nil || res.Error != "" {
		t.Fatal(err, res.Error)
	}
	if res, err = p.send(Message{Type: "call", Fn: 1, Args: []json.RawMessage{json.RawMessage(`"you"`)}}, answer); err != nil || res.Error != "" {
		t.Fatal(err, res.Error)
	}
	if got, want := strings.Join(asks, " "), `command["hi",{"desc":"says hi","n":[1,2]},{"$fn":1}] secret.readnull chat.currentnull`; got != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
	if len(p.logs) != 2 || !strings.Contains(p.logs[0], "needs a permission") || p.logs[1] != "you Ana 2" {
		t.Fatalf("%q", p.logs)
	}
	if res, _ = p.send(Message{Type: "call", Fn: 9}, answer); res.Error == "" {
		t.Fatal("there is no function 9")
	}
}

// Nothing in Lua itself may reach outside the process.
func TestOnlyComputingIsAvailable(t *testing.T) {
	t.Parallel()
	p := start(t)
	res, err := p.load(`
		local found = {}
		local function walk(path, t)
			for k, v in pairs(t) do
				if k == "__index" and v == string then -- s:upper()
				elseif type(v) == "table" and v ~= _G and v ~= vimsapp then walk(path .. k .. ".", v) else found[#found + 1] = path .. k end
			end
		end
		walk("", _G)
		table.sort(found)
		print(table.concat(found, " "))
		print(getmetatable("").__index == string, getmetatable(vimsapp), ("a"):upper(), table.concat({"a", "b"}, "."))
		for _, f in ipairs({"load", "loadstring", "dofile", "loadfile", "io", "debug", "package", "getfenv", "setfenv", "coroutine", "channel"}) do
			if _G[f] ~= nil then error(f .. " is there") end
		end
		for _, f in ipairs({"execute", "exit", "getenv", "remove", "rename", "setenv", "tmpname", "setlocale"}) do
			if os[f] ~= nil then error("os." .. f .. " is there") end
		end`, nil)
	if err != nil || res.Error != "" {
		t.Fatal(err, res.Error)
	}
	n := 3 // print, require, vimsapp
	for _, names := range allowed {
		n += len(names)
	}
	if got := strings.Fields(p.logs[0]); len(got) != n {
		t.Fatalf("%d names, want %d: %s", len(got), n, p.logs[0])
	}
	if p.logs[1] != "true false A a.b" {
		t.Fatal(p.logs[1])
	}
}

// slowSource has so many different numbers that Lua needs very long to compile it.
func slowSource() string {
	var b strings.Builder
	b.WriteString("t={")
	for i := range 150_000 {
		b.WriteString(strconv.Itoa(i) + ",")
	}
	return b.String() + "}"
}

// The watchdog looks 20 times a second; what one operation takes in between, the system limits.
func TestTheSystemLimitsMemory(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("only on Linux")
	}
	t.Parallel()
	p := start(t)
	peak := make(chan int)
	go func() { // the usage Wait reports would start at what this test process uses
		most := 0
		for {
			b, _ := os.ReadFile("/proc/" + strconv.Itoa(p.cmd.Process.Pid) + "/status")
			_, after, ok := strings.Cut(string(b), "VmHWM:")
			if !ok { // it has ended
				peak <- most >> 10
				return
			}
			kb, _ := strconv.Atoi(strings.Fields(after)[0])
			most = max(most, kb)
			time.Sleep(time.Millisecond)
		}
	}()
	res, err := p.load(`local s = string.rep("a", 16e6) local t = s`+strings.Repeat("..s", 99), nil) // 1.6 GB in one go
	if err == nil {
		t.Fatalf("survived: %q", res.Error)
	}
	werr := p.cmd.Wait()
	if mb := <-peak; mb > 600 {
		t.Errorf("used %d MB", mb)
	}
	if werr == nil { // the reason varies: Go can fail in several ways when it gets no memory
		t.Error("it should have been ended")
	}
}

func TestRunawayPluginsEnd(t *testing.T) {
	for name, c := range map[string]struct {
		src, lua, exit string // a Lua error, or the reason the process gave for ending
	}{
		"loop":            {src: `while true do end`, lua: "took longer than 1s"},
		"loop in pcall":   {src: `while true do pcall(function() while true do end end) end`, lua: "took longer than 1s"},
		"slow search":     {src: `string.find(string.rep("a", 3000), ".-.-.-.-b")`, exit: "took longer than 2s"},
		"slow match":      {src: `string.find(string.rep("a", 28), string.rep("a?", 28) .. string.rep("a", 28) .. "b")`, exit: "took longer than 2s"},
		"huge repeat":     {src: `string.rep("a", 1e10)`, lua: "too long"},
		"doubling":        {src: `local s = "aaaaaaaa" while true do s = s .. s end`, exit: "memory"},
		"big table":       {src: `local t = {} for i = 1, 1e9 do t[i] = "x" .. i end`, exit: "memory"},
		"huge concat":     {src: `local s, t = string.rep("a", 16e6), {} for i = 1, 1000 do t[i] = s end table.concat(t)`, lua: "too long"},
		"slow to compile": {src: slowSource(), exit: "took longer than 2s"},
		"long error":      {src: `error(string.rep("a", 5e6))`, lua: "…"},
		"recursion":       {src: `local function f() return 1 + f() end f()`, lua: "stack overflow"},
		"own table":       {src: `local t = {} t.t = t vimsapp.x(t)`, lua: "contains itself"},
		"many functions": {src: `for i = 1, 2000 do vimsapp.x(function() return i end) end`,
			lua: "too many functions"},
		"long message": {src: `vimsapp.x(string.rep("a", 5000000))`, lua: "too much data"},
		"syntax":       {src: `local = 1`, lua: "init.lua"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			p := start(t)
			begin := time.Now()
			res, err := p.load(c.src, nil)
			if d := time.Since(begin); d > 10*time.Second {
				t.Errorf("took %s", d)
			}
			if c.lua != "" {
				if err != nil || !strings.Contains(res.Error, c.lua) {
					t.Fatalf("error %q, %v, stderr %q", res.Error, err, p.stderr.String())
				}
				return
			}
			if err == nil { // memory may last until the time limit, where Lua itself stops
				if c.exit != "memory" || !strings.Contains(res.Error, "took longer") {
					t.Fatalf("Lua error %q instead of an exit", res.Error)
				}
				return
			}
			if werr := p.cmd.Wait(); werr == nil ||
				!strings.Contains(why(werr, p.stderr.String()).Error(), c.exit) && (c.exit != "memory" || !strings.Contains(p.stderr.String(), "SIGSEGV")) {
				t.Fatalf("%v, stderr %.500q", werr, p.stderr.String())
			}
		})
	}
}

func TestWaitingForTheAppIsNotCounted(t *testing.T) {
	t.Parallel()
	p := start(t)
	res, err := p.load(`vimsapp.slow() print("after")`, func(Message) Message {
		time.Sleep(hardLimit + 300*time.Millisecond)
		return Message{}
	})
	if err != nil || res.Error != "" || len(p.logs) != 1 {
		t.Fatal(err, res.Error, p.stderr.String())
	}
}

func TestHalfALineIsTheEnd(t *testing.T) {
	if _, err := NewConn(strings.NewReader(`{"type":"lo`), nil).Read(); err != io.EOF {
		t.Fatal(err)
	}
}

func TestPluginEndsWithTheApp(t *testing.T) {
	t.Parallel()
	p := start(t)
	if err := p.Write(Message{Type: "load", ID: 1, Files: map[string]string{"init.lua": `string.find(string.rep("a", 3000), ".-.-.-.-b")`}}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(200 * time.Millisecond)
	begin := time.Now()
	p.in.Close()
	if err := p.cmd.Wait(); err != nil || time.Since(begin) > 5*time.Second { // no error: it was not the watchdog
		t.Fatalf("%v after %s", err, time.Since(begin))
	}
}

func TestPluginGetsNoEnvironment(t *testing.T) {
	t.Setenv("VIMSAPP_TEST_SECRET", "x")
	env := Command(context.Background(), "x").Env
	if env == nil {
		t.Fatal("nil means everything")
	}
	for _, e := range env {
		if !strings.HasPrefix(e, "GOMAXPROCS=") && !strings.HasPrefix(e, "TZ=") {
			t.Fatal(e)
		}
	}
}
