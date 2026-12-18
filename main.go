// wa-tui is a terminal WhatsApp client that signs in as a linked device.
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"path/filepath"

	tea "github.com/charmbracelet/bubbletea"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/store"
	"go.mau.fi/whatsmeow/store/sqlstore"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "wa-tui:", err)
		os.Exit(1)
	}
}

func run() error {
	defaultData := filepath.Join(os.Getenv("HOME"), ".local", "share", "wa-tui")
	if x := os.Getenv("XDG_DATA_HOME"); x != "" {
		defaultData = filepath.Join(x, "wa-tui")
	}
	dataDir := flag.String("data", defaultData, "folder for the session, message cache and log")
	pairPhone := flag.String("pair-phone", "", "link with an 8-character code instead of a QR: your number with country code, digits only")
	offline := flag.Bool("offline", false, "browse the message cache without connecting to WhatsApp")
	flag.Parse()

	if err := os.MkdirAll(*dataDir, 0o700); err != nil {
		return err
	}
	// the session holds the device's encryption keys and the cache holds chats in plain text
	if err := os.Chmod(*dataDir, 0o700); err != nil {
		return err
	}
	logger, err := newFileLogger(filepath.Join(*dataDir, "wa-tui.log"))
	if err != nil {
		return err
	}
	cfg, err := LoadConfig()
	if err != nil {
		return fmt.Errorf("config %s: %w", configPath(), err)
	}
	themes, order, err := cfg.LoadThemes()
	if err != nil {
		return fmt.Errorf("themes in %s: %w", configPath(), err)
	}

	ctx := context.Background()
	container, err := sqlstore.New(ctx, "sqlite",
		"file:"+filepath.Join(*dataDir, "session.db")+"?_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)", logger.Sub("db"))
	if err != nil {
		return fmt.Errorf("session store: %w", err)
	}
	device, err := container.GetFirstDevice(ctx)
	if err != nil {
		return err
	}
	store.SetOSInfo("wa-tui", [3]uint32{0, 1, 0}) // the name shown under Linked devices on the phone
	cli := whatsmeow.NewClient(device, logger.Sub("client"))

	st, err := OpenStore(filepath.Join(*dataDir, "messages.db"))
	if err != nil {
		return fmt.Errorf("message store: %w", err)
	}
	defer st.Close()

	setupSignalLog(logger.Sub("signal"))

	wa := NewWA(cli, st, logger)
	m := newModel(wa, cfg, themes, order, cli.Store.ID == nil)
	p := tea.NewProgram(m, tea.WithAltScreen())
	wa.send = p.Send

	if *offline {
		m.login = false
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
					p.Send(qrMsg(item.Code))
					if *pairPhone != "" && !asked {
						asked = true
						code, err := cli.PairPhone(ctx, *pairPhone, true, whatsmeow.PairClientChrome, "Chrome (Linux)")
						if err != nil {
							p.Send(statusMsg("pair code: " + err.Error()))
						} else {
							p.Send(pairCodeMsg(code))
						}
					}
				case "success":
					p.Send(loggedInMsg{})
				case "error":
					p.Send(statusMsg("pairing failed: " + item.Error.Error()))
				default:
					p.Send(statusMsg("login: " + item.Event))
				}
			}
		}()
	} else if err := cli.Connect(); err != nil {
		return err
	}
	defer cli.Disconnect()

	_, err = p.Run()
	return err
}
