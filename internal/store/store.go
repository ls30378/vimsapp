// Package store is the local SQLite cache of messages and chats. whatsmeow keeps no
// message history, so without it the TUI would start empty on every launch.
package store

import (
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"os"
	"strings"
	"time"

	"github.com/ls30378/vimsapp/internal/text"

	_ "modernc.org/sqlite"
)

// Msg is one chat message as the TUI shows it.
type Msg struct {
	Chat       string
	ID         string
	Sender     string
	SenderName string
	FromMe     bool
	TS         time.Time
	Text       string
	Status     Status // of a message of mine
}

// Status is how far a message of mine got. It only ever moves up.
type Status int

const (
	Unknown Status = iota
	Sent
	Delivered
	Read
)

// Chat is a conversation with its most recent messages.
type Chat struct {
	JID     string
	Name    string
	Group   bool
	Unread  int
	Last    time.Time
	Msgs    []Msg
	Members []string
}

// Store keeps a local copy of messages and chat names. whatsmeow does not store
// message history, so without this the TUI would start empty on every launch.
type Store struct{ db *sql.DB }

const schema = `
CREATE TABLE IF NOT EXISTS messages (
	chat TEXT NOT NULL, id TEXT NOT NULL, sender TEXT, sender_name TEXT,
	from_me INTEGER NOT NULL DEFAULT 0, ts INTEGER NOT NULL, text TEXT NOT NULL,
	PRIMARY KEY (chat, id)
);
CREATE INDEX IF NOT EXISTS messages_chat_ts ON messages (chat, ts);
CREATE TABLE IF NOT EXISTS chats (
	jid TEXT PRIMARY KEY, name TEXT NOT NULL DEFAULT '', unread INTEGER NOT NULL DEFAULT 0,
	is_group INTEGER NOT NULL DEFAULT 0
);`

func Open(path string) (*Store, error) {
	db, err := sql.Open("sqlite", "file:"+path+"?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)")
	if err != nil {
		return nil, err
	}
	if _, err := db.Exec(schema); err != nil {
		return nil, err
	}
	if err := addStatus(db); err != nil {
		db.Close()
		return nil, fmt.Errorf("update the message cache: %w", err)
	}
	return &Store{db: db}, nil
}

