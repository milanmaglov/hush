//go:build unix

package main

import (
	"os"
	"os/signal"
	"syscall"
)

// handledSignals are those that would end hush before it reported the job.
func handledSignals() []os.Signal {
	var handled []os.Signal
	for _, s := range []os.Signal{
		syscall.SIGHUP, syscall.SIGINT, syscall.SIGQUIT, syscall.SIGTERM,
		syscall.SIGUSR1, syscall.SIGUSR2, syscall.SIGPIPE,
	} {
		// Handling an ignored one would undo nohup, for the job too.
		if !signal.Ignored(s) {
			handled = append(handled, s)
		}
	}
	return handled
}

// forward passes on a signal that only hush got.
func forward(process *os.Process, s os.Signal) {
	switch s {
	case syscall.SIGPIPE:
		// It is about hush's own output. The job gets one too when it writes more.
		return
	case syscall.SIGINT, syscall.SIGQUIT:
		// Ctrl-C in a terminal reaches the job as well, and many programs take a second one
		// as "stop without cleaning up".
		if hasTerminal() {
			return
		}
	}
	_ = process.Signal(s)
}

func hasTerminal() bool {
	terminal, err := os.Open("/dev/tty")
	if err != nil {
		return false
	}
	terminal.Close()
	return true
}
