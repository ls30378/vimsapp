package main

import (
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
func setupSignalLog(log waLog.Logger) {
	var s signallog.Loggable = signalLogger{log}
	signallog.Setup(&s)
}
