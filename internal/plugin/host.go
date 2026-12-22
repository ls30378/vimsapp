package plugin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"runtime"
	"runtime/debug"
	"strings"
	"sync"
	"time"

	lua "github.com/yuin/gopher-lua"
)

const (
	// HostArg starts vimsapp as a plugin's process instead of the app.
	HostArg = "plugin-host"

	softLimit = time.Second     // of computing in one call: Lua gets an error
	hardLimit = 2 * time.Second // the process ends, for what Lua can't interrupt
	memLimit  = 128 << 20
	osLimit   = 512 << 20 // enforced by the system, for one operation that takes a lot at once
	maxStack  = 64 << 20
	maxLog    = 2000    // bytes of one log line or error
	maxResult = 1 << 16 // bytes of text a function may return
)

// Command prepares a plugin's process. It gets none of the user's environment.
func Command(ctx context.Context, exe string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, exe, HostArg)
	cmd.Dir = "/"
	cmd.Env = []string{"GOMAXPROCS=2"}
	if tz := os.Getenv("TZ"); tz != "" {
		cmd.Env = append(cmd.Env, "TZ="+tz)
	}
	return cmd
}

type host struct {
	conn    *Conn
	l       *lua.LState
	files   map[string]string
	loaded  map[string]lua.LValue
	funcs   []*lua.LFunction // handed to the app, by number from 1
	asked   int64
	answers chan Message
	clock   clock
}

// Host is the plugin's process. It returns when the app is gone, and exits by itself when the
// plugin computes for too long or uses too much memory.
func Host(r io.Reader, w io.Writer) error {
	h := &host{conn: NewConn(r, w), loaded: map[string]lua.LValue{}, answers: make(chan Message, 1)}
	h.l = newState()
	h.api()
	debug.SetMemoryLimit(memLimit * 3 / 4) // collect garbage before giving up
	debug.SetMaxStack(maxStack)
	limitMemory(osLimit)
	go h.watch()

	work := make(chan Message, 1)
	gone := make(chan error, 1)
	go func() { // always reading, so a plugin that is stuck still ends with the app
		for {
			m, err := h.conn.Read()
			if err != nil {
				gone <- err
				return
			}
			to := work
			if m.Type == "answer" {
				to = h.answers
			}
			select {
			case to <- m:
			default:
				gone <- fmt.Errorf("unexpected %q", m.Type)
				return
			}
		}
	}()
	done := make(chan error, 1)
	go func() {
		for m := range work {
			res := Message{Type: "result", ID: m.ID}
			var err error
			if res.Args, err = h.run(m); err != nil {
				res.Error = short(err.Error())
			}
			if err := h.conn.Write(res); err != nil {
				done <- err
				return
			}
		}
	}()
	select {
	case err := <-gone:
		if errors.Is(err, io.EOF) {
			return nil
		}
		return err
	case err := <-done:
		return err
	}
}

// run does a load or call. It returns the text a called function returned; other values are ignored.
func (h *host) run(m Message) ([]json.RawMessage, error) {
	// compiling and reading the arguments count too: both can be made slow
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	h.l.SetContext(ctx)
	h.clock.start(cancel)
	defer h.clock.stop()
	var fn *lua.LFunction
	var args []lua.LValue
	switch m.Type {
	case "load":
		if h.files != nil {
			return nil, errors.New("already loaded")
		}
		h.files = m.Files
		var err error
		if fn, err = h.compile("init.lua"); err != nil {
			return nil, err
		}
	case "call":
		if m.Fn < 1 || m.Fn > len(h.funcs) {
			return nil, fmt.Errorf("no function %d", m.Fn)
		}
		fn = h.funcs[m.Fn-1]
		for _, raw := range m.Args {
			v, err := fromJSON(h.l, raw)
			if err != nil {
				return nil, err
			}
			args = append(args, v)
		}
	default:
		return nil, fmt.Errorf("unexpected %q", m.Type)
	}
	if err := h.l.CallByParam(lua.P{Fn: fn, NRet: 1, Protect: true}, args...); err != nil {
		if ctx.Err() != nil {
			err = fmt.Errorf("took longer than %s: %w", softLimit, err)
		}
		return nil, err
	}
	s, ok := h.l.Get(-1).(lua.LString)
	h.l.Pop(1)
	if !ok || m.Type != "call" {
		return nil, nil
	}
	if len(s) > maxResult {
		return nil, errors.New("returned too long a text")
	}
	raw, err := json.Marshal(string(s))
	return []json.RawMessage{raw}, err
}

func (h *host) compile(name string) (*lua.LFunction, error) {
	src, ok := h.files[name]
	if !ok {
		return nil, fmt.Errorf("no file %s", name)
	}
	return h.l.Load(strings.NewReader(src), name)
}

