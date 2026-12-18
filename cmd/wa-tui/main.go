// wa-tui is a terminal WhatsApp client that signs in as a linked device.
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"path/filepath"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/ls30378/wa-tui/internal/store"
	"github.com/ls30378/wa-tui/internal/theme"
	"github.com/ls30378/wa-tui/internal/ui"
	"github.com/ls30378/wa-tui/internal/whatsapp"
	"go.mau.fi/whatsmeow"
	wastore "go.mau.fi/whatsmeow/store"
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
	logger, err := whatsapp.NewFileLogger(filepath.Join(*dataDir, "wa-tui.log"))
	if err != nil {
		return err
	}
	cfg, err := theme.LoadConfig()
	if err != nil {
		return fmt.Errorf("config %s: %w", theme.ConfigPath(), err)
	}
	themes, order, err := cfg.LoadThemes()
	if err != nil {
		return fmt.Errorf("themes in %s: %w", theme.ConfigPath(), err)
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
	wastore.SetOSInfo("wa-tui", [3]uint32{0, 1, 0}) // the name shown under Linked devices on the phone
	cli := whatsmeow.NewClient(device, logger.Sub("client"))

	st, err := store.Open(filepath.Join(*dataDir, "messages.db"))
	if err != nil {
		return fmt.Errorf("message store: %w", err)
	}
	defer st.Close()

	whatsapp.SetupSignalLog(logger.Sub("signal"))

	wa := whatsapp.New(cli, st, logger)
	linking := cli.Store.ID == nil && !*offline
	p := tea.NewProgram(ui.New(wa, st, cfg, themes, order, linking), tea.WithAltScreen())
	wa.SetSender(p.Send)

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
	defer cli.Disconnect()

	_, err = p.Run()
	return err
}
