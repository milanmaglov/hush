package main

import (
	"bufio"
	"bytes"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

const (
	testKey = "9c1a8a3a-1111-4222-8333-444455556666"

	fillSize = 120_000
)

func TestMain(m *testing.M) {
	if len(os.Args) > 2 && os.Args[1] == "test-job" {
		os.Exit(testJob(os.Args[2], os.Args[3:]))
	}
	if os.Getenv("HUSH_TEST") != "" {
		firstWait, _ = time.ParseDuration(os.Getenv("HUSH_TEST"))
		outputDelay = 500 * time.Millisecond
		os.Exit(hush(os.Args[1:]))
	}
	os.Exit(m.Run())
}

func testJob(name string, args []string) int {
	switch name {
	case "exit":
		code, _ := strconv.Atoi(args[0])
		return code
	case "print":
		for i, text := range args {
			fmt.Fprintln([]*os.File{os.Stdout, os.Stderr}[i%2], text)
		}
		return 3
	case "long":
		fmt.Print(strings.Repeat("ш", maxOutput), "the end")
	case "echo":
		_, _ = io.Copy(os.Stdout, os.Stdin)
	case "fill":
		fmt.Print(strings.Repeat("x", fillSize))
	case "leave-child":
		child := exec.Command(os.Args[0], "test-job", args[0])
		child.Stdout = os.Stdout
		if err := child.Start(); err != nil {
			return 1
		}
		fmt.Println(child.Process.Pid)
	case "sleep":
		time.Sleep(30 * time.Second)
	case "nap":
		time.Sleep(time.Second)
	case "chatter":
		for range 600 {
			fmt.Println("still here")
			time.Sleep(50 * time.Millisecond)
		}
	}
	return 0
}

type ping struct{ method, signal, body string }

type fakeMonitor struct {
	*httptest.Server
	mu    sync.Mutex
	pings []ping
}

func newFakeMonitor(t *testing.T, answer func(signal string, number int) int) *fakeMonitor {
	t.Helper()
	f := &fakeMonitor{}
	f.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		signal := strings.TrimPrefix(r.URL.Path, "/api/ping/"+testKey)
		f.mu.Lock()
		f.pings = append(f.pings, ping{r.Method, signal, string(body)})
		number := len(f.pings)
		f.mu.Unlock()
		if answer != nil {
			w.WriteHeader(answer(signal, number))
		}
	}))
	t.Cleanup(f.Close)
	return f
}

func (f *fakeMonitor) pingURL() string { return f.URL + "/api/ping/" + testKey }

func (f *fakeMonitor) received() []ping {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.pings)
}

func hushCommand(t *testing.T, args ...string) *exec.Cmd {
	t.Helper()
	cmd := exec.Command(os.Args[0], args...)
	cmd.Env = append(os.Environ(), "HUSH_TEST=1ms", "HUSH_PING_KEY=", "GORACE=atexit_sleep_ms=0")
	return cmd
}

func testJobArgs(target, name string, args ...string) []string {
	return append([]string{"run", target, "--", os.Args[0], "test-job", name}, args...)
}

type outcome struct {
	code           int
	stdout, stderr string
}

func runHush(t *testing.T, cmd *exec.Cmd) outcome {
	t.Helper()
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil && cmd.ProcessState == nil {
		t.Fatal(err)
	}
	return outcome{cmd.ProcessState.ExitCode(), stdout.String(), stderr.String()}
}

func wantPings(t *testing.T, got []ping, want ...ping) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Errorf("pings:\n got %q\nwant %q", got, want)
	}
}

func TestReportsStartExitStatusAndOutput(t *testing.T) {
	t.Parallel()
	monitor := newFakeMonitor(t, nil)
	got := runHush(t, hushCommand(t, testJobArgs(monitor.pingURL(), "print", "copying")...))

	if want := (outcome{3, "copying\n", ""}); got != want {
		t.Errorf("got %+v, want %+v", got, want)
	}
	wantPings(t, monitor.received(), ping{"POST", "/start", ""}, ping{"POST", "/3", "copying\n"})
}

