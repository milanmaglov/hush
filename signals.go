package main

import (
	"os"
	"time"
)

const signalDelay = 100 * time.Millisecond

func forwardUntil(exited <-chan struct{}, signals <-chan os.Signal, process *os.Process) {
	for {
		select {
		case s := <-signals:
			forward(process, s)
		case <-exited:
			return
		}
	}
}

func stopOnSignal(signals <-chan os.Signal, stop func()) {
	ended := time.Now()
	for range signals {
		if time.Since(ended) > signalDelay {
			stop()
			return
		}
	}
}
