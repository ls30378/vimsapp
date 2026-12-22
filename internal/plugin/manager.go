package plugin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/ls30378/vimsapp/internal/text"
)

const (
	callLimit  = 30 * time.Second // for one load or call, with the time the app takes to answer
	askRate    = 200              // asks and log lines a second; a plugin that wants more waits
	maxQueue   = 32               // calls waiting for a plugin
	maxErrors  = 5                // failed calls in a row before a plugin is stopped
	maxLogRows = 200
	maxReason  = 200 // bytes
)

// State is what a plugin is doing.
type State int

const (
	Off     State = iota
	Running       // or still loading
	Failed        // stopped because of Reason
)

// Status describes a plugin for the user.
type Status struct {
	Manifest
	State    State
	Reason   string // partly the plugin's own words
	Instance int64  // differs each time it is started
}

// Manager runs plugins and decides what they may do.
type Manager struct {
	exe     string
	grants  *Grants
	funcs   map[string]Func
	limit   time.Duration // callLimit, shorter in tests
	changes chan struct{}

	mu     sync.Mutex
	starts int64
	closed bool
	all    map[string]*running
}

type running struct {
	m      *Manager
	p      *Plugin
	id     int64
	jobs   chan job
	urgent chan job // done before jobs
	ctx    context.Context
	cancel context.CancelFunc
	done   chan struct{} // closed when the process is gone

	mu     sync.Mutex // for what follows
	state  State
	reason string
	log    []logRow
}

type logRow struct {
	text    string
	printed bool // by the plugin, and not about it
}

type job struct {
	msg    Message
	action *Action
	done   chan struct{} // closed when it is finished, if not nil
	result chan Message  // gets how it ended, if not nil; needs room for it
}

// NewManager makes a manager whose plugins can use funcs. exe is this program.
func NewManager(exe string, grants *Grants, funcs map[string]Func) *Manager {
	for name, f := range funcs {
		if f.Perm == nil || f.Do == nil {
			panic("plugin function " + name + " needs Perm and Do")
		}
	}
	return &Manager{exe: exe, grants: grants, funcs: funcs, limit: callLimit, changes: make(chan struct{}, 1), all: map[string]*running{}}
}

// Funcs are the names of all functions plugins can ask for.
func (m *Manager) Funcs() []string { return slices.Sorted(maps.Keys(m.funcs)) }

// Changes gets a value after plugins started or stopped; Status then tells what is new. It
// never holds a plugin up, however late it is read.
func (m *Manager) Changes() <-chan struct{} { return m.changes }

func (m *Manager) change() {
	select {
	case m.changes <- struct{}{}:
	default:
	}
}

// Start runs a plugin the user has turned on. It returns at once; the plugin loads meanwhile.
func (m *Manager) Start(p *Plugin) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.grants.Enabled(p.Manifest) { // under the lock: Disable then Stop leaves nothing running
		return fmt.Errorf("%s is off, or wants something you haven't approved", p.Name)
	}
	if m.closed {
		return errors.New("vimsapp is quitting")
	}
	if old := m.all[p.Name]; old != nil && old.status().State == Running {
		return fmt.Errorf("%s is already running", p.Name)
	}
	m.starts++
	r := &running{m: m, p: p, id: m.starts, jobs: make(chan job, maxQueue), urgent: make(chan job), done: make(chan struct{}), state: Running}
	r.ctx, r.cancel = context.WithCancel(context.Background())
	r.jobs <- job{msg: Message{Type: "load", Files: p.Files}}
	m.all[p.Name] = r
	go r.run()
	return nil
}

// Stop ends a plugin and waits until its process is gone, which can take as long as a Func
// needs to notice its ctx. The interface has to call it, and Close, from another goroutine.
func (m *Manager) Stop(name string) {
	m.mu.Lock()
	r := m.all[name]
	m.mu.Unlock()
	if r != nil {
		r.cancel()
		<-r.done
	}
}

