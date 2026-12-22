package plugin

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/ls30378/vimsapp/internal/text"
)

const (
	mprisPrefix = "org.mpris.MediaPlayer2." // of the names media players have on the D-Bus
	maxPlayers  = 10
	maxTitle    = 300         // characters
	playerLimit = time.Second // for one player to answer
)

// player is what vimsapp.media() tells of a media player.
type player struct {
	Player string `json:"player"` // such as spotify or chromium
	State  string `json:"state"`  // playing, paused or stopped
	Title  string `json:"title"`
	Artist string `json:"artist"`
}

// media is vimsapp.media(): the media players that are running. It asks through busctl, which
// comes with systemd, and only reads.
func media(parent context.Context, c Call) ([]player, error) {
	if err := c.Decode(); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(parent, outsideLimit)
	defer cancel()
	out, errOut, code, err := execute(ctx, playerLimit, "busctl", "--user", "--json=short", "call",
		"org.freedesktop.DBus", "/org/freedesktop/DBus", "org.freedesktop.DBus", "ListNames")
	if err != nil {
		return nil, err
	}
	var names struct{ Data [][]string }
	if code != 0 || json.Unmarshal(out, &names) != nil || len(names.Data) != 1 {
		return nil, errors.New("can't ask for media players: " + text.CleanLine(short(string(errOut))))
	}
	players, asked := []player{}, 0
	for _, name := range names.Data[0] {
		short, ok := strings.CutPrefix(name, mprisPrefix)
		if !ok || asked >= maxPlayers {
			continue
		}
		asked++
		out, _, code, err := execute(ctx, playerLimit, "busctl", "--user", "--json=short", "get-property",
			name, "/org/mpris/MediaPlayer2", "org.mpris.MediaPlayer2.Player", "PlaybackStatus", "Metadata")
		if parent.Err() != nil {
			return nil, parent.Err()
		}
		if ctx.Err() != nil {
			break // several hang; tell of the others
		}
		if err != nil || code != 0 {
			continue // it has just ended, or hangs
		}
		if p, ok := parsePlayer(out); ok {
			p.Player, _, _ = strings.Cut(short, ".") // without .instance123
			players = append(players, p)
		}
	}
	return players, nil
}

// parsePlayer reads busctl's two lines: the state and what is playing.
func parsePlayer(out []byte) (p player, ok bool) {
	var state struct{ Data string }
	var meta struct {
		Data map[string]struct{ Data any }
	}
	d := json.NewDecoder(bytes.NewReader(out))
	if d.Decode(&state) != nil || d.Decode(&meta) != nil {
		return p, false
	}
	p.State = strings.ToLower(state.Data)
	if p.State != "playing" && p.State != "paused" {
		p.State = "stopped"
	}
	p.Title, p.Artist = words(meta.Data["xesam:title"].Data), words(meta.Data["xesam:artist"].Data)
	return p, true
}

// words is a text, or a list of them with commas; some players send the one for the other.
func words(v any) string {
	var all []string
	switch v := v.(type) {
	case string:
		all = []string{v}
	case []any:
		for _, x := range v {
			if s, ok := x.(string); ok && s != "" {
				all = append(all, s)
			}
		}
	}
	r := []rune(text.CleanLine(strings.Join(all, ", ")))
	return string(r[:min(len(r), maxTitle)])
}
