// Package plugin runs Lua plugins. Each plugin has a process of its own, because some Lua
// operations can't be interrupted and a process can always be ended. The app decides what a
// plugin may do; the plugin's process can only ask.
package plugin

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sync"
)

// Message is one line of JSON between the app and a plugin's process.
//
//	app -> plugin  load    Files: the plugin's Lua files; runs init.lua
//	app -> plugin  call    Fn: a function the plugin passed in an ask; Args
//	plugin -> app  result  ends a load or call with the same ID; Error if it failed. Args holds
//	                       what the function returned, if that is a text
//	plugin -> app  ask     Name: an API function such as "status.set"; Args
//	app -> plugin  answer  to the ask with the same ID; Args holds the results, or Error
//	plugin -> app  log     Name: the text
//
// The app sends one load or call at a time and waits for its result. A Lua function inside
// Args is sent as {"$fn": number}, the number to use in a later call.
type Message struct {
	Type  string            `json:"type"`
	ID    int64             `json:"id,omitempty"`
	Name  string            `json:"name,omitempty"`
	Fn    int               `json:"fn,omitempty"`
	Args  []json.RawMessage `json:"args,omitempty"`
	Files map[string]string `json:"files,omitempty"`
	Error string            `json:"error,omitempty"`
}

// maxLine is the longest message in either direction. It has to hold a plugin's files.
const maxLine = 4 << 20

var errTooLong = errors.New("too much data in one message")

// Conn reads and writes messages. One goroutine may read while others write.
type Conn struct {
	r  *bufio.Scanner
	mu sync.Mutex
	w  io.Writer
}

func NewConn(r io.Reader, w io.Writer) *Conn {
	s := bufio.NewScanner(r)
	s.Buffer(make([]byte, 0, 4096), maxLine)
	s.Split(func(b []byte, eof bool) (int, []byte, error) {
		if eof && bytes.IndexByte(b, '\n') < 0 {
			return len(b), nil, nil // the other side died in the middle of a line
		}
		return bufio.ScanLines(b, eof)
	})
	return &Conn{r: s, w: w}
}

// Read returns the next message, or io.EOF when the other side is gone.
func (c *Conn) Read() (Message, error) {
	var m Message
	if !c.r.Scan() {
		if err := c.r.Err(); err != nil {
			return m, err
		}
		return m, io.EOF
	}
	if err := json.Unmarshal(c.r.Bytes(), &m); err != nil {
		return m, fmt.Errorf("bad message: %w", err)
	}
	return m, nil
}

func (c *Conn) Write(m Message) error {
	b, err := json.Marshal(m)
	if err != nil {
		return err
	}
	if len(b)+1 >= maxLine {
		return errTooLong
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	_, err = c.w.Write(append(b, '\n'))
	return err
}
