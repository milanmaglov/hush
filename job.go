package main

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"strconv"
	"syscall"
	"time"
)

const (
	// Hush Monitor keeps 10,240 bytes. The rest is for the note hush adds.
	maxOutput = 10_000

	// How long to read on after the job exits. A process it left in the background can hold
	// its output open forever.
	outputDelay = 3 * time.Second

	// What a shell exits with when it can't run a command.
	exitCannotRun = 126
	exitNotFound  = 127
	// Plus the number of the signal that ended it.
	exitSignal = 128
)

type job struct {
	command []string
	stdout  io.Writer
	stderr  io.Writer
	output  tail
}

func newJob(options runOptions) *job {
	j := &job{command: options.command, stdout: os.Stdout, stderr: os.Stderr}
	j.output.limit = maxOutput
	if options.noOutput {
		// The job writes straight to hush's own output.
		return j
	}
	j.stdout = io.MultiWriter(&j.output, passOn{os.Stdout})
	if sameFile(os.Stdout, os.Stderr) {
		// One writer is one pipe, which keeps the lines of both in order.
		j.stderr = j.stdout
	} else {
		j.stderr = io.MultiWriter(&j.output, passOn{os.Stderr})
	}
	return j
}

// passOn writes to hush's own output. A full disk there must not stop the job, so the only
// error it returns is that nobody reads the output any more, as in "hush run ... | head".
type passOn struct{ file *os.File }

func (p passOn) Write(data []byte) (int, error) {
	if _, err := p.file.Write(data); errors.Is(err, syscall.EPIPE) {
		return 0, err
	}
	return len(data), nil
}

func sameFile(a, b *os.File) bool {
	infoA, errA := a.Stat()
	infoB, errB := b.Stat()
	return errA == nil && errB == nil && os.SameFile(infoA, infoB)
}

type result struct {
	exitCode int
	// What the exit code alone doesn't say, for the alert.
	note string
}

// run runs the job to its end and passes it the signals that hush gets meanwhile.
func (j *job) run(signals <-chan os.Signal) result {
	cmd, err := j.start()
	if err != nil {
		warn("%v", err)
		code := exitCannotRun
		if errors.Is(err, exec.ErrNotFound) || errors.Is(err, fs.ErrNotExist) {
			code = exitNotFound
		}
		return result{exitCode: code, note: err.Error()}
	}

	exited := make(chan struct{})
	go func() {
		for {
			select {
			case s := <-signals:
				forward(cmd.Process, s)
			case <-exited:
				return
			}
		}
	}()
	// The error is about the exit code, read below, or about output that couldn't be copied,
	// which says nothing about the job.
	_ = cmd.Wait()
	close(exited)
	return resultOf(cmd.ProcessState)
}

func (j *job) start() (*exec.Cmd, error) {
	cmd := j.build(j.command[0], j.command[1:]...)
	err := cmd.Start()
	if errors.Is(err, syscall.ENOEXEC) {
		// A script without a #! line, which a shell runs by itself.
		cmd = j.build("/bin/sh", append([]string{cmd.Path}, j.command[1:]...)...)
		err = cmd.Start()
	}
	if err != nil {
		return nil, fmt.Errorf("couldn't start the job: %w", err)
	}
	return cmd, nil
}

func (j *job) build(name string, args ...string) *exec.Cmd {
	cmd := exec.Command(name, args...)
	if errors.Is(cmd.Err, exec.ErrDot) {
		// Go refuses a program found in the current folder. Windows, and a PATH with a dot
		// in it, would run it.
		cmd.Err = nil
	}
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, j.stdout, j.stderr
	cmd.WaitDelay = outputDelay
	return cmd
}

func resultOf(state *os.ProcessState) result {
	if status, ok := state.Sys().(syscall.WaitStatus); ok && status.Signaled() {
		return result{
			exitCode: exitSignal + int(status.Signal()),
			note:     fmt.Sprintf("the job was stopped by a signal: %v", status.Signal()),
		}
	}
	r := result{exitCode: state.ExitCode()}
	if !r.reportable() {
		r.note = fmt.Sprintf("the job exited with code %d (0x%X)", r.exitCode, uint32(r.exitCode))
	}
	return r
}

// reportable tells whether Hush Monitor takes the exit code. A crashed Windows program
// exits with a larger one.
func (r result) reportable() bool {
	return r.exitCode >= 0 && r.exitCode <= 255
}

// signal is the end of the ping URL that reports the result.
func (r result) signal() string {
	if !r.reportable() {
		return "/fail"
	}
	return "/" + strconv.Itoa(r.exitCode)
}

// report is the text sent with the result. The note is last, since an alert quotes the end.
func (j *job) report(r result) []byte {
	text := j.output.bytes()
	if r.note != "" {
		if len(text) > 0 && text[len(text)-1] != '\n' {
			text = append(text, '\n')
		}
		text = append(text, "hush: "+r.note+"\n"...)
	}
	return text
}
