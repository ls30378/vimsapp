// vimsapp is a terminal WhatsApp client that signs in as a linked device.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"os/signal"
	"path/filepath"
	"runtime/debug"
	"strings"
	"syscall"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/ls30378/vimsapp/internal/plugin"
	"github.com/ls30378/vimsapp/internal/store"
	"github.com/ls30378/vimsapp/internal/theme"
	"github.com/ls30378/vimsapp/internal/ui"
	"github.com/ls30378/vimsapp/internal/whatsapp"
	"go.mau.fi/whatsmeow"
	wastore "go.mau.fi/whatsmeow/store"
	"go.mau.fi/whatsmeow/store/sqlstore"
	waLog "go.mau.fi/whatsmeow/util/log"
)

// version is set by a release build.
var version string

// buildVersion is the release, or what Go knows about a build from source.
func buildVersion() string {
	if version != "" {
		return version
	}
	if b, ok := debug.ReadBuildInfo(); ok && b.Main.Version != "" {
		return strings.TrimPrefix(b.Main.Version, "v")
	}
	return "unknown"
}

func main() {
	if len(os.Args) == 2 && os.Args[1] == plugin.HostArg { // started by the app, for one plugin
		signal.Ignore(syscall.SIGHUP) // when the terminal closes, the app still lets plugins say goodbye
		if err := plugin.Host(os.Stdin, os.Stdout); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "vimsapp:", err)
		os.Exit(1)
	}
}

