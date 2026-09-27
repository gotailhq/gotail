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
		if err := runInit(args[1:], nil); err != nil {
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
  init <name> [--site-name <name>] [--template <where>]   Scaffold a new project

With no --site-name, init asks for it on the terminal. Run with a pipe or a
redirect and it takes the project's name instead, so scripts stay scripts.

--template starts the project from your own files instead of the built-in
scaffold. It takes a directory, a .zip file, or a GitHub repository — a URL or
owner/repo, optionally with /tree/<ref>/<subdir>:

  gotail init mysite --template ./house-style
  gotail init mysite --template ./template.zip
  gotail init mysite --template github.com/acme/gotail-template
  gotail init mysite --template https://github.com/acme/tpl/tree/main/go

A template replaces the built-in one entirely: it is the project's template,
not a patch over ours. Files may use these placeholders, and files ending in
.tmpl are written without that suffix.

  [[Project]]        the project's name, which is also its Go module
  [[SiteName]]       the site's name, as the top bar and the admin show it
  [[SiteNameQuoted]] the same, as a Go string literal
  [[SecretKey]]      the generated secret, and [[SecretKeyQuoted]]
  [[Module]]         the GoTail module path, for imports
  [[Framework]]      the framework's require line, for go.mod
  [[Replace]]        the replace line, when the framework is a local checkout

The development server is not a 'gotail' command: run 'go run .' in the
project directory. On first start (no admin account yet) it prints a one-time
setup link — open it in your browser to create the first admin.
`)
}