func TestReportsSuccess(t *testing.T) {
	t.Parallel()
	monitor := newFakeMonitor(t, nil)
	got := runHush(t, hushCommand(t, testJobArgs(monitor.pingURL(), "exit", "0")...))

	if want := (outcome{}); got != want {
		t.Errorf("got %+v, want %+v", got, want)
	}
	wantPings(t, monitor.received(), ping{"POST", "/start", ""}, ping{"POST", "/0", ""})
}

func TestKeepsStdoutAndStderrInOrderInOneFile(t *testing.T) {
	t.Parallel()
	monitor := newFakeMonitor(t, nil)
	log, err := os.Create(filepath.Join(t.TempDir(), "log"))
	if err != nil {
		t.Fatal(err)
	}
	defer log.Close()
	lines := strings.Fields("1 2 3 4 5 6 7 8 9 10 11 12")
	cmd := hushCommand(t, testJobArgs(monitor.pingURL(), "print", lines...)...)
	cmd.Stdout, cmd.Stderr = log, log
	_ = cmd.Run()

	want := strings.Join(lines, "\n") + "\n"
	written, _ := os.ReadFile(log.Name())
	if string(written) != want {
		t.Errorf("wrote %q, want %q", written, want)
	}
	if pings := monitor.received(); pings[len(pings)-1].body != want {
		t.Errorf("sent %q, want %q", pings[len(pings)-1].body, want)
	}
}

func TestSendsTheEndOfALongOutput(t *testing.T) {
	t.Parallel()
	monitor := newFakeMonitor(t, nil)
	got := runHush(t, hushCommand(t, testJobArgs(monitor.pingURL(), "long")...))

	if want := strings.Repeat("ш", maxOutput) + "the end"; got.stdout != want {
		t.Errorf("printed %d bytes, want %d", len(got.stdout), len(want))
	}
	body := monitor.received()[1].body
	if want := strings.Repeat("ш", (maxOutput-len("the end"))/2) + "the end"; body != want {
		t.Errorf("sent %d bytes starting with %q, want %d", len(body), body[:4], len(want))
	}
}

func TestTailTakesStdoutAndStderrAtTheSameTime(t *testing.T) {
	t.Parallel()
	const writes = 1000
	kept := newTail(2*writes*len("out\n") - 1)
	var wg sync.WaitGroup
	for _, line := range []string{"out\n", "err\n"} {
		wg.Go(func() {
			buffer := make([]byte, len(line))
			for range writes {
				copy(buffer, line)
				_, _ = kept.Write(buffer)
				clear(buffer)
			}
		})
	}
	wg.Wait()

	lines := strings.Split(strings.TrimSuffix(string(kept.finish()), "\n"), "\n")
	counts := map[string]int{}
	for _, line := range lines[1:] {
		counts[line]++
	}
	if len(lines) != 2*writes || counts["out"]+counts["err"] != 2*writes-1 {
		t.Errorf("got %d lines: %v", len(lines), counts)
	}
}

func TestNoOutputKeepsTheOutputPrivate(t *testing.T) {
	t.Parallel()
	monitor := newFakeMonitor(t, nil)
	args := append([]string{"run", "--no-output"}, testJobArgs(monitor.pingURL(), "print", "secret")[1:]...)
	got := runHush(t, hushCommand(t, args...))

	if want := (outcome{3, "secret\n", ""}); got != want {
		t.Errorf("got %+v, want %+v", got, want)
	}
	wantPings(t, monitor.received(), ping{"POST", "/start", ""}, ping{"POST", "/3", ""})
}

func TestPassesInputToTheJob(t *testing.T) {
	t.Parallel()
	monitor := newFakeMonitor(t, nil)
	cmd := hushCommand(t, testJobArgs(monitor.pingURL(), "echo")...)
	cmd.Stdin = strings.NewReader("typed")
	if got := runHush(t, cmd); got.stdout != "typed" {
		t.Errorf("the job read %q", got.stdout)
	}
}

func TestTakesThePingURLFromTheEnvironment(t *testing.T) {
	t.Parallel()
	monitor := newFakeMonitor(t, nil)
	cmd := hushCommand(t, "run", "--", os.Args[0], "test-job", "exit", "0")
	cmd.Env = append(cmd.Env, "HUSH_PING_KEY="+monitor.pingURL())
	runHush(t, cmd)
	if len(monitor.received()) != 2 {
		t.Errorf("got %q", monitor.received())
	}
}

