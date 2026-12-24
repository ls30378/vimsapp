package ui

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/ls30378/vimsapp/internal/attach"
)

// Key handling for each mode, and the : commands.

func (m *model) key(k tea.KeyMsg) tea.Cmd {
	s := k.String()
	if m.login {
		if s == "ctrl+c" || s == "q" {
			return m.quitNow()
		}
		return nil
	}
	if used, cmd := m.keyPluginPage(k, s); used {
		return cmd
	}
	if k.Paste && (m.mode == "NORMAL" || m.mode == "INSERT") {
		if paths, ok := attach.Paths(string(k.Runes)); ok {
			return m.attachFiles(paths)
		}
	}
	if s == "ctrl+v" && (m.mode == "NORMAL" || m.mode == "INSERT") {
		return m.paste()
	}
	switch m.mode {
	case "INSERT":
		return m.keyInsert(k, s)
	case "COMMAND", "SEARCH":
		return m.keyPrompt(k, s)
	case "THEME":
		return m.keyTheme(s)
	}
	return m.keyNormal(s)
}

// newlines makes the line breaks in pasted text plain \n: terminals may send \r.
var newlines = strings.NewReplacer("\r\n", "\n", "\r", "\n")

func (m *model) keyInsert(k tea.KeyMsg, s string) tea.Cmd {
	if m.keyEmoji(s) {
		return nil
	}
	switch s {
	case "esc", "ctrl+c":
		m.mode, m.emoMatches, m.emoSel, m.emoQuery = "NORMAL", nil, 0, ""
		return nil
	case "enter":
		text := strings.TrimSpace(string(m.draft))
		if m.openJID == "" || (text == "" && len(m.files) == 0) {
			return nil
		}
		if !m.seen() {
			return nil
		}
		if cmd, wait := m.askPlugins(text); wait {
			return cmd
		}
		return m.sendDraft(text)
	case "alt+enter", "ctrl+j": // ctrl+j too: window managers often take Alt-Enter
		m.draft = append(m.draft, '\n')
	case "backspace":
		if n := len(m.files); n > 0 && len(m.draft) == 0 {
			m.forget(m.files[n-1].Path)
			m.files = m.files[:n-1]
		}
		if n := len(m.draft); n > 0 {
			last := m.draft[n-1]
			m.draft = m.draft[:n-1]
			// ❤️ is ❤ plus an invisible selector: remove the heart too, not just the selector
			if last == '\ufe0f' && n > 1 {
				m.draft = m.draft[:n-2]
			}
		}
	case "ctrl+u":
		m.draft = nil
	case "ctrl+w":
		d := strings.TrimRight(string(m.draft), " ")
		if line, ok := strings.CutSuffix(d, "\n"); ok {
			m.draft = []rune(line) // at the start of a line: join it to the one above
		} else if i := strings.LastIndexAny(d, " \n"); i >= 0 {
			m.draft = []rune(d[:i+1])
		} else {
			m.draft = nil
		}
	case "space":
		m.draft = append(m.draft, ' ')
	default:
		if k.Type == tea.KeyRunes || k.Type == tea.KeySpace {
			m.draft = append(m.draft, []rune(newlines.Replace(string(k.Runes)))...)
		}
	}
	m.updateEmoji()
	return nil
}

// sendDraft sends the text, which is the draft without the space around it, and the files.
func (m *model) sendDraft(text string) tea.Cmd {
	if m.plug != nil {
		delete(m.plug.changed, m.openJID)
	}
	delete(m.maybeSent, m.openJID)
	if len(m.files) > 0 {
		return m.sendFiles(text)
	}
	m.draft, m.scroll, m.status, m.emoMatches, m.emoClosed = nil, 0, "sending…", nil, -1
	return m.sendText(m.openJID, text)
}

