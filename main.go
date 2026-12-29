// Command hush runs a job and tells Hush Monitor how it went.
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"slices"
)

// Set by build.sh.
var version = "dev"

const usage = `hush runs a job and tells Hush Monitor how it went.

Usage:
  hush run [--no-output] [<ping key or URL>] -- <command> [<argument>...]
  hush version

Hush Monitor learns when the job started, its exit status and the end of its
output. The job runs even when Hush Monitor can't be reached, and hush exits
with the job's exit status.

Options:
  --no-output   don't send the job's output

Without a ping key, hush reads it from HUSH_PING_KEY.

For pipes, && or cd, run a shell:
  hush run <ping key> -- sh -c 'cd /app && ./backup.sh | gzip > backup.gz'
`

// What a shell exits with when it is used wrong.
const exitUsage = 2

func main() {
	os.Exit(hush(os.Args[1:]))
}

func hush(args []string) int {
	if len(args) == 0 {
		fmt.Fprint(os.Stderr, usage)
		return exitUsage
	}
	switch args[0] {
	case "run":
		options, err := parseRun(args[1:])
		if errors.Is(err, flag.ErrHelp) {
			fmt.Print(usage)
			return 0
		}
		if err != nil {
			fmt.Fprintf(os.Stderr, "hush: %v\n\n%s", err, usage)
			return exitUsage
		}
		return run(options)
	case "version", "--version":
		fmt.Println("hush", version)
		return 0
	case "help", "--help", "-h":
		fmt.Print(usage)
		return 0
	}
	fmt.Fprintf(os.Stderr, "hush: unknown command %q\n\n%s", args[0], usage)
	return exitUsage
}

type runOptions struct {
	target   string // a ping key or URL, empty if there is none
	noOutput bool
	command  []string
}

func parseRun(args []string) (runOptions, error) {
	options := runOptions{target: os.Getenv("HUSH_PING_KEY")}
	flags := flag.NewFlagSet("run", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	flags.BoolVar(&options.noOutput, "no-output", false, "")

	// The job's own arguments may look like ours, so only what is before -- is parsed.
	own := args
	separator := slices.Index(args, "--")
	if separator >= 0 {
		own, options.command = args[:separator], args[separator+1:]
	}

	var positional []string
	for len(own) > 0 {
		if err := flags.Parse(own); err != nil {
			return options, err
		}
		own = flags.Args()
		if len(own) > 0 {
			positional, own = append(positional, own[0]), own[1:]
		}
	}

	switch {
	case separator < 0:
		return options, errors.New("put -- before the command")
	case len(options.command) == 0:
		return options, errors.New("there is no command after --")
	case len(positional) > 1:
		return options, fmt.Errorf("unexpected %q before --", positional[1])
	case len(positional) == 1:
		options.target = positional[0]
	}
	return options, nil
}