func TestReportsACommandThatDoesNotExist(t *testing.T) {
	t.Parallel()
	monitor := newFakeMonitor(t, nil)
	got := runHush(t, hushCommand(t, "run", monitor.pingURL(), "--", "no-such-command-here"))

	if got.code != 127 || !strings.Contains(got.stderr, "couldn't start the job") {
		t.Errorf("got %+v", got)
	}
	last := monitor.received()[1]
	if last.signal != "/127" || !strings.Contains(last.body, "no-such-command-here") {
		t.Errorf("got %q", last)
	}
}

func TestTheJobRunsWithoutHushMonitor(t *testing.T) {
	t.Parallel()
	closed := httptest.NewServer(nil)
	closed.Close()
	unknown := newFakeMonitor(t, func(string, int) int { return http.StatusNotFound })
	for name, test := range map[string]struct{ target, warning string }{
		"unreachable":  {closed.URL + "/api/ping/" + testKey, "couldn't tell Hush Monitor how the job ended"},
		"unknown key":  {unknown.pingURL(), "no monitor has this ping key"},
		"mistyped key": {"9c1a8a3a", "the ping key isn't valid"},
		"no key":       {"", "there is no ping key"},
	} {
		t.Run(name, func(t *testing.T) {
			got := runHush(t, hushCommand(t, testJobArgs(test.target, "print", "copying")...))
			if got.code != 3 || got.stdout != "copying\n" {
				t.Errorf("got %+v", got)
			}
			if !strings.Contains(got.stderr, test.warning) || strings.Count(got.stderr, "\n") != 1 {
				t.Errorf("warned %q, want one line with %q", got.stderr, test.warning)
			}
			if strings.Contains(got.stderr, testKey) {
				t.Errorf("the warning has the ping key: %q", got.stderr)
			}
		})
	}
}

func TestTriesAgain(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct{ status, results int }{
		"server error": {http.StatusBadGateway, attempts},
		"rate limit":   {http.StatusTooManyRequests, attempts},
		"refused":      {http.StatusMethodNotAllowed, 1},
	} {
		t.Run(name, func(t *testing.T) {
			monitor := newFakeMonitor(t, func(string, int) int { return test.status })
			runHush(t, hushCommand(t, testJobArgs(monitor.pingURL(), "print", "copying")...))
			var results int
			for _, p := range monitor.received() {
				if p == (ping{"POST", "/3", "copying\n"}) {
					results++
				}
			}
			if results != test.results {
				t.Errorf("sent the result %d times, want %d", results, test.results)
			}
		})
	}

	t.Run("until it works", func(t *testing.T) {
		var failures int
		monitor := newFakeMonitor(t, func(signal string, _ int) int {
			if signal == "/0" && failures < 2 {
				failures++
				return http.StatusServiceUnavailable
			}
			return http.StatusOK
		})
		got := runHush(t, hushCommand(t, testJobArgs(monitor.pingURL(), "exit", "0")...))
		if got.stderr != "" || len(monitor.received()) != 4 {
			t.Errorf("got %+v and %q", got, monitor.received())
		}
	})
}

func TestTheResultNeverOvertakesTheStart(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	var ended []string
	monitor := newFakeMonitor(t, func(signal string, _ int) int {
		if signal == "/start" {
			time.Sleep(300 * time.Millisecond)
		}
		mu.Lock()
		defer mu.Unlock()
		ended = append(ended, signal)
		return http.StatusOK
	})
	runHush(t, hushCommand(t, testJobArgs(monitor.pingURL(), "exit", "0")...))
	if !slices.Equal(ended, []string{"/start", "/0"}) {
		t.Errorf("answered %q", ended)
	}
}

func TestSaysWhenOnlyTheStartIsMissing(t *testing.T) {
	t.Parallel()
	monitor := newFakeMonitor(t, func(signal string, _ int) int {
		if signal == "/start" {
			return http.StatusForbidden
		}
		return http.StatusOK
	})
	got := runHush(t, hushCommand(t, testJobArgs(monitor.pingURL(), "exit", "0")...))
	if got.code != 0 || !strings.Contains(got.stderr, "when the job started") {
		t.Errorf("got %+v", got)
	}
}

