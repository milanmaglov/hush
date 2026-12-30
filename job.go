package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"strconv"
	"sync"
	"syscall"
)

const (
	maxOutput = 10_000

	exitCannotRun = 126
	exitNotFound  = 127
	exitSignal    = 128
)

type job struct {
	command  []string
	noOutput bool
	output   *tail
}

func newJob(options runOptions) *job {
	return &job{command: options.command, noOutput: options.noOutput, output: newTail(maxOutput)}
}

type result struct {
	exitCode int
	note     string
	output   []byte
}

func (j *job) run(ctx context.Context, stop func(), signals <-chan os.Signal) result {
	cmd, streams, err := j.start()
	if err != nil {
		go stopOnSignal(signals, stop)
		note := fmt.Sprintf("couldn't start the job: %v", err)
		warn("%s", note)
		code := exitCannotRun
		if errors.Is(err, exec.ErrNotFound) || errors.Is(err, fs.ErrNotExist) {
			code = exitNotFound
		}
		return result{exitCode: code, note: note}
	}

	exited := make(chan struct{})
	go func() {
		forwardUntil(exited, signals, cmd.Process)
		stopOnSignal(signals, stop)
	}()
	copied := make(chan struct{})
	go func() {
		var copies sync.WaitGroup
		for _, s := range streams {
			copies.Go(func() { s.copy(ctx, exited) })
		}
		copies.Wait()
		close(copied)
	}()

	state, err := cmd.Process.Wait()
	close(exited)
	if err != nil {
		return result{exitCode: exitCannotRun, note: fmt.Sprintf("couldn't learn how the job ended: %v", err)}
	}
	r := resultOf(state)
	select {
	case <-copied:
		r.output = j.output.finish()
	case <-ctx.Done():
	}
	return r
}

func (j *job) start() (*exec.Cmd, []stream, error) {
	cmd, streams, err := j.launch(j.command[0], j.command[1:]...)
	if errors.Is(err, syscall.ENOEXEC) {
		return j.launch("/bin/sh", append([]string{cmd.Path}, j.command[1:]...)...)
	}
	return cmd, streams, err
}

func (j *job) launch(name string, args ...string) (*exec.Cmd, []stream, error) {
	cmd := exec.Command(name, args...)
	if errors.Is(cmd.Err, exec.ErrDot) {
		cmd.Err = nil
	}
	cmd.Stdin = os.Stdin
	streams, err := j.connect(cmd)
	if err != nil {
		return cmd, nil, err
	}
	return cmd, streams, cmd.Start()
}

func (j *job) connect(cmd *exec.Cmd) ([]stream, error) {
	if j.noOutput {
		cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
		return nil, nil
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	streams := []stream{{stdout, io.MultiWriter(j.output, passOn{os.Stdout})}}
	if sameFile(os.Stdout, os.Stderr) {
		cmd.Stderr = cmd.Stdout
		return streams, nil
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return nil, err
	}
	return append(streams, stream{stderr, io.MultiWriter(j.output, passOn{os.Stderr})}), nil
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

func (r result) reportable() bool {
	return r.exitCode >= 0 && r.exitCode <= 255
}

func (r result) signal() string {
	if !r.reportable() {
		return "/fail"
	}
	return "/" + strconv.Itoa(r.exitCode)
}

func (r result) report() []byte {
	text := r.output
	if r.note != "" {
		if len(text) > 0 && text[len(text)-1] != '\n' {
			text = append(text, '\n')
		}
		text = append(text, "hush: "+r.note+"\n"...)
	}
	return text
}
