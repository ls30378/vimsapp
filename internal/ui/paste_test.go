package ui

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/ls30378/vimsapp/internal/attach"
	"github.com/ls30378/vimsapp/internal/notify"
)

// png is enough of a PNG file to be sent as a photo.
const png = "\x89PNG\r\n\x1a\n rest of the picture"

// fakeClip is a clipboard that holds one thing for each type.
type fakeClip struct {
	held map[string]string
	err  error
}

func (c fakeClip) Types(context.Context) ([]string, error) {
	var types []string
	for t := range c.held {
		types = append(types, t)
	}
	return types, c.err
}

func (c fakeClip) Write(_ context.Context, typ string, w io.Writer) error {
	_, err := io.WriteString(w, c.held[typ])
	return err
}

func pasteModel(t *testing.T, held map[string]string) (*model, *outgoing) {
	m, out := testModel(t), &outgoing{}
	m.wa, m.clip, m.dataDir = out, fakeClip{held: held}, t.TempDir()
	return m, out
}

// ctrlV presses Ctrl-v and lets the clipboard answer.
func ctrlV(m *model) {
	_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyCtrlV})
	for _, msg := range run(cmd) {
		m.Update(msg)
	}
}

func kept(t *testing.T, m *model) []string {
	t.Helper()
	found, err := filepath.Glob(filepath.Join(m.dataDir, pastedDir, "*"))
	if err != nil {
		t.Fatal(err)
	}
	return found
}

func TestCtrlVAttachesTheCopiedPictureAndEnterSendsIt(t *testing.T) {
	m, out := pasteModel(t, map[string]string{"image/png": png, "image/jpeg": "not this one", "TARGETS": ""})
	ctrlV(m)
	if len(m.files) != 1 || m.mode != "INSERT" || m.status != "" {
		t.Fatalf("files %q mode %s status %q", names(m), m.mode, m.status)
	}
	f := m.files[0]
	if f.Kind != attach.Image || !strings.HasSuffix(f.Name, ".png") || filepath.Dir(f.Path) != filepath.Join(m.dataDir, pastedDir) {
		t.Fatalf("attached %+v", f)
	}
	if data, err := os.ReadFile(f.Path); err != nil || string(data) != png {
		t.Fatalf("kept %q, %v", data, err)
	}
	if st, err := os.Stat(f.Path); err != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("only the user may read a copied picture: %v, %v", st.Mode(), err)
	}
	want(t, out) // nothing goes before Enter
	typeText(m, "look")
	press(m, "enter")
	want(t, out, ana+" "+f.Name+" look")
	m.Update(sent(ana, "1"))
	if left := kept(t, m); len(left) != 0 {
		t.Fatalf("a sent picture should not be kept: %q", left)
	}
}

func TestAPictureThatWasNotSentIsKeptForTheRetry(t *testing.T) {
	m, _ := pasteModel(t, map[string]string{"image/png": png})
	ctrlV(m)
	press(m, "enter")
	failed := sent(ana, "1")
	failed.Err = errors.New("no connection")
	m.Update(failed)
	if len(m.files) != 1 || len(kept(t, m)) != 1 {
		t.Fatalf("files %q, kept %q", names(m), kept(t, m))
	}
}

func TestBackspaceRemovesThePastedPicture(t *testing.T) {
	m, _ := pasteModel(t, map[string]string{"image/png": png})
	ctrlV(m)
	m.Update(tea.KeyMsg{Type: tea.KeyBackspace})
	if len(m.files) != 0 || len(kept(t, m)) != 0 {
		t.Fatalf("files %q, kept %q", names(m), kept(t, m))
	}
}

func TestCtrlVAttachesFilesCopiedInAFileManager(t *testing.T) {
	dir := t.TempDir()
	var links string
	for _, name := range []string{"a b.pdf", "c.pdf"} {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte("plain text"), 0o600); err != nil {
			t.Fatal(err)
		}
		links += "file://" + strings.ReplaceAll(p, " ", "%20") + "\r\n"
	}
	m, _ := pasteModel(t, map[string]string{"text/uri-list": links, "UTF8_STRING": links})
	ctrlV(m)
	if names(m) != "a b.pdf,c.pdf" {
		t.Fatalf("files %q status %q", names(m), m.status)
	}
	m.Update(tea.KeyMsg{Type: tea.KeyBackspace})
	if _, err := os.Stat(filepath.Join(dir, "c.pdf")); err != nil {
		t.Fatalf("the user's own file must stay: %v", err)
	}
}