func (m *model) keyPrompt(k tea.KeyMsg, s string) tea.Cmd {
	search := m.mode == "SEARCH"
	if n := len(m.menu()); !search && n > 0 {
		switch s {
		case "tab", "down", "ctrl+n":
			m.cmdSel = (m.cmdSel + 1) % n
			return nil
		case "shift+tab", "up", "ctrl+p":
			m.cmdSel = (max(m.cmdSel, 0) - 1 + n) % n
			return nil
		}
	}
	switch s {
	case "esc", "ctrl+c":
		m.mode, m.cmd = "NORMAL", nil
		if search {
			m.filter = ""
		}
	case "enter":
		cmd := string(m.cmd)
		if !search {
			row := m.chosen()
			if row.arg {
				m.cmd, m.cmdSel = []rune(row.cmd+" "), -1
				return nil
			}
			if row.jid != "" {
				m.mode, m.cmd = "NORMAL", nil
				return m.openChat(row.jid)
			}
			cmd = row.cmd
		}
		m.mode, m.cmd = "NORMAL", nil
		if search {
			m.status = fmt.Sprintf("%d match", len(m.visible()))
			if list := m.visible(); len(list) > 0 {
				m.selJID = list[0].JID
			} else {
				m.openSelected() // only says that there is none
			}
			return nil
		}
		return m.exec(cmd)
	case "backspace":
		if len(m.cmd) == 0 {
			m.mode = "NORMAL"
			if search {
				m.filter = ""
			}
			return nil
		}
		m.cmd = m.cmd[:len(m.cmd)-1]
	default:
		if k.Type == tea.KeyRunes || k.Type == tea.KeySpace {
			if k.Type == tea.KeySpace {
				m.cmd = append(m.cmd, ' ')
			} else {
				m.cmd = append(m.cmd, []rune(strings.ReplaceAll(string(k.Runes), "\n", " "))...)
			}
		}
	}
	m.cmdSel = -1 // the list changed with what is typed
	if search {
		m.filter = string(m.cmd)
		if list := m.visible(); len(list) > 0 {
			m.selJID = list[0].JID
		}
	}
	return nil
}

func (m *model) keyTheme(s string) tea.Cmd {
	n := len(m.themeIDs)
	switch s {
	case "j", "down":
		m.pick = (m.pick + 1) % n
		m.cfg.Theme = m.themeIDs[m.pick]
	case "k", "up":
		m.pick = (m.pick - 1 + n) % n
		m.cfg.Theme = m.themeIDs[m.pick]
	case "enter", "l":
		m.mode = "NORMAL"
		m.setTheme(m.cfg.Theme)
		m.status = "colorscheme " + m.cfg.Theme
	case "esc", "q", "ctrl+c":
		m.mode = "NORMAL"
		m.cfg.Theme = m.prevTh
	}
	return nil
}

func (m *model) keyNormal(s string) tea.Cmd {
	list := m.focusOn == "list" && m.cfg.ShowList
	if m.leaderP {
		m.leaderP, m.status = false, ""
		m.pluginKey(s)
		return nil
	}
	if m.leader {
		m.leader, m.status = false, ""
		switch s {
		case "e":
			m.toggleList()
		case "i":
			m.cfg.ShowInfo = !m.cfg.ShowInfo
			m.saveCfg()
		case "p":
			m.status = m.pluginKeyHint()
			m.leaderP = m.plug != nil && len(m.plug.keys) > 0
		case "t":
			m.mode, m.prevTh, m.help = "THEME", m.cfg.Theme, false
			for i, id := range m.themeIDs {
				if id == m.cfg.Theme {
					m.pick = i
				}
			}
		}
		return nil
	}
	if m.pendG {
		m.pendG = false
		if s == "g" {
			if list {
				if l := m.visible(); len(l) > 0 {
					m.selJID = l[0].JID
				}
			} else {
				m.scroll = 1 << 30 // clamped in View
			}
			return nil
		}
	}
	switch s {
	case "ctrl+c":
		return m.quit()
	case "j", "down":
		if list {
			m.moveSel(1)
		} else {
			m.scroll = max(0, m.scroll-1)
		}
	case "k", "up":
		switch {
		case list:
			m.moveSel(-1)
		case m.atTop:
			return m.loadOlder() // scrolling past the oldest message fetches more, like WhatsApp Web
		default:
			m.scroll++
		}
	case "ctrl+d":
		m.scroll = max(0, m.scroll-m.logHeight()/2)
	case "ctrl+u":
		if m.atTop {
			return m.loadOlder()
		}
		m.scroll += m.logHeight() / 2
	case "g":
		m.pendG = true
	case "G":
		if list {
			if l := m.visible(); len(l) > 0 {
				m.selJID = l[len(l)-1].JID
			}
		} else {
			m.scroll = 0
		}
	case "l", "enter", "right":
		if list {
			cmd, _ := m.openSelected()
			return cmd
		}
		if m.openJID == "" { // show which chat that would be before opening it, which marks it as read
			m.focusOn, m.cfg.ShowList = "list", true
		}
	case "h", "left":
		m.focusOn, m.cfg.ShowList = "list", true
	case " ":
		m.leader, m.status = true, "<leader>  e list · i info · t theme · p plugins"
	case "tab":
		if m.cfg.ShowList {
			if m.focusOn == "list" {
				m.focusOn = "chat"
			} else {
				m.focusOn = "list"
			}
		}
	case "J":
		return m.stepChat(1)
	case "K":
		return m.stepChat(-1)
	case "T":
		i := 0
		for j, id := range m.themeIDs {
			if id == m.cfg.Theme {
				i = j
			}
		}
		m.setTheme(m.themeIDs[(i+1)%len(m.themeIDs)])
		m.status = "colorscheme " + m.cfg.Theme
	case "i", "a":
		var cmd tea.Cmd
		if list {
			var ok bool
			if cmd, ok = m.openSelected(); !ok {
				return nil
			}
		}
		if m.openJID == "" {
			m.status = "open a chat first"
			return nil
		}
		m.mode, m.focusOn, m.status = "INSERT", "chat", ""
		return cmd
	case ":":
		m.mode, m.cmd, m.cmdSel, m.help = "COMMAND", nil, -1, false
		m.cmdChats = slices.Clone(m.chats)
		m.listPlugins()
	case "/":
		m.mode, m.cmd, m.filter, m.focusOn, m.cfg.ShowList, m.help = "SEARCH", nil, "", "list", true, false
		m.status = "" // it may be about the search before
	case "?":
		m.help = !m.help
	case "esc":
		m.help, m.filter, m.status = false, "", ""
	}
	return nil
}