// Close ends all plugins. None can be started afterwards.
func (m *Manager) Close() {
	m.mu.Lock()
	m.closed = true
	all := make([]*running, 0, len(m.all))
	for _, r := range m.all {
		r.cancel()
		all = append(all, r)
	}
	m.mu.Unlock()
	for _, r := range all {
		<-r.done
	}
}

// Invoke calls a function the plugin gave to the app. It doesn't wait for it to finish. action
// is what the user did to cause this, or nil.
func (m *Manager) Invoke(f Ref, action *Action, args ...any) error {
	msg, err := callMsg(f, args)
	if err != nil {
		return err
	}
	return m.queue(f, job{msg: msg, action: action})
}

func callMsg(f Ref, args []any) (Message, error) {
	msg := Message{Type: "call", Fn: f.fn}
	for _, a := range args {
		b, err := json.Marshal(a)
		if err != nil {
			return msg, err
		}
		msg.Args = append(msg.Args, b)
	}
	return msg, nil
}

func (m *Manager) queue(f Ref, j job) error {
	r := m.find(f)
	if r == nil {
		return fmt.Errorf("%s is not running", f.Plugin)
	}
	select {
	case r.jobs <- j:
		return nil
	default:
		return fmt.Errorf("%s is busy", f.Plugin)
	}
}

// InvokeDone is Invoke without arguments. The channel is closed when the function is finished;
// it isn't if the plugin ends first.
func (m *Manager) InvokeDone(f Ref) (<-chan struct{}, error) {
	j := job{msg: Message{Type: "call", Fn: f.fn}, done: make(chan struct{})}
	return j.done, m.queue(f, j)
}

// Ask calls a function before all that is waiting, and returns the text it returned, or "".
// It gives up when the plugin ends or ctx is done; the function may still run then.
func (m *Manager) Ask(ctx context.Context, f Ref, args ...any) (string, error) {
	msg, err := callMsg(f, args)
	if err != nil {
		return "", err
	}
	r := m.find(f)
	if r == nil {
		return "", errors.New("is not running")
	}
	j := job{msg: msg, result: make(chan Message, 1)}
	select {
	case r.urgent <- j:
	case <-r.done:
		return "", errors.New("stopped")
	case <-ctx.Done():
		return "", errors.New("is busy")
	}
	select {
	case res := <-j.result:
		if res.Error != "" {
			return "", errors.New("failed")
		}
		if len(res.Args) == 0 {
			return "", nil
		}
		var s string
		err := json.Unmarshal(res.Args[0], &s)
		return s, err
	case <-r.done:
		return "", errors.New("stopped")
	case <-ctx.Done():
		return "", errors.New("took too long")
	}
}

// find returns the run f belongs to, or nil if it has ended.
func (m *Manager) find(f Ref) *running {
	m.mu.Lock()
	r := m.all[f.Plugin]
	m.mu.Unlock()
	if r == nil || r.id != f.instance || r.status().State != Running {
		return nil
	}
	return r
}

// Live reports whether the run f belongs to is still going.
func (m *Manager) Live(f Ref) bool { return m.find(f) != nil }

// May reports whether the plugin that is running has a permission now.
func (m *Manager) May(f Ref, perm string) bool {
	r := m.find(f)
	return r != nil && m.grants.Allowed(r.p.Manifest, perm)
}

// Status returns the state of a plugin that was started, and false for any other.
func (m *Manager) Status(name string) (Status, bool) {
	m.mu.Lock()
	r := m.all[name]
	m.mu.Unlock()
	if r == nil {
		return Status{}, false
	}
	return r.status(), true
}

// Log returns the last lines about a plugin, oldest first. What it printed itself starts with
// "> ", so it can't pass for the app.
func (m *Manager) Log(name string) []string {
	m.mu.Lock()
	r := m.all[name]
	m.mu.Unlock()
	if r == nil {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]string, len(r.log))
	for i, row := range r.log {
		out[i] = row.text
	}
	return out
}