// api adds print, require for the plugin's own files, and the vimsapp table. That table has
// no list of functions: vimsapp.a.b(x) asks the app for "a.b", and the app knows what exists.
func (h *host) api() {
	l := h.l
	l.SetGlobal("print", l.NewFunction(func(l *lua.LState) int {
		var parts []string
		for i, size := 1, 0; i <= l.GetTop() && size <= maxLog; i++ {
			s := short(l.ToStringMeta(l.Get(i)).String())
			parts, size = append(parts, s), size+len(s)+1
		}
		h.clock.pause() // the app slows down a plugin that prints a lot
		err := h.conn.Write(Message{Type: "log", Name: short(strings.Join(parts, " "))})
		h.clock.resume()
		if err != nil {
			l.RaiseError("print: %v", err)
		}
		return 0
	}))
	l.SetGlobal("require", l.NewFunction(func(l *lua.LState) int {
		name := l.CheckString(1)
		if v, ok := h.loaded[name]; ok {
			l.Push(v)
			return 1
		}
		fn, err := h.compile(strings.ReplaceAll(name, ".", "/") + ".lua")
		if err != nil {
			l.RaiseError("require: %v", err)
		}
		h.loaded[name] = lua.LTrue // for files that require each other
		l.Push(fn)
		l.Call(0, 1)
		if v := l.Get(-1); v != lua.LNil {
			h.loaded[name] = v
		}
		l.Pop(1)
		l.Push(h.loaded[name])
		return 1
	}))
	l.SetGlobal("vimsapp", h.proxy(""))
}

func (h *host) proxy(path string) *lua.LTable {
	meta := h.l.NewTable()
	meta.RawSetString("__metatable", lua.LFalse)
	meta.RawSetString("__index", h.l.NewFunction(func(l *lua.LState) int {
		name := l.CheckString(2)
		if path != "" {
			name = path + "." + name
		}
		if len(name) > 100 {
			l.RaiseError("vimsapp: the name is too long")
		}
		l.Push(h.proxy(name))
		return 1
	}))
	meta.RawSetString("__newindex", h.l.NewFunction(func(l *lua.LState) int {
		l.RaiseError("vimsapp can't be changed")
		return 0
	}))
	meta.RawSetString("__call", h.l.NewFunction(func(l *lua.LState) int { return h.ask(path) }))
	t := h.l.NewTable()
	h.l.SetMetatable(t, meta)
	return t
}

// ask sends the arguments after the table itself to the app and returns its answer to Lua.
func (h *host) ask(name string) int {
	l := h.l
	h.asked++
	m := Message{Type: "ask", ID: h.asked, Name: name}
	var added []*lua.LFunction
	for i := 2; i <= l.GetTop(); i++ {
		v, err := toJSON(l.Get(i), 0, func(f *lua.LFunction) (int, error) {
			all := append(h.funcs, added...)
			for n, known := range all {
				if known == f {
					return n + 1, nil
				}
			}
			if len(all) >= maxFuncs {
				return 0, errors.New("too many functions given to the app")
			}
			added = append(added, f)
			return len(all) + 1, nil
		})
		var raw []byte
		if err == nil {
			raw, err = json.Marshal(v)
		}
		if err != nil {
			l.RaiseError("vimsapp.%s: %v", name, err)
		}
		m.Args = append(m.Args, raw)
	}
	h.funcs = append(h.funcs, added...)
	h.clock.pause() // waiting for the app is not the plugin's fault
	if err := h.conn.Write(m); err != nil {
		h.clock.resume()
		l.RaiseError("vimsapp.%s: %v", name, err)
	}
	a := <-h.answers
	h.clock.resume()
	if a.ID != m.ID {
		l.RaiseError("vimsapp.%s: got the answer to something else", name)
	}
	if a.Error != "" {
		l.RaiseError("vimsapp.%s: %s", name, a.Error)
	}
	for _, raw := range a.Args {
		v, err := fromJSON(l, raw)
		if err != nil {
			l.RaiseError("vimsapp.%s: %v", name, err)
		}
		l.Push(v)
	}
	return len(a.Args)
}

// watch ends the process when Lua can't be stopped otherwise.
func (h *host) watch() {
	var mem runtime.MemStats
	for range time.Tick(50 * time.Millisecond) {
		switch used := h.clock.used(); {
		case used > hardLimit:
			exit("took longer than " + hardLimit.String())
		case used > softLimit:
			h.clock.interrupt()
		}
		if runtime.ReadMemStats(&mem); mem.HeapAlloc+mem.StackInuse > memLimit {
			exit(fmt.Sprintf("used more than %d MB of memory", memLimit>>20))
		}
	}
}

func short(s string) string {
	if len(s) > maxLog {
		return s[:maxLog] + "…"
	}
	return s
}

// exit ends the process at once; the app shows the last line of stderr as the reason.
func exit(why string) {
	fmt.Fprintln(os.Stderr, why)
	os.Exit(3)
}

// clock measures how long the current call has been computing.
type clock struct {
	mu     sync.Mutex
	spent  time.Duration
	since  time.Time // zero while not computing
	cancel context.CancelFunc
}

func (c *clock) start(cancel context.CancelFunc) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.spent, c.since, c.cancel = 0, time.Now(), cancel
}

func (c *clock) pause() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.spent, c.since = c.spent+time.Since(c.since), time.Time{}
}

func (c *clock) resume() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.since = time.Now()
}

func (c *clock) stop() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.spent, c.since, c.cancel = 0, time.Time{}, nil
}

func (c *clock) used() time.Duration {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.since.IsZero() {
		return 0
	}
	return c.spent + time.Since(c.since)
}

func (c *clock) interrupt() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.cancel != nil {
		c.cancel()
	}
}
