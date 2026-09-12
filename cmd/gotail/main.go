// Command gotail is the GoTail CLI. It has no framework dependencies: it
// scaffolds projects (init), builds them (build), copies static assets
// (collectstatic), and — inside a GoTail project — delegates every other
// command to the project's own main package via `go run .` (the manage.py
// model). No persistent binary is ever built; Go's build cache keeps reruns
// fast. Run it with `go run ./cmd/gotail` from the framework checkout — no
// install step, no .exe.
package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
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
	case "build", "collectstatic":
		if err := runGlobalUtility(args); err != nil {
			die(err)
		}
	default:
		if !isGotailProject() {
			die(fmt.Errorf("not inside a GoTail project (no go.mod requiring gotail); run `gotail init <name>` first, or use `go run . <command>` inside an existing project"))
		}
		if err := delegateToProject(args); err != nil {
			die(err)
		}
	}
}

func die(err error) {
	fmt.Fprintln(os.Stderr, err)
	os.Exit(1)
}

// frameworkModule is the module path of the GoTail framework as published
// (a future own-domain module would only change this constant).
const frameworkModule = "github.com/gotailhq/gotails"

// isGotailProject reports whether the current directory is a Go module that
// requires the GoTail framework — i.e. an application project, not the
// framework checkout itself (whose go.mod declares the framework module).
func isGotailProject() bool {
	data, err := os.ReadFile("go.mod")
	if err != nil {
		return false
	}
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "//") {
			continue
		}
		if strings.HasPrefix(line, "module ") {
			// the framework checkout itself is not an application project;
			// any other module may be one
			if strings.TrimSpace(strings.TrimPrefix(line, "module ")) == frameworkModule {
				return false
			}
			continue
		}
		fields := strings.Fields(line)
		for i := 0; i+1 < len(fields); i++ {
			tok := fields[i]
			if tok == "require" || tok == "replace" || tok == "(" || tok == ")" {
				continue
			}
			// a project requires the framework module (local dev replaces
			// keep the same module path)
			if strings.HasSuffix(tok, "/gotails") && strings.HasPrefix(fields[i+1], "v") {
				return true
			}
		}
	}
	return false
}

// delegateToProject runs the current project's own main package via `go run`
// (Go compiles it into a temp dir with its build cache — no persistent
// binary) with the same subcommand and flags. The project's main dispatches
// through gotail.RunCLI, so every command operates on the real application.
func delegateToProject(args []string) error {
	c := exec.Command("go", append([]string{"run", "."}, args...)...)
	c.Stdin, c.Stdout, c.Stderr = os.Stdin, os.Stdout, os.Stderr
	if err := c.Run(); err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			os.Exit(ee.ExitCode())
		}
		return fmt.Errorf("go run: %w", err)
	}
	return nil
}

// printUsage shows the top-level command summary (subcommand flags are
// provided by gotail.RunCLI in each project).
func printUsage(w *os.File) {
	fmt.Fprint(w, `GoTail CMS command-line tool (no install needed: run with 'go run ./cmd/gotail')

Usage:
  gotail [command]

Project commands (inside a GoTail project these run the project itself via go run;
equivalently, use 'go run . <command>' directly):
  runserver [--addr :8080]   Start the development server
  createsuperuser            Create an admin account (--email/--password/...)
  rebuildindex               Rebuild the search index
  check                      Validate config, database and permissions
  shell                      Interactive SQL REPL

Utility commands:
  init <name>                Scaffold a new GoTail project (works from any directory)
  build [-o name]            Build the production binary of the current project
  collectstatic [-src static] [-dest dir]  Copy static assets into <media_dir>/static
`)
}