func (r *running) status() Status {
	r.mu.Lock()
	defer r.mu.Unlock()
	return Status{Manifest: r.p.Manifest, State: r.state, Reason: r.reason, Instance: r.id}
}

func (r *running) logf(format string, args ...any) {
	r.addLog(logRow{text: fmt.Sprintf(format, args...)})
}

func (r *running) addLog(row logRow) {
	row.text = text.CleanLine(short(row.text))
	if row.printed {
		row.text = "> " + row.text
	}
	row.text = time.Now().Format("15:04:05 ") + row.text
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.log) >= maxLogRows { // printing a lot must not push out what the app noted
		i := slices.IndexFunc(r.log, func(l logRow) bool { return l.printed })
		r.log = slices.Delete(r.log, max(i, 0), max(i, 0)+1)
	}
	r.log = append(r.log, row)
}

// run is the plugin's whole life: start the process, do the jobs, clean up.
func (r *running) run() {
	r.m.change()
	err := r.serve()
	stopped := r.ctx.Err() != nil // by the user or because the app quits
	r.cancel()
	r.mu.Lock()
	r.state = Off
	if !stopped {
		reason, _, _ := strings.Cut(err.Error(), "\nstack traceback:")
		if len(reason) > maxReason {
			reason = reason[:maxReason] + "…"
		}
		r.state, r.reason = Failed, text.CleanLine(reason)
	}
	r.mu.Unlock()
	if !stopped {
		r.logf("stopped: %v", err)
	}
	close(r.done)
	r.m.change()
}

func (r *running) serve() (err error) {
	cmd := Command(r.ctx, r.m.exe)
	errOut := &head{}
	cmd.Stderr = errOut
	in, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	conn := NewConn(out, in)
	msgs := make(chan Message)
	quit := make(chan struct{})
	var readErr error
	go func() {
		defer close(msgs)
		for {
			var m Message
			if m, readErr = conn.Read(); readErr != nil {
				return
			}
			select {
			case msgs <- m:
			case <-quit:
				return
			}
		}
	}()
	defer func() {
		close(quit)
		died := errors.Is(err, io.EOF)
		if !died {
			_ = cmd.Process.Kill()
		}
		in.Close()
		for range msgs { // Wait closes the pipe, so the reader has to be done with it
		}
		werr := cmd.Wait()
		if died {
			err = why(werr, errOut.String())
		}
	}()

	l := &limiter{}
	failures := 0
	for {
		var j job
		select {
		case j = <-r.urgent:
		default:
			select {
			case <-r.ctx.Done():
				return r.ctx.Err()
			case m, ok := <-msgs:
				if !ok {
					return readErr
				}
				return fmt.Errorf("sent %q without being asked", m.Type)
			case j = <-r.urgent:
			case j = <-r.jobs:
			}
		}
		res, err := r.do(conn, msgs, &readErr, l, j)
		if j.done != nil {
			close(j.done)
		}
		if j.result != nil && err == nil {
			j.result <- res
		}
		luaErr := res.Error
		switch {
		case err != nil:
			return err
		case luaErr == "":
			failures = 0
			continue
		case j.msg.Type == "load":
			return errors.New(luaErr)
		}
		r.logf("error: %s", luaErr)
		if failures++; failures >= maxErrors {
			return fmt.Errorf("failed %d times in a row, last: %s", failures, luaErr)
		}
	}
}

