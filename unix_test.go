//go:build unix

package main

import (
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// startDetached starts hush without a terminal, as cron and Docker do, and waits for its job
// to run.
func startDetached(t *testing.T, cmd *exec.Cmd) {
	t.Helper()
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	if line := readLine(t, stdout); line != "ready" {
		t.Fatalf("the job printed %q", line)
	}
}

func TestPassesSignalsToTheJobAndReportsThem(t *testing.T) {
	t.Parallel()
	for _, s := range []syscall.Signal{syscall.SIGTERM, syscall.SIGINT, syscall.SIGUSR1} {
		// SIGUSR1 has another number on macOS.
		code := 128 + int(s)
		monitor := newFakeMonitor(t, nil)
		cmd := hushCommand(t, "run", monitor.pingURL(), "--", "sh", "-c", "echo ready; exec sleep 30")
		startDetached(t, cmd)
		_ = cmd.Process.Signal(s)
		_ = cmd.Wait()

		if got := cmd.ProcessState.ExitCode(); got != code {
			t.Errorf("%v: exited with %d, want %d", s, got, code)
		}
		last := monitor.received()[1]
		if last.signal != "/"+strconv.Itoa(code) || !strings.HasPrefix(last.body, "ready\nhush: the job was stopped by a signal: ") {
			t.Errorf("%v: got %q", s, last)
		}
	}
}

func TestAJobThatHandlesTheSignalDecidesTheResult(t *testing.T) {
	t.Parallel()
	monitor := newFakeMonitor(t, nil)
	script := `trap 'echo cleaned up; exit 0' TERM; echo ready; while :; do sleep 0.05; done`
	cmd := hushCommand(t, "run", monitor.pingURL(), "--", "sh", "-c", script)
	startDetached(t, cmd)
	_ = cmd.Process.Signal(syscall.SIGTERM)
	_ = cmd.Wait()

	if last := monitor.received()[1]; last != (ping{"POST", "/0", "ready\ncleaned up\n"}) {
		t.Errorf("got %q", last)
	}
}

func TestASignalAfterTheJobStopsTheReports(t *testing.T) {
	t.Parallel()
	reporting := make(chan struct{}, 1)
	release := make(chan struct{})
	monitor := newFakeMonitor(t, func(signal string, _ int) int {
		if signal == "/0" {
			reporting <- struct{}{}
			<-release
		}
		return http.StatusOK
	})
	defer close(release)
	cmd := hushCommand(t, "run", monitor.pingURL(), "--", "echo", "ready")
	startDetached(t, cmd)
	<-reporting
	begin := time.Now()
	_ = cmd.Process.Signal(syscall.SIGTERM)
	_ = cmd.Wait()
	if took := time.Since(begin); took > 5*time.Second || cmd.ProcessState.ExitCode() != 0 {
		t.Errorf("exited with %d after %v", cmd.ProcessState.ExitCode(), took)
	}
}

func TestRespectsNohup(t *testing.T) {
	t.Parallel()
	monitor := newFakeMonitor(t, nil)
	cmd := hushCommand(t, "run", monitor.pingURL(), "--", "sh", "-c", "echo ready; sleep 0.5; echo survived")
	cmd.Args = append([]string{"nohup", cmd.Path}, cmd.Args[1:]...)
	cmd.Path, _ = exec.LookPath("nohup")
	startDetached(t, cmd)
	_ = cmd.Process.Signal(syscall.SIGHUP)
	_ = cmd.Wait()
	if last := monitor.received()[1]; last.signal != "/0" || last.body != "ready\nsurvived\n" {
		t.Errorf("got %q", last)
	}
}

func TestRunsAScriptWithoutAShebang(t *testing.T) {
	t.Parallel()
	monitor := newFakeMonitor(t, nil)
	script := filepath.Join(t.TempDir(), "backup.sh")
	if err := os.WriteFile(script, []byte("echo \"$1\"\nexit 4\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	got := runHush(t, hushCommand(t, "run", monitor.pingURL(), "--", script, "copied"))
	if want := (outcome{4, "copied\n", ""}); got != want {
		t.Errorf("got %+v, want %+v", got, want)
	}
}

func TestReportsAFileThatIsNotExecutable(t *testing.T) {
	t.Parallel()
	monitor := newFakeMonitor(t, nil)
	script := filepath.Join(t.TempDir(), "backup.sh")
	if err := os.WriteFile(script, []byte("#!/bin/sh\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	got := runHush(t, hushCommand(t, "run", monitor.pingURL(), "--", script))
	if got.code != 126 || monitor.received()[1].signal != "/126" {
		t.Errorf("got %+v and %q", got, monitor.received())
	}
}

func TestAFullDiskDoesNotStopTheJob(t *testing.T) {
	t.Parallel()
	full, err := os.OpenFile("/dev/full", os.O_WRONLY, 0)
	if err != nil {
		t.Skip("this system has no /dev/full")
	}
	defer full.Close()
	monitor := newFakeMonitor(t, nil)
	cmd := hushCommand(t, "run", monitor.pingURL(), "--", "sh", "-c", "echo one; sleep 0.2; echo two; sleep 0.2; echo three")
	cmd.Stdout = full
	_ = cmd.Run()
	if last := monitor.received()[1]; last != (ping{"POST", "/0", "one\ntwo\nthree\n"}) {
		t.Errorf("got %q", last)
	}
}

func TestReportsAJobWhoseOutputNobodyReads(t *testing.T) {
	t.Parallel()
	monitor := newFakeMonitor(t, nil)
	cmd := hushCommand(t, "run", monitor.pingURL(), "--", "sh", "-c", "while echo line; do sleep 0.01; done; exit 5")
	read, write, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	cmd.Stdout = write
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	write.Close()
	readLine(t, read)
	read.Close()
	_ = cmd.Wait()
	// As in "job | head -1": the job gets SIGPIPE, unless it was started with it ignored.
	if last := monitor.received()[1].signal; last != "/141" && last != "/5" {
		t.Errorf("got %q", last)
	}
}