func TestDoesNotWaitForAProcessLeftInTheBackground(t *testing.T) {
	t.Parallel()
	for _, child := range []string{"sleep", "chatter"} {
		t.Run(child, func(t *testing.T) {
			t.Parallel()
			leaveInTheBackground(t, child)
		})
	}
}

func leaveInTheBackground(t *testing.T, name string) {
	t.Helper()
	monitor := newFakeMonitor(t, nil)
	begin := time.Now()
	got := runHush(t, hushCommand(t, testJobArgs(monitor.pingURL(), "leave-child", name)...))
	took := time.Since(begin)

	var pid int
	_, err := fmt.Sscan(strings.ReplaceAll(got.stdout, "still here", ""), &pid)
	if err != nil {
		t.Fatalf("got %+v, want the number of the process left behind", got)
	}
	if child, err := os.FindProcess(pid); err == nil {
		_ = child.Kill()
		_, _ = child.Wait()
	}
	if took > 15*time.Second {
		t.Errorf("took %v", took)
	}
	if pings := monitor.received(); got.code != 0 || pings[len(pings)-1].signal != "/0" {
		t.Errorf("got %+v and %q", got, pings)
	}
}

func TestCommandLine(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		args           []string
		code           int
		stdout, stderr string
	}{
		{nil, 2, "", "Usage:"},
		{[]string{"help"}, 0, "hush help", ""},
		{[]string{"run", "--help"}, 0, "Usage:", ""},
		{[]string{"version"}, 0, "hush dev", ""},
		{[]string{"walk"}, 2, "", `unknown command "walk"`},
		{[]string{"run", testKey, "backup.sh"}, 2, "", "put -- before the command"},
		{[]string{"run", testKey, "--"}, 2, "", "there is no command after --"},
		{[]string{"run", testKey, "extra", "--", "backup.sh"}, 2, "", `unexpected "extra"`},
		{[]string{"run", "--loud", testKey, "--", "backup.sh"}, 2, "", "-loud"},
	} {
		got := runHush(t, hushCommand(t, test.args...))
		if got.code != test.code || !strings.Contains(got.stdout, test.stdout) || !strings.Contains(got.stderr, test.stderr) ||
			(test.stdout == "") != (got.stdout == "") || (test.stderr == "") != (got.stderr == "") {
			t.Errorf("hush %q: got %+v", test.args, got)
		}
	}
}

func TestParseRun(t *testing.T) {
	t.Setenv("HUSH_PING_KEY", "from-env")
	for _, args := range [][]string{
		{"key", "--no-output", "--", "job", "--no-output", "--", "x"},
		{"--no-output", "key", "--", "job", "--no-output", "--", "x"},
	} {
		got, err := parseRun(args)
		if err != nil || got.target != "key" || !got.noOutput ||
			!slices.Equal(got.command, []string{"job", "--no-output", "--", "x"}) {
			t.Errorf("%q: got %+v, %v", args, got, err)
		}
	}
	if got, err := parseRun([]string{"--", "job"}); err != nil || got.target != "from-env" || got.noOutput {
		t.Errorf("got %+v, %v", got, err)
	}
}

func TestPingTarget(t *testing.T) {
	t.Parallel()
	const url = "https://api.hushmonitor.dev/api/ping/" + testKey
	for _, target := range []string{testKey, url, url + "/", " " + testKey + "\n"} {
		if m, err := newMonitor(target); err != nil || m.url.String() != url {
			t.Errorf("%q: got %+v, %v", target, m, err)
		}
	}
	for _, target := range []string{url + "/fail", "ftp://example.com/" + testKey, "https:///" + testKey, "https://hushmonitor.dev"} {
		if _, err := newMonitor(target); err == nil {
			t.Errorf("%q was accepted", target)
		}
	}
}

func TestWaitsForASlowReader(t *testing.T) {
	t.Parallel()
	monitor := newFakeMonitor(t, nil)
	cmd := hushCommand(t, testJobArgs(monitor.pingURL(), "fill")...)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	time.Sleep(1500 * time.Millisecond)
	got, _ := io.ReadAll(stdout)
	_ = cmd.Wait()
	if len(got) != fillSize {
		t.Errorf("read %d bytes, want %d", len(got), fillSize)
	}
	wantPings(t, monitor.received(), ping{"POST", "/start", ""}, ping{"POST", "/0", strings.Repeat("x", maxOutput)})
}

