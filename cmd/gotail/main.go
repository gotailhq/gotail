// Command gotail is the GoTail CLI. It scaffolds projects (init). The
// development server is started and built with plain Go (`go run .` / `go
// build .`) in the project directory; the first admin account is created
// through the welcome page, whose one-time setup link is printed to stdout on
// first start. Run it with `go run ./cmd/gotail` from the framework checkout —
// no install step, no .exe.
package main

import (
	"fmt"
	"os"
)

func main() {
	args := os.Args[1:]
	if len(args) == 0 || args[0] == "help" || args[0] == "--help" || args[0] == "-h" {
		printUsage(os.Stdout)
		return
	}
	switch args[0] {
	case "init":
		if err := runInit(args[1:]); err != nil {
			die(err)
		}
	case "runserver":
		die(fmt.Errorf("there is no `gotail runserver`; start the development server with `go run .` in the project directory"))
	default:
		die(fmt.Errorf("unknown command %q (see 'gotail help')", args[0]))
	}
}

func die(err error) {
	fmt.Fprintln(os.Stderr, err)
	os.Exit(1)
}

// frameworkModule is the module path of the GoTail framework as published
// (a future own-domain module would only change this constant).
const frameworkModule = "github.com/gotailhq/gotail"

// printUsage shows the top-level command summary.
func printUsage(w *os.File) {
	fmt.Fprint(w, `GoTail CMS command-line tool (no install needed: run with 'go run ./cmd/gotail')

Usage:
  gotail [command]

Commands:
  init <name> [--site-name <name>]   Scaffold a new GoTail project

With no --site-name, init asks for it on the terminal. Run with a pipe or a
redirect and it takes the project's name instead, so scripts stay scripts.

The development server is not a 'gotail' command: run 'go run .' in the
project directory. On first start (no admin account yet) it prints a one-time
setup link — open it in your browser to create the first admin.
`)
}
