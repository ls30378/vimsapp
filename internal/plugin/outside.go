package plugin

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os/exec"
	"slices"
	"strings"
	"syscall"
	"time"
	"unicode"
)

// What plugins can reach outside vimsapp: programs and the network.

const (
	outsideLimit = 8 * time.Second // for one call; shorter than the time a plugin has to send after a key
	maxOutput    = 512 << 10       // bytes a program may write to stdout, and to stderr
	maxBody      = 1 << 20         // bytes of an answer from the network
)

// Outside are vimsapp.run, fetch and media, and vimsapp.json for what they return.
func Outside() map[string]Func {
	client := newClient(dialPublic, nil)
	return map[string]Func{
		"run":         {runPerm, run},
		"fetch":       {fetchPerm, func(ctx context.Context, c Call) (any, error) { return fetch(ctx, client, c) }},
		"media":       {Need("media.read"), func(ctx context.Context, c Call) (any, error) { return media(ctx, c) }},
		"json.decode": {Free, jsonDecode},
		"json.encode": {Free, jsonEncode},
	}
}

func runArgs(c Call) ([]string, error) {
	args := make([]string, len(c.Args))
	to := make([]any, len(args))
	for i := range args {
		to[i] = &args[i]
	}
	if err := c.Decode(to...); err != nil {
		return nil, err
	}
	if len(args) == 0 || !programRE.MatchString(args[0]) {
		return nil, errors.New("needs the name of a program, without a path, and then its arguments")
	}
	return args, nil
}

func runPerm(c Call) (string, error) {
	args, err := runArgs(c)
	if err != nil {
		return "", err
	}
	return "run:" + args[0], nil
}

// run is vimsapp.run(program, argument, ...). There is no shell, so nothing in an argument is
// special. A program that fails is not an error: the plugin gets its exit code.
func run(ctx context.Context, c Call) (any, error) {
	args, err := runArgs(c)
	if err != nil {
		return nil, err
	}
	out, errOut, code, err := execute(ctx, outsideLimit, args[0], args[1:]...)
	if err != nil {
		return nil, err
	}
	return map[string]any{"code": code, "out": string(out), "err": string(errOut)}, nil
}

func execute(ctx context.Context, limit time.Duration, name string, args ...string) (out, errOut []byte, code int, err error) {
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	if err := ownSession(cmd); err != nil {
		return nil, nil, 0, err
	}
	killed, kill := false, cmd.Cancel // it may also end by itself just before ctx is done
	cmd.Cancel = func() error { killed = true; return kill() }
	cmd.Dir = "/"                   // the same wherever vimsapp was started
	cmd.WaitDelay = time.Second / 2 // for what it started and left running, with our pipes open
	o, e := &capped{stop: cancel}, &capped{stop: cancel}
	cmd.Stdout, cmd.Stderr = o, e
	err = cmd.Run()
	var exit *exec.ExitError
	switch {
	case o.over || e.over:
		return nil, nil, 0, fmt.Errorf("%s wrote more than %d KB", name, maxOutput>>10)
	case killed && errors.Is(ctx.Err(), context.DeadlineExceeded):
		return nil, nil, 0, fmt.Errorf("%s took longer than %s", name, limit)
	case killed:
		return nil, nil, 0, ctx.Err()
	case errors.Is(err, exec.ErrNotFound):
		return nil, nil, 0, fmt.Errorf("%s is not installed", name)
	case errors.As(err, &exit):
		return o.buf.Bytes(), e.buf.Bytes(), exit.ExitCode(), nil
	case err != nil && !errors.Is(err, exec.ErrWaitDelay):
		return nil, nil, 0, err
	}
	return o.buf.Bytes(), e.buf.Bytes(), 0, nil
}

// capped keeps up to maxOutput bytes, and stops the program at more. Its buffer isn't embedded:
// io.Copy would then read straight into it, around the limit.
type capped struct {
	buf  bytes.Buffer
	over bool
	stop func()
}

func (c *capped) Write(p []byte) (int, error) {
	if c.buf.Len()+len(p) > maxOutput {
		c.over = true
		c.stop()
		return 0, errors.New("too much output")
	}
	return c.buf.Write(p)
}

type fetchOptions struct {
	Method  string            `json:"method"`
	Headers map[string]string `json:"headers"`
	Body    string            `json:"body"`
}

func fetchArgs(c Call) (u *url.URL, o fetchOptions, err error) {
	var raw string
	if err = c.Decode(&raw, &o); err != nil {
		return nil, o, err
	}
	if o.Method == "" {
		o.Method = http.MethodGet
	}
	if !slices.Contains([]string{"GET", "HEAD", "POST", "PUT", "PATCH", "DELETE"}, o.Method) {
		return nil, o, errors.New("the method can be GET, HEAD, POST, PUT, PATCH or DELETE")
	}
	if u, err = url.Parse(raw); err != nil {
		return nil, o, errors.New("that is not an address")
	}
	return u, o, checkURL(u)
}