func TestKeepsStdoutAndStderrApart(t *testing.T) {
	t.Parallel()
	monitor := newFakeMonitor(t, nil)
	got := runHush(t, hushCommand(t, testJobArgs(monitor.pingURL(), "print", "out", "err")...))
	if want := (outcome{3, "out\n", "err\n"}); got != want {
		t.Errorf("got %+v, want %+v", got, want)
	}
}

func TestKeepsTheQueryOfThePingURL(t *testing.T) {
	t.Parallel()
	addresses := make(chan string, 2)
	server := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		addresses <- r.URL.String()
	}))
	t.Cleanup(server.Close)
	target := "/api/ping/" + testKey
	runHush(t, hushCommand(t, testJobArgs(server.URL+target+"?token=x#top", "exit", "3")...))
	for _, want := range []string{target + "/start?token=x", target + "/3?token=x"} {
		if got := <-addresses; got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
}

func TestFollowsARedirectWithTheOutput(t *testing.T) {
	t.Parallel()
	for _, status := range []int{301, 302, 303, 307, 308} {
		monitor := newFakeMonitor(t, nil)
		old := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, monitor.URL+r.URL.Path, status)
		}))
		t.Cleanup(old.Close)
		got := runHush(t, hushCommand(t, testJobArgs(old.URL+"/api/ping/"+testKey, "print", "copying")...))
		if want := (outcome{3, "copying\n", ""}); got != want {
			t.Errorf("%d: got %+v, want %+v", status, got, want)
		}
		wantPings(t, monitor.received(), ping{"POST", "/start", ""}, ping{"POST", "/3", "copying\n"})
	}
}

func TestGivesUpOnARedirectLoop(t *testing.T) {
	t.Parallel()
	loop := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, r.URL.Path, http.StatusFound)
	}))
	t.Cleanup(loop.Close)
	got := runHush(t, hushCommand(t, testJobArgs(loop.URL+"/api/ping/"+testKey, "exit", "3")...))
	if got.code != 3 || !strings.Contains(got.stderr, "it redirects too many times") {
		t.Errorf("got %+v", got)
	}
}

func TestSaysWhenTheStartWasLate(t *testing.T) {
	t.Parallel()
	monitor := newFakeMonitor(t, func(_ string, number int) int {
		if number == 1 {
			return http.StatusServiceUnavailable
		}
		return http.StatusOK
	})
	cmd := hushCommand(t, testJobArgs(monitor.pingURL(), "nap")...)
	cmd.Env = append(cmd.Env, "HUSH_TEST=400ms")
	got := runHush(t, cmd)
	if got.code != 0 || !strings.Contains(got.stderr, "late that the job started") {
		t.Errorf("got %+v", got)
	}
	wantPings(t, monitor.received(), ping{"POST", "/start", ""}, ping{"POST", "/start", ""}, ping{"POST", "/0", ""})
}

func TestASignalThatEndedTheJobDoesNotStopTheReports(t *testing.T) {
	t.Parallel()
	signals := make(chan os.Signal, 1)
	stopped := make(chan struct{})
	signals <- os.Interrupt
	go stopOnSignal(signals, func() { close(stopped) })
	select {
	case <-stopped:
		t.Fatal("stopped by the signal that ended the job")
	case <-time.After(3 * signalDelay):
	}
	signals <- os.Interrupt
	select {
	case <-stopped:
	case <-time.After(5 * time.Second):
		t.Error("a later signal didn't stop the reports")
	}
}

func TestReportsAWindowsCrashAsAFailure(t *testing.T) {
	t.Parallel()
	crash := result{exitCode: 0xC0000005}
	if crash.signal() != "/fail" {
		t.Errorf("got %q", crash.signal())
	}
	if (result{exitCode: 255}).signal() != "/255" {
		t.Error("255 is an ordinary exit status")
	}
}

func readLine(t *testing.T, r io.Reader) string {
	t.Helper()
	line, err := bufio.NewReader(r).ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(line)
}
