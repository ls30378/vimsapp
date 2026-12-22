package whatsapp

import (
	"fmt"
	"os"
	"sync"
	"time"

	signallog "go.mau.fi/libsignal/logger"
	waLog "go.mau.fi/whatsmeow/util/log"
)

// signalLogger sends libsignal's logs to our log file. Its built-in logger prints every
// message to stdout, which lands in the middle of the TUI and shifts the screen.
type signalLogger struct{ log waLog.Logger }

func (l signalLogger) Debug(string, string)       {}
func (l signalLogger) Info(caller, msg string)    { l.log.Infof("%s %s", caller, msg) }
func (l signalLogger) Warning(caller, msg string) { l.log.Warnf("%s %s", caller, msg) }
func (l signalLogger) Error(caller, msg string)   { l.log.Errorf("%s %s", caller, msg) }
func (l signalLogger) Configure(string)           {}
func SetupSignalLog(log waLog.Logger) {
	var s signallog.Loggable = signalLogger{log}
	signallog.Setup(&s)
}

// fileLogger writes whatsmeow's logs to a file; stdout belongs to the TUI.
type fileLogger struct {
	f      *os.File
	module string
	mu     *sync.Mutex
}

// NewFileLogger opens (appending) a log file for whatsmeow and libsignal.
func NewFileLogger(path string) (waLog.Logger, error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, err
	}
	return &fileLogger{f: f, module: "wa", mu: &sync.Mutex{}}, nil
}

func (l *fileLogger) out(level, msg string, args ...any) {
	l.mu.Lock()
	defer l.mu.Unlock()
	_, _ = fmt.Fprintf(l.f, "%s [%s %s] %s\n", time.Now().Format("15:04:05.000"), l.module, level, fmt.Sprintf(msg, args...))
}
func (l *fileLogger) Warnf(msg string, args ...any)  { l.out("WARN", msg, args...) }
func (l *fileLogger) Errorf(msg string, args ...any) { l.out("ERROR", msg, args...) }
func (l *fileLogger) Infof(msg string, args ...any)  { l.out("INFO", msg, args...) }
func (l *fileLogger) Debugf(string, ...any)          {}
func (l *fileLogger) Sub(module string) waLog.Logger {
	return &fileLogger{f: l.f, module: l.module + "/" + module, mu: l.mu}
}