func checkURL(u *url.URL) error {
	if strings.ContainsFunc(u.Host, func(r rune) bool { return r > unicode.MaxASCII }) {
		// lower case and what net/http makes of such a name can be two different hosts
		return errors.New("write the host with a-z only, as in xn--…")
	}
	if u.Scheme != "https" || u.User != nil || u.Host == "" || (u.Port() != "" && u.Port() != "443") {
		return errors.New("the address has to start with https:// and a host, without a port or password")
	}
	return nil
}

func fetchPerm(c Call) (string, error) {
	u, _, err := fetchArgs(c)
	if err != nil {
		return "", err
	}
	return "net:" + strings.ToLower(u.Hostname()), nil
}

// fetch is vimsapp.fetch(url, {method =, headers =, body =}). Any answer of the server is a
// result, also one that says no.
func fetch(ctx context.Context, client *http.Client, c Call) (any, error) {
	u, o, err := fetchArgs(c)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, outsideLimit)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, o.Method, u.String(), strings.NewReader(o.Body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "vimsapp")
	for k, v := range o.Headers {
		req.Header.Set(k, v)
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fetchError(ctx, err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBody+1))
	if err != nil {
		return nil, fetchError(ctx, err)
	}
	if len(body) > maxBody {
		return nil, fmt.Errorf("the answer is larger than %d MB", maxBody>>20)
	}
	return map[string]any{"status": resp.StatusCode, "body": string(body)}, nil
}

func fetchError(ctx context.Context, err error) error {
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return fmt.Errorf("took longer than %s", outsideLimit)
	}
	var u *url.Error // it repeats the address, which may hold a key that shouldn't be in the log
	if errors.As(err, &u) {
		return u.Err
	}
	return err
}

type dialFunc func(ctx context.Context, network, addr string) (net.Conn, error)

// newClient is a client that stays on the host it was sent to, and keeps no cookies.
func newClient(dial dialFunc, t *http.Transport) *http.Client {
	if t == nil {
		t = &http.Transport{}
	}
	t.Proxy = nil // a proxy would do the dialling, where the address can't be checked
	t.DialContext = dial
	t.ForceAttemptHTTP2 = true
	t.MaxResponseHeaderBytes = 64 << 10
	t.IdleConnTimeout = 30 * time.Second
	return &http.Client{Transport: t, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if err := checkURL(req.URL); err != nil || !strings.EqualFold(req.URL.Hostname(), via[0].URL.Hostname()) {
			return errors.New("the server sent the request on to another host, which isn't approved")
		}
		if len(via) >= 5 {
			return errors.New("the server sent the request on too many times")
		}
		return nil
	}}
}

// dialPublic connects only to addresses on the internet. It checks the address that is really
// used, as any name can lead to this computer or the network at home.
func dialPublic(ctx context.Context, network, addr string) (net.Conn, error) {
	d := net.Dialer{Control: func(_, address string, _ syscall.RawConn) error {
		ap, err := netip.ParseAddrPort(address)
		if err != nil {
			return err
		}
		if !public(ap.Addr()) {
			return errors.New("the host is on this computer or a local network")
		}
		return nil
	}}
	return d.DialContext(ctx, network, addr)
}

var (
	// notPublic are the blocks for special use among the addresses that look public
	notPublic = prefixes("0.0.0.0/8", "10.0.0.0/8", "100.64.0.0/10", "127.0.0.0/8", "169.254.0.0/16", "172.16.0.0/12", "192.0.0.0/24",
		"192.0.2.0/24", "192.88.99.0/24", "192.168.0.0/16", "198.18.0.0/15", "198.51.100.0/24", "203.0.113.0/24", "224.0.0.0/3",
		"2001::/23", "2001:db8::/32", "2002::/16", "3fff::/20")
	internet6 = netip.MustParsePrefix("2000::/3")
	nat64     = netip.MustParsePrefix("64:ff9b::/96") // an IPv4 address in its last 4 bytes
)

func prefixes(all ...string) []netip.Prefix {
	out := make([]netip.Prefix, len(all))
	for i, s := range all {
		out[i] = netip.MustParsePrefix(s)
	}
	return out
}

func public(a netip.Addr) bool {
	a = a.Unmap().WithZone("")
	if nat64.Contains(a) {
		b := a.As16()
		a = netip.AddrFrom4([4]byte(b[12:]))
	}
	if a.Is6() && !internet6.Contains(a) {
		return false
	}
	return a.IsValid() && !slices.ContainsFunc(notPublic, func(p netip.Prefix) bool { return p.Contains(a) })
}

// jsonDecode is vimsapp.json.decode(text).
func jsonDecode(_ context.Context, c Call) (any, error) {
	var s string
	if err := c.Decode(&s); err != nil {
		return nil, err
	}
	if !json.Valid([]byte(s)) {
		return nil, errors.New("that is not JSON")
	}
	return json.RawMessage(s), nil
}

// jsonEncode is vimsapp.json.encode(value). An empty table becomes {}.
func jsonEncode(_ context.Context, c Call) (any, error) {
	if len(c.Args) != 1 {
		return nil, errors.New("takes one value")
	}
	return string(c.Args[0]), nil
}
