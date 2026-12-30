package main

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"testing"

	"golang.org/x/sys/unix"
)

func openTerminal(t *testing.T) (keyboard, terminal *os.File) {
	t.Helper()
	keyboard, err := os.OpenFile("/dev/ptmx", os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		t.Skipf("no terminal: %v", err)
	}
	t.Cleanup(func() { keyboard.Close() })
	if err := unix.IoctlSetPointerInt(int(keyboard.Fd()), unix.TIOCSPTLCK, 0); err != nil {
		t.Fatal(err)
	}
	number, err := unix.IoctlGetUint32(int(keyboard.Fd()), unix.TIOCGPTN)
	if err != nil {
		t.Fatal(err)
	}
	terminal, err = os.OpenFile(fmt.Sprintf("/dev/pts/%d", number), os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { terminal.Close() })
	return keyboard, terminal
}

func startInTerminal(t *testing.T, terminal *os.File, script string) (cmd *exec.Cmd, output *bufio.Reader) {
	t.Helper()
	monitor := newFakeMonitor(t, nil)
	job := `trap 'echo interrupted' INT; echo ready; for i in $(seq 20); do sleep 0.05; done; echo done`
	cmd = hushCommand(t)
	cmd.Path = "/bin/sh"
	cmd.Args = []string{"sh", "-c", script, os.Args[0], "run", monitor.pingURL(), "--", "sh", "-c", job}
	cmd.Stdin = terminal
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	return cmd, bufio.NewReader(stdout)
}

func wantOneInterrupt(t *testing.T, cmd *exec.Cmd, output io.Reader) {
	t.Helper()
	rest, _ := io.ReadAll(output)
	_ = cmd.Wait()
	if strings.Count(string(rest), "interrupted") != 1 {
		t.Errorf("the job printed %q", rest)
	}
}

func TestPassesOnAnInterruptThatOnlyHushGot(t *testing.T) {
	t.Parallel()
	_, terminal := openTerminal(t)
	cmd, output := startInTerminal(t, terminal, `set -m; "$0" "$@" & echo $!; wait $!`)
	pid := 0
	for range 2 {
		line, _ := output.ReadString('\n')
		if number, err := strconv.Atoi(strings.TrimSpace(line)); err == nil {
			pid = number
		}
	}
	if pid == 0 {
		t.Fatal("the shell didn't print the number of hush")
	}
	_ = syscall.Kill(pid, syscall.SIGINT)
	wantOneInterrupt(t, cmd, output)
}

func TestLeavesCtrlCToTheTerminal(t *testing.T) {
	t.Parallel()
	keyboard, terminal := openTerminal(t)
	cmd, output := startInTerminal(t, terminal, `exec "$0" "$@"`)
	if line, _ := output.ReadString('\n'); line != "ready\n" {
		t.Fatalf("the job printed %q", line)
	}
	_, _ = keyboard.Write([]byte{3})
	wantOneInterrupt(t, cmd, output)
}