// do sends one job and answers what the plugin asks until it is finished. An Error in res
// is a mistake in the plugin's code; err means the process can't go on.
func (r *running) do(conn *Conn, msgs <-chan Message, readErr *error, l *limiter, j job) (res Message, err error) {
	ctx, cancel := context.WithTimeout(r.ctx, r.m.limit)
	defer cancel()
	late := func() error {
		if r.ctx.Err() != nil {
			return r.ctx.Err()
		}
		return fmt.Errorf("didn't finish within %s", r.m.limit)
	}
	j.msg.ID = 1
	if err := conn.Write(j.msg); err != nil {
		if errors.Is(err, errTooLong) {
			return Message{Error: err.Error()}, nil
		}
		return res, io.EOF // the process is gone; its exit says why
	}
	for {
		var m Message
		select {
		case <-ctx.Done():
			return res, late()
		case got, ok := <-msgs:
			if !ok {
				return res, *readErr
			}
			m = got
		}
		if m.Type == "result" {
			return m, nil
		}
		if l.wait(ctx) != nil {
			return res, late()
		}
		switch m.Type {
		case "log":
			r.addLog(logRow{text: m.Name, printed: true})
		case "ask":
			a := r.answer(ctx, Call{Plugin: r.p.Name, Action: j.action, Args: m.Args, instance: r.id}, m.Name)
			if ctx.Err() != nil {
				return res, late()
			}
			a.Type, a.ID = "answer", m.ID
			err := conn.Write(a)
			if errors.Is(err, errTooLong) {
				err = conn.Write(Message{Type: "answer", ID: m.ID, Error: err.Error()})
			}
			if err != nil {
				return res, io.EOF
			}
		default:
			return res, fmt.Errorf("sent an unexpected %q", m.Type)
		}
	}
}

// answer runs one API function if the plugin may use it.
func (r *running) answer(ctx context.Context, c Call, name string) (a Message) {
	defer func() { // a bug in one of our functions, set off by odd arguments
		if p := recover(); p != nil {
			r.logf("bug in vimsapp, in %s: %v", name, p)
			a = Message{Error: "a bug in vimsapp"}
		}
	}()
	f, ok := r.m.funcs[name]
	if !ok {
		return Message{Error: "there is no such function"}
	}
	perm, err := f.Perm(c)
	if err != nil {
		return Message{Error: err.Error()}
	}
	if perm != "" && !r.m.grants.Allowed(r.p.Manifest, perm) {
		r.logf("refused %s, needs the permission %s", name, perm)
		return Message{Error: "needs the permission " + perm}
	}
	v, err := f.Do(ctx, c)
	if err != nil {
		return Message{Error: err.Error()}
	}
	if v == nil {
		return Message{}
	}
	b, err := json.Marshal(v)
	if err != nil {
		return Message{Error: err.Error()}
	}
	return Message{Args: []json.RawMessage{b}}
}

// why puts the end of a process in words. Exit code 3 is the watchdog, whose last line is the
// reason; after a crash, the line that says so comes first and a long trace follows.
func why(werr error, stderr string) error {
	var exit *exec.ExitError
	if errors.As(werr, &exit) && exit.ExitCode() != 3 {
		for line := range strings.Lines(stderr) {
			line = strings.TrimSpace(line)
			switch {
			case strings.Contains(line, "out of memory"), strings.Contains(line, "cannot allocate memory"),
				strings.Contains(line, "failed to allocate"), strings.Contains(line, "address space collisions"), // the race detector
				strings.Contains(line, "stack overflow"):
				return errors.New("used too much memory")
			case strings.HasPrefix(line, "fatal error: "), strings.HasPrefix(line, "panic: "):
				return fmt.Errorf("crashed: %s", line)
			}
		}
		return fmt.Errorf("crashed: %v", werr)
	}
	stderr = strings.TrimSpace(stderr)
	if stderr == "" {
		return errors.New("the process ended by itself")
	}
	return errors.New(stderr[strings.LastIndexByte(stderr, '\n')+1:])
}

// head keeps the beginning of what a process writes to stderr.
type head struct{ b []byte }

func (h *head) Write(p []byte) (int, error) {
	h.b = append(h.b, p[:min(len(p), 4096-len(h.b))]...)
	return len(p), nil
}

func (h *head) String() string { return string(h.b) }

// limiter lets askRate things through a second, with as many saved up.
type limiter struct{ next time.Time }

func (l *limiter) wait(ctx context.Context) error {
	now := time.Now()
	if full := now.Add(-time.Second); l.next.Before(full) {
		l.next = full
	}
	l.next = l.next.Add(time.Second / askRate)
	d := l.next.Sub(now)
	if d <= 0 {
		return nil
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}
