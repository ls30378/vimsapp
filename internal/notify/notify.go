// Package notify shows desktop notifications through notify-send.
package notify

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// AlertFile, in the data folder, holds when vimsapp last drew attention to a new message, in
// seconds since 1970. Status bars read it to blink.
const AlertFile = "alert"

// Mark notes in the data folder that a new message came just now.
func Mark(dir string) error {
	now := strconv.FormatInt(time.Now().Unix(), 10)
	return os.WriteFile(filepath.Join(dir, AlertFile), []byte(now+"\n"), 0o600)
}

// maxBody is how many characters of a message a notification shows.
const maxBody = 200

// Message is the title and body of the notification for a message in a chat.
func Message(chat string, group bool, sender, text string) (title, body string) {
	if group {
		return chat, sender + ": " + text
	}
	return chat, text
}

// Send shows a desktop notification. If that isn't possible it rings the terminal bell
// instead, which most terminals turn into an "urgent" window, and returns why.
func Send(title, body string) error {
	err := Show(title, body)
	if err != nil {
		_, _ = os.Stdout.WriteString("\a")
	}
	return err
}

// Show shows a desktop notification, or returns why it can't. It needs no terminal.
func Show(title, body string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "notify-send", args(title, body)...).CombinedOutput()
	if err == nil {
		return nil
	}
	switch {
	case errors.Is(err, exec.ErrNotFound):
		return errors.New("notify-send is not installed")
	case strings.Contains(string(out), "ServiceUnknown"):
		return errors.New("no notification service is running (dunst, for example)")
	}
	return fmt.Errorf("notify-send: %w", err)
}

// args builds the notify-send command line. Message text comes from other people: "--" stops
// it from being read as options, and escape stops it from being read as markup.
func args(title, body string) []string {
	return []string{"--app-name=vimsapp", "--category=im.received", "--", title, escape(shorten(body))}
}

func shorten(s string) string {
	r := []rune(s)
	if len(r) <= maxBody {
		return s
	}
	return string(r[:maxBody-1]) + "…"
}

// escape makes a body show literally: notification services read it as markup, and
// notify-send itself expands backslash sequences such as \n.
var escape = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `\`, `\\`).Replace