func run() error {
	dataHome := filepath.Join(os.Getenv("HOME"), ".local", "share")
	if x := os.Getenv("XDG_DATA_HOME"); x != "" {
		dataHome = x
	}
	defaultData := filepath.Join(dataHome, "vimsapp")
	dataDir := flag.String("data", defaultData, "folder for the session, message cache and log")
	pairPhone := flag.String("pair-phone", "", "link with an 8-character code instead of a QR: your number with country code, digits only")
	offline := flag.Bool("offline", false, "browse the message cache without connecting to WhatsApp")
	showVersion := flag.Bool("version", false, "print the version and exit")
	unread := flag.Bool("unread", false, "print the number of unread messages and exit, for status bars")
	inBack := flag.Bool("background", false, "receive messages and show notifications without a screen")
	status := flag.Bool("status", false, "print whether vimsapp is running and exit")
	stop := flag.Bool("stop", false, "stop the vimsapp that runs in the background and exit")
	flag.Parse()
	if *showVersion {
		fmt.Println("vimsapp", buildVersion())
		return nil
	}
	if *unread { // before anything that writes or locks: a status bar runs this every few seconds
		return printUnread(os.Stdout, *dataDir)
	}
	if *status {
		return printStatus(os.Stdout, *dataDir)
	}
	if *stop {
		return stopBackground(os.Stdout, *dataDir)
	}
	if *inBack && !canStop {
		return errors.New("-background doesn't work on this system")
	}
	if *inBack && (*offline || *pairPhone != "") {
		return errors.New("-background can't be used with -offline or -pair-phone")
	}

	// vimsapp was called wa-tui: carry its session, cache and settings over once, so
	// nobody has to link the phone again
	if *dataDir == defaultData {
		if err := moveOnce(filepath.Join(dataHome, oldName), defaultData); err != nil {
			return fmt.Errorf("moving data from %s: %w", oldName, err)
		}
	}
	confDir := filepath.Dir(theme.ConfigPath())
	if err := moveOnce(filepath.Join(filepath.Dir(confDir), oldName), confDir); err != nil {
		// settings are only the theme and panels: start with defaults rather than not at all
		fmt.Fprintf(os.Stderr, "vimsapp: could not move settings from %s (%v); using defaults\n", oldName, err)
	}

	// first, so that a mistake in it doesn't end the vimsapp in the background
	cfg, err := theme.LoadConfig()
	if err != nil {
		return fmt.Errorf("config %s: %w", theme.ConfigPath(), err)
	}
	themes, order, err := cfg.LoadThemes()
	if err != nil {
		return fmt.Errorf("themes in %s: %w", theme.ConfigPath(), err)
	}

	if err := os.MkdirAll(*dataDir, 0o700); err != nil {
		return err
	}
	// the session holds the device's encryption keys and the cache holds chats in plain text
	if err := os.Chmod(*dataDir, 0o700); err != nil {
		return err
	}
	var unlock func()
	var warning string
	asked := make(chan os.Signal, 1)
	if *inBack {
		signal.Ignore(syscall.SIGHUP) // it goes on when its terminal closes
		signal.Notify(asked, syscall.SIGTERM, syscall.SIGINT)
		if unlock, warning, err = lockForBackground(*dataDir); err == nil && warning != "" {
			unlock()
			return errors.New("the data folder can't be locked, so a vimsapp in the background could not make way for one with a screen")
		}
	} else {
		unlock, warning, err = takeOver(*dataDir, stopWait)
	}
	if err != nil {
		return err
	}
	defer unlock()
	logger, err := whatsapp.NewFileLogger(filepath.Join(*dataDir, "vimsapp.log"))
	if err != nil {
		return err
	}
	if warning != "" {
		logger.Warnf("%s", warning)
	}
	ctx := context.Background()
	container, err := openSession(ctx, *dataDir, logger.Sub("db"))
	if err != nil {
		return fmt.Errorf("session store: %w", err)
	}
	defer container.Close()
	device, err := container.GetFirstDevice(ctx)
	if err != nil {
		return err
	}
	wastore.SetOSInfo("vimsapp", [3]uint32{0, 1, 0}) // the name shown under Linked devices on the phone
	cli := whatsmeow.NewClient(device, logger.Sub("client"))

	st, err := store.Open(filepath.Join(*dataDir, cacheFile))
	if err != nil {
		return fmt.Errorf("message store: %w", err)
	}
	defer st.Close()

	whatsapp.SetupSignalLog(logger.Sub("signal"))

	wa := whatsapp.New(cli, st, logger)
	if *inBack {
		return runBackground(cli, wa, st, cfg.Notify, asked, logger.Sub("background"))
	}
	linking := cli.Store.ID == nil && !*offline
	var p *tea.Program
	model := ui.New(wa, st, cfg, themes, order, linking)
	exe, err := os.Executable()
	if err == nil {
		var stop func()
		if stop, err = ui.EnablePlugins(model, exe, confDir, func(m tea.Msg) { p.Send(m) }); err == nil {
			defer stop()
		}
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "vimsapp: plugins are off: %v\n", err)
	}
	p = tea.NewProgram(model, tea.WithAltScreen(), tea.WithReportFocus())
	wa.SetSender(p.Send)
	if warning != "" {
		go p.Send(whatsapp.StatusMsg(warning)) // waits until the program runs
	}
	hangup := make(chan os.Signal, 1)
	signal.Notify(hangup, syscall.SIGHUP)
	go func() { // the terminal was closed: end as usual, so that plugins and their programs end too
		<-hangup
		time.AfterFunc(10*time.Second, func() { os.Exit(1) })
		p.Quit()
	}()

	if *offline {
		// browse the cache only
	} else if cli.Store.ID == nil {
		qr, err := cli.GetQRChannel(ctx)
		if err != nil {
			return err
		}
		if err := cli.Connect(); err != nil {
			return err
		}
		go func() {
			asked := false
			for item := range qr {
				switch item.Event {
				case "code":
					p.Send(whatsapp.QRMsg(item.Code))
					if *pairPhone != "" && !asked {
						asked = true
						code, err := cli.PairPhone(ctx, *pairPhone, true, whatsmeow.PairClientChrome, "Chrome (Linux)")
						if err != nil {
							p.Send(whatsapp.StatusMsg("pair code: " + err.Error()))
						} else {
							p.Send(whatsapp.PairCodeMsg(code))
						}
					}
				case "success":
					p.Send(whatsapp.LoggedInMsg{})
				case "error":
					p.Send(whatsapp.StatusMsg("pairing failed: " + item.Error.Error()))
				default:
					p.Send(whatsapp.StatusMsg("login: " + item.Event))
				}
			}
		}()
	} else if err := cli.Connect(); err != nil {
		return err
	}
	defer func() {
		cli.Disconnect()
		wa.Close()
	}()

	_, err = p.Run()
	return err
}

// openSession opens the store of the linked device. Transactions lock it from their start: they wait
// for each other then, while two that both read first and write later would fail.
func openSession(ctx context.Context, dataDir string, log waLog.Logger) (*sqlstore.Container, error) {
	return sqlstore.New(ctx, "sqlite",
		"file:"+filepath.Join(dataDir, "session.db")+"?_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)&_txlock=immediate", log)
}

// oldName is what vimsapp used to be called; its folders are moved over on first start.
const oldName = "wa-tui"

// moveOnce renames from to to when from exists and to doesn't yet.
// Only "doesn't exist" counts as nothing to do: any other error is returned, so an
// unreadable folder never makes vimsapp quietly start over without the linked session.
func moveOnce(from, to string) error {
	if _, err := os.Stat(to); err == nil {
		return nil
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if _, err := os.Stat(from); errors.Is(err, fs.ErrNotExist) {
		return nil // nothing to move
	} else if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
		return err
	}
	if err := os.Rename(from, to); err != nil {
		return err
	}
	// the log file kept its old name; give it the new one
	_ = os.Rename(filepath.Join(to, oldName+".log"), filepath.Join(to, "vimsapp.log"))
	return nil
}
