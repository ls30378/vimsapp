package main

import (
	"fmt"
	"io"
	"path/filepath"

	"github.com/ls30378/vimsapp/internal/store"
)

const cacheFile = "messages.db" // in the data folder

// printUnread writes the number of chats with unread messages, as in the status bar, whether or not a vimsapp is running.
func printUnread(w io.Writer, dataDir string) error {
	n, err := store.UnreadChats(filepath.Join(dataDir, cacheFile))
	if err != nil {
		return fmt.Errorf("unread count: %w", err)
	}
	_, err = fmt.Fprintln(w, n)
	return err
}
