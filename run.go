package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"time"
)

type startReport struct {
	delay time.Duration
	err   error
}

func run(options runOptions) int {
	monitor, err := newMonitor(options.target)
	if err != nil {
		warn("running the job without Hush Monitor: %v", err)
	}

	signal.Notify(make(chan os.Signal, 1), syscall.SIGPIPE)
	signals := make(chan os.Signal, 8)
	signal.Notify(signals, handledSignals()...)
	defer signal.Stop(signals)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	job := newJob(options)
	finished := make(chan struct{})
	started := make(chan startReport, 1)
	if monitor != nil {
		go func() {
			delay, err := monitor.ping(ctx, finished, "/start", nil)
			started <- startReport{delay, err}
		}()
	}

	began := time.Now()
	result := job.run(ctx, cancel, signals)
	took := time.Since(began)
	close(finished)
	if monitor == nil {
		return result.exitCode
	}

	start := <-started
	if _, err := monitor.ping(ctx, nil, result.signal(), result.report()); err != nil {
		warn("couldn't tell Hush Monitor how the job ended: %v", err)
	} else if start.err != nil {
		warn("couldn't tell Hush Monitor when the job started, so it doesn't know how long it ran: %v", start.err)
	} else if start.delay > took/10 {
		warn("Hush Monitor learned %.1fs late that the job started, so the run time it shows is too short", start.delay.Seconds())
	}
	return result.exitCode
}

func warn(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "hush: "+format+"\n", args...)
}