// addStatus upgrades a cache made before ticks were shown. Its messages stay, as Unknown.
func addStatus(db *sql.DB) error {
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM pragma_table_info('messages') WHERE name = 'status'`).Scan(&n); err != nil || n > 0 {
		return err
	}
	_, err := db.Exec(`ALTER TABLE messages ADD COLUMN status INTEGER NOT NULL DEFAULT 0`)
	if err != nil && strings.Contains(err.Error(), "duplicate column") {
		return nil // another vimsapp starting at the same time was faster
	}
	return err
}

func (s *Store) Close() error { return s.db.Close() }

// SaveMsgs stores messages it doesn't have yet and returns how many were new.
func (s *Store) SaveMsgs(msgs []Msg) (int, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return 0, err
	}
	stmt, err := tx.Prepare(`INSERT OR IGNORE INTO messages (chat, id, sender, sender_name, from_me, ts, text, status) VALUES (?,?,?,?,?,?,?,?)`)
	if err != nil {
		tx.Rollback()
		return 0, err
	}
	defer stmt.Close()
	added := 0
	for _, m := range msgs {
		res, err := stmt.Exec(m.Chat, m.ID, m.Sender, m.SenderName, m.FromMe, m.TS.Unix(), m.Text, m.Status)
		if err != nil {
			tx.Rollback()
			return 0, err
		}
		if n, _ := res.RowsAffected(); n > 0 {
			added++
		}
	}
	return added, tx.Commit()
}

// SetStatus raises the status of messages of mine and returns the IDs it doesn't have.
func (s *Store) SetStatus(chat string, ids []string, status Status) (missing []string, err error) {
	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	for _, id := range ids {
		res, err := tx.Exec(`UPDATE messages SET status = MAX(status, ?) WHERE chat = ? AND id = ? AND from_me = 1`, status, chat, id)
		if err != nil {
			return nil, err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			missing = append(missing, id)
		}
	}
	return missing, tx.Commit()
}

// MsgStatus returns the stored status of a message (Unknown for one it doesn't have).
func (s *Store) MsgStatus(chat, id string) (Status, error) {
	var st Status
	err := s.db.QueryRow(`SELECT status FROM messages WHERE chat = ? AND id = ?`, chat, id).Scan(&st)
	if errors.Is(err, sql.ErrNoRows) {
		return Unknown, nil
	}
	return st, err
}

// SetChat records a chat's name (an empty name keeps the stored one).
func (s *Store) SetChat(jid, name string, group bool) error {
	_, err := s.db.Exec(`INSERT INTO chats (jid, name, is_group) VALUES (?,?,?)
		ON CONFLICT(jid) DO UPDATE SET name = CASE WHEN excluded.name <> '' THEN excluded.name ELSE chats.name END,
		is_group = excluded.is_group`, jid, name, group)
	return err
}

// ChatName returns the name a chat was last stored with ("" if there is none).
func (s *Store) ChatName(jid string) (string, error) {
	var name string
	err := s.db.QueryRow(`SELECT name FROM chats WHERE jid = ?`, jid).Scan(&name)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return text.CleanLine(name), err
}

func (s *Store) SetUnread(jid string, n int) error {
	_, err := s.db.Exec(`INSERT INTO chats (jid, unread) VALUES (?,?) ON CONFLICT(jid) DO UPDATE SET unread = excluded.unread`, jid, n)
	return err
}

func (s *Store) AddUnread(jid string) error {
	_, err := s.db.Exec(`INSERT INTO chats (jid, unread) VALUES (?,1) ON CONFLICT(jid) DO UPDATE SET unread = chats.unread + 1`, jid)
	return err
}

// ReadTo lowers a chat's unread count after the newest of these messages was read on another
// device: what came later stays unread. It returns the count, and false if it knows none of the
// messages, or not the chat.
func (s *Store) ReadTo(chat string, ids []string) (unread int, ok bool, err error) {
	var ts, row int64
	for _, id := range ids {
		var t, r int64
		err := s.db.QueryRow(`SELECT ts, rowid FROM messages WHERE chat = ? AND id = ?`, chat, id).Scan(&t, &r)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return 0, false, err
		}
		if !ok || t > ts || t == ts && r > row {
			ts, row, ok = t, r, true
		}
	}
	if !ok {
		return 0, false, nil
	}
	return s.lowerUnread(chat, ts, row)
}

// ReadUntil is ReadTo for everything up to a time.
func (s *Store) ReadUntil(chat string, t time.Time) (unread int, ok bool, err error) {
	return s.lowerUnread(chat, t.Unix(), math.MaxInt64)
}

// lowerUnread is one statement, so that a message stored meanwhile can't be lost from the count.
func (s *Store) lowerUnread(chat string, ts, row int64) (unread int, ok bool, err error) {
	err = s.db.QueryRow(`UPDATE chats SET unread = MIN(unread,
		(SELECT COUNT(*) FROM messages WHERE chat = chats.jid AND from_me = 0 AND (ts, rowid) > (?, ?)))
		WHERE jid = ? RETURNING unread`, ts, row, chat).Scan(&unread)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, false, nil
	}
	return unread, err == nil, err
}

// Unread returns a chat's stored unread count (0 for a chat it doesn't know).
func (s *Store) Unread(jid string) (int, error) {
	var n int
	err := s.db.QueryRow(`SELECT unread FROM chats WHERE jid = ?`, jid).Scan(&n)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	return n, err
}

// TotalUnread adds up the unread counts of the chats in the cache at path, which another vimsapp
// may be using: it only reads. Without a cache there is nothing unread.
func TotalUnread(path string) (int, error) {
	if _, err := os.Stat(path); errors.Is(err, fs.ErrNotExist) {
		return 0, nil
	}
	db, err := sql.Open("sqlite", "file:"+path+"?mode=ro&_pragma=busy_timeout(5000)")
	if err != nil {
		return 0, err
	}
	defer db.Close()
	var n int
	// a chat without messages isn't in the chat list, so its count can't be seen or cleared there
	err = db.QueryRow(`SELECT COALESCE(SUM(unread), 0) FROM chats WHERE EXISTS (SELECT 1 FROM messages WHERE chat = chats.jid)`).Scan(&n)
	return n, err
}

// LoadChatMsgs returns a chat's last limit messages, oldest first.
func (s *Store) LoadChatMsgs(chat string, limit int) ([]Msg, error) {
	rows, err := s.db.Query(`SELECT id, sender, sender_name, from_me, ts, text, status FROM (
		SELECT rowid AS rid, * FROM messages WHERE chat = ? ORDER BY ts DESC, rowid DESC LIMIT ?
	) ORDER BY ts, rid`, chat, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Msg
	for rows.Next() {
		m := Msg{Chat: chat}
		var ts int64
		var sender, senderName sql.NullString
		if err := rows.Scan(&m.ID, &sender, &senderName, &m.FromMe, &ts, &m.Text, &m.Status); err != nil {
			return nil, err
		}
		m.Sender, m.SenderName, m.TS = sender.String, text.CleanLine(senderName.String), time.Unix(ts, 0)
		m.Text = text.Clean(m.Text)
		out = append(out, m)
	}
	return out, rows.Err()
}

// LoadChats returns every chat that has messages, with its last perChat messages, oldest first.
func (s *Store) LoadChats(perChat int) ([]*Chat, error) {
	chats := map[string]*Chat{}
	rows, err := s.db.Query(`SELECT chat, id, sender, sender_name, from_me, ts, text, status FROM (
		SELECT rowid AS rid, *, ROW_NUMBER() OVER (PARTITION BY chat ORDER BY ts DESC, rowid DESC) AS rn FROM messages
	) WHERE rn <= ? ORDER BY ts, rid`, perChat)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var m Msg
		var ts int64
		var sender, senderName sql.NullString
		if err := rows.Scan(&m.Chat, &m.ID, &sender, &senderName, &m.FromMe, &ts, &m.Text, &m.Status); err != nil {
			return nil, err
		}
		m.Sender, m.SenderName, m.TS = sender.String, text.CleanLine(senderName.String), time.Unix(ts, 0)
		m.Text = text.Clean(m.Text)
		c := chats[m.Chat]
		if c == nil {
			c = &Chat{JID: m.Chat}
			chats[m.Chat] = c
		}
		c.Msgs = append(c.Msgs, m)
		c.Last = m.TS
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	meta, err := s.db.Query(`SELECT jid, name, unread, is_group FROM chats`)
	if err != nil {
		return nil, err
	}
	defer meta.Close()
	for meta.Next() {
		var jid, name string
		var unread int
		var group bool
		if err := meta.Scan(&jid, &name, &unread, &group); err != nil {
			return nil, err
		}
		if c := chats[jid]; c != nil {
			c.Name, c.Unread, c.Group = text.CleanLine(name), unread, group
		}
	}
	out := make([]*Chat, 0, len(chats))
	for _, c := range chats {
		out = append(out, c)
	}
	return out, meta.Err()
}
