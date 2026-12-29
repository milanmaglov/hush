package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
)

// run runs the job and reports it. It returns the job's exit code whatever happens to the
// reports: hush in front of a command must not change how the command ends.
func run(options runOptions) int {
	monitor, err := newMonitor(options.target)
	if err != nil {
		warn("running the job without Hush Monitor: %v", err)
	}

	signals := make(chan os.Signal, 8)
	signal.Notify(signals, handledSignals()...)
	defer signal.Stop(signals)
	// Cancelled by a signal that comes after the job, when only the reports are left.
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	job := newJob(options)
	finished := make(chan struct{})
	started := make(chan error, 1)
	if monitor != nil {
		// Alongside the job, which shouldn't wait for the network.
		go func() { started <- monitor.ping(ctx, finished, "/start", nil) }()
	}

	result := job.run(signals)
	close(finished)
	if monitor == nil {
		return result.exitCode
	}
	go func() {
		select {
		case <-signals:
			cancel()
		case <-ctx.Done():
		}
	}()

	// A /start that arrives after the result would look like a new run that never ends.
	startErr := <-started
	if err := monitor.ping(ctx, nil, result.signal(), job.report(result)); err != nil {
		warn("couldn't tell Hush Monitor how the job ended: %v", err)
	} else if startErr != nil {
		warn("couldn't tell Hush Monitor when the job started, so it doesn't know how long it ran: %v", startErr)
	}
	return result.exitCode
}

func warn(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "hush: "+format+"\n", args...)
}
