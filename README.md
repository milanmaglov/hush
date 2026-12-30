# hush

Put `hush run` in front of a cron job or any other command, and
[Hush Monitor](https://hushmonitor.dev) learns when it started, how long it ran, its exit
status and the end of its output.

```bash
# before
0 3 * * * /opt/backup.sh

# after
0 3 * * * /usr/local/bin/hush run <ping key> -- /opt/backup.sh
```

The job runs as before:

- It runs even when Hush Monitor can't be reached or the ping key is wrong. hush then says so
  on stderr.
- It doesn't wait for the network. Only hush stays a little longer, to report the result.
- hush exits with the job's exit status, and passes on its input and output.
- Signals such as the SIGTERM of `docker stop` reach the job.

## Install

hush is one file that needs nothing else. Download it for your system from the
[latest release](https://github.com/milanmaglov/hush/releases/latest), e.g. on Linux:

```bash
sudo curl -fsSL -o /usr/local/bin/hush \
  https://github.com/milanmaglov/hush/releases/latest/download/hush-linux-amd64
sudo chmod +x /usr/local/bin/hush
```

With Go: `go install github.com/milanmaglov/hush@latest`.

## Use

```
hush run [--no-output] [<ping key or URL>] -- <command> [<argument>...]
```

The ping key is the last part of the ping URL in the dashboard. The whole URL works too, and
is how you use hush with your own Hush Monitor server. Without either, hush reads
`HUSH_PING_KEY`, which can hold either.

**Cron** has a short `PATH`, so give the full path of hush.

**Pipes, `&&` and `cd`** belong to the shell, which would apply them to hush instead of the
job. Run a shell:

```bash
hush run <ping key> -- sh -c 'cd /app && ./backup.sh | gzip > backup.gz'
```

**systemd:**

```ini
[Service]
Type=oneshot
ExecStart=/usr/local/bin/hush run <ping key> -- /opt/backup.sh
KillMode=mixed
SuccessExitStatus=143
```

With the last two lines `systemctl stop` works as it does without hush: the job gets one SIGTERM
instead of two, and a stopped job doesn't count as a failed service.

**Docker and Kubernetes:** copy the file into the image. It works in images without `curl`, a
shell or root certificates.

```dockerfile
COPY hush /usr/local/bin/hush
CMD ["hush", "run", "--", "/app/backup"]
```

**Windows Task Scheduler:**

```bat
schtasks /Create /TN "Nightly backup" /SC DAILY /ST 03:00 /RU SYSTEM ^
  /TR "C:\hush\hush.exe run <ping key> -- C:\jobs\backup.exe"
```

A PowerShell script needs `powershell -NoProfile -File C:\jobs\backup.ps1` after the `--`.

## How it works

1. hush starts the job and, at the same time, tells Hush Monitor that it started.
2. While the job runs, hush passes its output on and remembers the end of it.
3. When the job ends, hush sends its exit status and the end of the output. The start always
   arrives first, so Hush Monitor can tell how long the job ran.
4. hush exits with the job's exit status, so whatever started it sees no difference.

| File | What it does |
| --- | --- |
| `main.go` | reads the command line; everything after `--` belongs to the job |
| `run.go` | the steps above |
| `job.go` | starts the job, and turns the way it ended into an exit status |
| `output.go` | passes the job's output on |
| `samefile_unix.go`, `samefile_windows.go` | whether stdout and stderr go to the same place |
| `tail.go` | keeps the end of the output |
| `monitor.go` | sends the reports, and tries again when that can help |
| `signals.go`, `signals_unix.go`, `signals_windows.go` | which signals the job gets, and which ones stop the reports |

## What is sent

- The start, then the exit status. A job stopped by a signal counts as failed with 128 plus
  the signal's number, as in a shell. So does a command that can't be started, with 126 or
  127. A Windows exit code above 255 is sent as a failure, with the code in the text.
- The last 10,000 bytes of the output, stdout and stderr together. Hush Monitor shows them
  and quotes the end in the alert. If the output can have secrets in it, use `--no-output`.

A report that fails is sent up to 5 times, for about a minute. If the start arrives late, the run
time that Hush Monitor shows is too short, and hush says so on stderr.

## Limits

- The job writes to a pipe, not to a terminal, so some programs drop colours and progress
  bars. With `--no-output` they keep them.
- After the job ends, hush passes on what the job wrote and waits up to 3 seconds for more. A
  process that the job leaves in the background should write to a file of its own, or be run with
  `--no-output`.
- `trap '' TERM` in front of hush doesn't reach the job, and neither does any other ignored signal
  except SIGHUP and SIGINT, so `nohup` works. Ignore it after the `--`:
  `hush run <ping key> -- sh -c "trap '' TERM; exec /opt/backup.sh"`.
- When hush runs in the foreground of a terminal, it takes SIGINT and SIGQUIT for Ctrl-C, which the
  job gets from the terminal. It doesn't pass on one sent to hush alone with `kill`.
- Output should be UTF-8. Other characters, such as those of the older Windows code pages,
  show as `�`.

## Development

```bash
go test -race ./...
./build.sh 0.1.0   # every system, into dist/
```

Pushing a tag such as `v0.1.0` publishes a release.

## License

[MIT](LICENSE)