func (m *model) exec(c string) tea.Cmd {
	c = strings.TrimSpace(c)
	if f, arg, ok := m.pluginCommand(c); ok {
		m.runPlugin(f, arg)
		return nil
	}
	switch {
	case c == "plugin" || c == "plugins":
		return m.execPlugin("")
	case strings.HasPrefix(c, "plugin "):
		return m.execPlugin(strings.TrimSpace(c[len("plugin "):]))
	case c == "q!" || c == "quit!":
		return m.quitNow()
	case c == "q" || c == "quit" || c == "wq":
		return m.quit()
	case c == "qa!" || c == "quit all!":
		m.stopAll = true
		return m.quitNow()
	case c == "qa" || c == "quit all":
		cmd := m.quit()
		m.stopAll = cmd != nil // if something is still being sent, the next :q is a new choice
		return cmd
	case c == "read":
		m.status = "unread counts cleared here (no read receipts sent)"
		for _, ch := range m.chats {
			if ch.Unread > 0 {
				m.clearUnread(ch) // sets status only on a DB error
			}
		}
		return nil
	case c == "history" || c == "older":
		return m.loadOlder()
	case c == "help" || c == "h":
		m.help = true
	case c == "set list" || c == "set nolist":
		if (c == "set list") != m.cfg.ShowList {
			m.toggleList()
		}
	case c == "set info" || c == "set noinfo":
		m.cfg.ShowInfo = c == "set info"
		m.saveCfg()
	case c == "set bubbles" || c == "set nobubbles":
		m.cfg.Bubbles = c == "set bubbles"
		m.saveCfg()
	case c == "set preview" || c == "set nopreview":
		m.cfg.Preview = c == "set preview"
		m.saveCfg()
	case c == "set notify" || c == "set nonotify":
		m.cfg.Notify = c == "set notify"
		m.status = "notifications off"
		if m.cfg.Notify {
			m.status = "notifications on"
		} else {
			m.newJID = "" // stop the blinking too
		}
		m.saveCfg()
	case c == "set background" || c == "set nobackground":
		m.cfg.Background = c == "set background"
		m.status = "quitting stops vimsapp"
		if m.cfg.Background {
			m.status = "after :q vimsapp goes on in the background · :quit all stops it"
		}
		m.saveCfg()
	case c == "colo" || c == "colorscheme":
		m.status = "themes: " + strings.Join(m.themeIDs, " ")
	case strings.HasPrefix(c, "colo ") || strings.HasPrefix(c, "colorscheme "):
		name := strings.TrimSpace(c[strings.IndexByte(c, ' '):])
		if _, ok := m.themes[name]; !ok {
			m.status = "E185: Cannot find color scheme " + name
			return nil
		}
		m.setTheme(name)
		m.status = "colorscheme " + name
	case strings.HasPrefix(c, "b ") || strings.HasPrefix(c, "buffer "):
		q := strings.ToLower(strings.TrimSpace(c[strings.IndexByte(c, ' '):]))
		for _, ch := range m.chats {
			if strings.Contains(strings.ToLower(ch.Name), q) {
				return m.openChat(ch.JID)
			}
		}
		m.status = "E94: no matching chat for " + q
	default:
		if n, err := strconv.Atoi(c); err == nil {
			if n >= 1 && n <= len(m.chats) {
				return m.openChat(m.chats[n-1].JID)
			}
			m.status = fmt.Sprintf("E86: chat %d does not exist", n)
			return nil
		}
		if c != "" {
			m.status = "E492: Not an editor command: " + c
		}
	}
	return nil
}