func TestCtrlVSaysWhenThereIsNothingToAttach(t *testing.T) {
	m, _ := pasteModel(t, map[string]string{"UTF8_STRING": "just text"})
	ctrlV(m)
	if len(m.files) != 0 || !strings.Contains(m.status, "no picture or file in the clipboard") || m.mode != "NORMAL" {
		t.Fatalf("files %q status %q mode %s", names(m), m.status, m.mode)
	}
	m.clip = fakeClip{err: errors.New("xclip is not installed")}
	ctrlV(m)
	if m.status != "can't paste: xclip is not installed" {
		t.Fatalf("status %q", m.status)
	}
	m.openJID = ""
	ctrlV(m)
	if m.status != "open a chat first, then paste" {
		t.Fatalf("status %q", m.status)
	}
}

func TestAPictureNeverLandsInAnotherChat(t *testing.T) {
	m, _ := pasteModel(t, map[string]string{"image/png": png})
	_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyCtrlV})
	answer := run(cmd)
	press(m, "J") // Family is open before the clipboard answers
	for _, msg := range answer {
		m.Update(msg)
	}
	if m.openJID != fam || len(m.files) != 0 || len(m.unsentFiles) != 0 || len(kept(t, m)) != 0 {
		t.Fatalf("open %s files %q parked %v kept %q", m.openJID, names(m), m.unsentFiles, kept(t, m))
	}
	if !strings.Contains(m.status, "paste again") {
		t.Fatalf("status %q", m.status)
	}
}

func TestALateAnswerDoesNotPullACommandAway(t *testing.T) {
	m, _ := pasteModel(t, map[string]string{"image/png": png})
	_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyCtrlV})
	if m.status != readingClipboard {
		t.Fatalf("status %q", m.status)
	}
	answer := run(cmd)
	press(m, ":") // typing a command before the clipboard answers
	for _, msg := range answer {
		m.Update(msg)
	}
	if m.mode != "COMMAND" || len(m.files) != 0 || len(kept(t, m)) != 0 || !strings.Contains(m.status, "paste again") {
		t.Fatalf("mode %s files %q kept %q status %q", m.mode, names(m), kept(t, m), m.status)
	}
}

func TestAPictureThatCannotBeSentIsNotKept(t *testing.T) {
	m, _ := pasteModel(t, map[string]string{"image/png": ""}) // the program gave nothing
	ctrlV(m)
	if len(m.files) != 0 || len(kept(t, m)) != 0 || !strings.Contains(m.status, "is empty") {
		t.Fatalf("files %q kept %q status %q", names(m), kept(t, m), m.status)
	}
}

func TestCtrlVInACommandIsNotAPaste(t *testing.T) {
	m, _ := pasteModel(t, map[string]string{"image/png": png})
	press(m, ":")
	ctrlV(m)
	if len(m.files) != 0 || len(kept(t, m)) != 0 {
		t.Fatalf("files %q", names(m))
	}
}

func TestStartingRemovesPicturesLeftFromLastTime(t *testing.T) {
	m, dir := testModel(t), t.TempDir()
	old := filepath.Join(dir, pastedDir, "pasted-1.png")
	if err := os.MkdirAll(filepath.Dir(old), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(old, []byte(png), 0o600); err != nil {
		t.Fatal(err)
	}
	own := filepath.Join(dir, pastedDir, "holiday.png") // -data may be a folder with a "pasted" of the user's
	if err := os.WriteFile(own, []byte(png), 0o600); err != nil {
		t.Fatal(err)
	}
	UseData(m, dir)
	if _, err := os.Stat(old); !errors.Is(err, os.ErrNotExist) || m.dataDir != dir {
		t.Fatalf("left: %v, data folder %q", err, m.dataDir)
	}
	if _, err := os.Stat(own); err != nil {
		t.Fatalf("only vimsapp's own pictures may go: %v", err)
	}
}

func TestANewMessageIsNotedForStatusBars(t *testing.T) {
	m, _ := notifyModel(t)
	m.dataDir = t.TempDir()
	press(m, "l") // Ana is open and focused
	alert := filepath.Join(m.dataDir, notify.AlertFile)
	_, cmd := m.Update(incoming(ana, "1", "Ana", "seen"))
	run(cmd)
	if _, err := os.Stat(alert); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the chat on screen should not make a status bar blink: %v", err)
	}
	_, cmd = m.Update(incoming(fam, "2", "Mom", "dinner"))
	run(cmd)
	if data, err := os.ReadFile(alert); err != nil || len(strings.TrimSpace(string(data))) < 10 {
		t.Fatalf("noted %q, %v", data, err)
	}
	m.cfg.Notify = false
	if err := os.Remove(alert); err != nil {
		t.Fatal(err)
	}
	_, cmd = m.Update(incoming(fam, "3", "Mom", "again"))
	run(cmd)
	if _, err := os.Stat(alert); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf(":set nonotify turns the blinking off too: %v", err)
	}
}
