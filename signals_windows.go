package main

import (
	"os"
	"syscall"
)

// handledSignals are those that would end hush before it reported the job.
func handledSignals() []os.Signal {
	return []os.Signal{os.Interrupt, syscall.SIGTERM}
}

// forward does nothing: Windows sends these to every program in the console, the job
// included.
func forward(*os.Process, os.Signal) {}
