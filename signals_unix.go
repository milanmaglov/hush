//go:build unix

package main

import (
	"os"
	"os/signal"
	"syscall"

	"golang.org/x/sys/unix"
)

func handledSignals() []os.Signal {
	var handled []os.Signal
	for _, s := range []os.Signal{
		syscall.SIGHUP, syscall.SIGINT, syscall.SIGQUIT, syscall.SIGTERM,
		syscall.SIGUSR1, syscall.SIGUSR2,
	} {
		if !signal.Ignored(s) {
			handled = append(handled, s)
		}
	}
	return handled
}

func forward(process *os.Process, s os.Signal) {
	fromKeyboard := s == syscall.SIGINT || s == syscall.SIGQUIT
	if fromKeyboard && inForeground() {
		return
	}
	_ = process.Signal(s)
}

func inForeground() bool {
	terminal, err := os.Open("/dev/tty")
	if err != nil {
		return false
	}
	defer terminal.Close()
	group, err := unix.IoctlGetInt(int(terminal.Fd()), unix.TIOCGPGRP)
	return err == nil && group == unix.Getpgrp()
}
