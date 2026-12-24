package ui

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/ls30378/vimsapp/internal/attach"
	"github.com/ls30378/vimsapp/internal/text"
	"github.com/ls30378/vimsapp/internal/whatsapp"
)

// outFile is a file on its way out. It keeps the chat it was meant for, whatever is open since.
type outFile struct {
	chat    string
	file    attach.File
	caption string
}

// attachFiles adds dropped files to the open chat's message; Enter sends them. If some can't be
// sent, the others are still added.
func (m *model) attachFiles(paths []string) tea.Cmd {
	if m.openJID == "" {
		m.status = "open a chat first, then drop the file"
		return nil
	}
	var files []attach.File
	refused := ""
	for _, path := range paths {
		f, err := attach.Check(path)
		if err == nil {
			files = append(files, f)
		} else if refused == "" {
			refused = "can't attach: " + text.CleanLine(err.Error())
		}
	}
	if len(files) == 0 {
		m.status = refused
		return nil
	}
	var cmd tea.Cmd
	if m.focusOn != "chat" {
		cmd = m.openChat(m.openJID) // the chat named on the input box, not the one selected in the list
	}
	m.files = append(m.files, files...)
	m.mode, m.status, m.help = "INSERT", refused, false
	return cmd
}

// sendFiles sends the attached files in order, the typed text as the first one's caption.
func (m *model) sendFiles(typed string) tea.Cmd {
	chat, files := m.openJID, m.files
	m.draft, m.files, m.scroll, m.emoMatches, m.emoClosed = nil, nil, 0, nil, -1
	var cmds []tea.Cmd
	if typed != "" && !files[0].Kind.HasCaption() {
		cmds = append(cmds, m.sendText(chat, typed)) // on its own, or it would be lost
		typed = ""
	}
	idle := len(m.outbox) == 0
	for _, f := range files {
		m.outbox = append(m.outbox, outFile{chat: chat, file: f, caption: typed})
		typed = ""
	}
	if idle {
		cmds = append(cmds, m.sendNext())
	}
	m.status = m.sendingStatus()
	return tea.Batch(cmds...)
}

// sendText sends a text and counts it as on its way until its SentMsg comes, so that quitting
// doesn't lose it.
func (m *model) sendText(chat, s string) tea.Cmd {
	m.texts++
	return m.track(chat, m.wa.Send(chat, s))
}

func (m *model) sendNext() tea.Cmd {
	if len(m.outbox) == 0 {
		return nil
	}
	next := m.outbox[0]
	return m.track(next.chat, m.wa.SendFile(next.chat, next.file.Path, next.caption))
}

func (m *model) sendingStatus() string {
	if len(m.outbox) == 0 {
		if m.texts > 0 {
			return "sending…"
		}
		return ""
	}
	s := "sending " + text.CleanLine(m.outbox[0].file.Name) + "…"
	if n := len(m.outbox) - 1; n > 0 {
		s += fmt.Sprintf(" %d more to go", n)
	}
	return s
}

// sentStatus updates the status after something was sent. Only a "sending" status is replaced:
// word of an earlier failure must stay until the user has seen it.
func (m *model) sentStatus() {
	if s := strings.TrimPrefix(m.status, "still "); strings.HasPrefix(s, "sending") {
		m.status = m.sendingStatus()
	}
}

// quit ends the program, unless files or texts are still going out: they would be lost.
func (m *model) quit() tea.Cmd {
	if n := len(m.outbox); n > 0 {
		m.status = fmt.Sprintf("still sending files (%d to go) · :q! quits anyway", n)
		return nil
	}
	if m.texts > 0 {
		m.status = "still sending your message · :q! quits anyway"
		return nil
	}
	if m.plug != nil && m.plug.asking != nil {
		m.status = "plugins are still looking at your text · :q! quits without sending it"
		return nil
	}
	return m.quitNow()
}

func (m *model) quitNow() tea.Cmd {
	m.quitting = true
	return tea.Quit
}

// fileSent handles the outcome of the first file in the outbox and starts the next one.
func (m *model) fileSent(msg whatsapp.FileSentMsg) tea.Cmd {
	if len(m.outbox) == 0 {
		return nil
	}
	done := m.outbox[0]
	m.outbox = m.outbox[1:]
	if msg.Err == nil {
		m.forget(done.file.Path)
		m.sentStatus()
		return tea.Batch(m.addMsg(msg.M), m.sendNext())
	}
	// the rest for this chat would likely fail too, and must not overtake this one
	back, caption := []attach.File{done.file}, done.caption
	m.outbox = slices.DeleteFunc(m.outbox, func(o outFile) bool {
		if o.chat != done.chat {
			return false
		}
		back, caption = append(back, o.file), joinDrafts(caption, o.caption)
		return true
	})
	m.giveBack(done.chat, caption, back, msg.Err)
	return m.sendNext()
}

// giveBack returns what could not be sent to the chat it was meant for, so nothing is lost
// and nothing lands in another chat's input.
func (m *model) giveBack(chat, typed string, files []attach.File, err error) {
	reason := text.CleanLine(err.Error())
	what := "text"
	if len(files) > 0 {
		what = "what wasn't sent"
	}
	var maybe *whatsapp.MaybeSentError
	unsure := errors.As(err, &maybe)
	first, rest := "the text", ""
	switch {
	case len(files) == 1:
		first = "the file"
	case len(files) > 1: // only the first one was on its way
		first, rest = "the first file", " · the others didn't go"
	}
	earlier := m.maybeSent[chat]
	if unsure {
		m.maybeSent[chat] = true
	}
	if chat != m.openJID {
		m.park(chat, typed)
		m.unsentFiles[chat] = append(files, m.unsentFiles[chat]...)
		name := chat
		if c := m.chat(chat); c != nil {
			name = c.Name
		}
		m.status = "send to " + name + " failed: " + reason + " · " + what + " kept in that chat"
		if unsure {
			m.status = "to " + name + ": " + first + " may have arrived, check your phone · kept in that chat" + rest
		}
		return
	}
	if m.plug != nil {
		m.plug.asking = nil // the text in the input is about to be another one
	}
	// put it back in front of anything typed since, where it can be seen
	typing := len(m.draft)+len(m.files) > 0 && m.mode == "INSERT"
	m.draft = []rune(joinDrafts(typed, string(m.draft)))
	m.files = append(files, m.files...)
	if !typing { // never pull INSERT mode out from under someone typing
		m.mode = "NORMAL"
	}
	m.status = "send failed: " + reason + " · " + what + " is back in the input, i then Enter to retry"
	switch { // the advice comes first: a narrow window cuts the end
	case earlier:
		m.status = "part of this may have arrived: check your phone before resending · " + reason
	case unsure:
		m.status = first + " may have arrived: check your phone before resending" + rest
	}
	m.emoClosed = -1
	if m.mode == "INSERT" {
		m.updateEmoji() // the draft changed under the emoji picker
	} else {
		m.emoMatches, m.emoSel, m.emoQuery = nil, 0, ""
	}
}

// parkFiles keeps files with the unsent draft of a chat that isn't open.
func (m *model) parkFiles(jid string, files []attach.File) {
	if jid != "" && len(files) > 0 {
		m.unsentFiles[jid] = append(m.unsentFiles[jid], files...)
	}
}
