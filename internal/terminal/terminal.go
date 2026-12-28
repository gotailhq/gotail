// Package terminal prints what a program has to say to the person who has started it: in colours where somebody looks at it, and in
// plain lines where a file or a service takes it.
package terminal

import (
	"fmt"
	"io"
	"os"
	"strings"
	"time"
)

// Out is where a program prints.
type Out struct {
	w          io.Writer
	IsTerminal bool // somebody looks at it
	isPlain    bool
}

// To is for os.Stdout and os.Stderr, or for any other writer, which is no terminal.
func To(w io.Writer) Out {
	file, ok := w.(*os.File)
	is := ok && isTerminal(file)
	return Out{w: w, IsTerminal: is, isPlain: !is || os.Getenv("NO_COLOR") != ""} // see no-color.org
}

// Colours that can be read on black and on white.
const (
	Bold   = "1"
	Red    = "91"
	Green  = "32"
	Yellow = "33"
	Cyan   = "36"
	Grey   = "90"
)

// In is text in a colour, if there are any.
func (o Out) In(colour, text string) string {
	if o.isPlain || text == "" {
		return text
	}
	return "\x1b[" + colour + "m" + text + "\x1b[0m"
}

// Start is what there is to say when a site answers.
type Start struct {
	Name         string
	Version      string // of GoTail, if it is known
	Took         time.Duration
	Site, Admin  string // their addresses
	FirstAccount string // the link for it, as long as there is none
}

var rabbit = [3]string{` (\(\`, ` ( ·.·)`, ` o(")(")`}

// Start prints it, with a rabbit for people.
func (o Out) Start(s Start) {
	gotail := strings.TrimSpace("GoTail " + s.Version)
	if !o.IsTerminal {
		fmt.Fprintf(o.w, "%s is running on %s.\n", s.Name, gotail)
		for _, line := range [][2]string{{"Site", s.Site}, {"Admin", s.Admin}, {"Create the first account", s.FirstAccount}} {
			if line[1] != "" {
				fmt.Fprintf(o.w, "%s: %s\n", line[0], line[1])
			}
		}
		return
	}
	lines := []string{o.In(Bold, s.Name) + "  " + o.In(Grey, fmt.Sprintf("%s, ready in %.1f s", gotail, max(s.Took.Seconds(), 0.1))), ""}
	if s.Site != "" {
		lines = append(lines, "Site    "+o.In(Cyan, s.Site))
	}
	lines = append(lines, "Admin   "+o.In(Cyan, s.Admin))
	var all strings.Builder
	for i := range max(len(lines), len(rabbit)) {
		left, right := "", ""
		if i < len(rabbit) {
			left = rabbit[i]
		}
		if i < len(lines) {
			right = lines[i]
		}
		left += strings.Repeat(" ", 11-len([]rune(left)))
		if i < len(rabbit) {
			left = o.In(Bold, left)
		}
		fmt.Fprintln(&all, strings.TrimRight("  "+left+right, " "))
	}
	if s.FirstAccount != "" {
		fmt.Fprintf(&all, "\n  %s\n  %s\n", o.In(Yellow, "Create the first account:"), o.In(Cyan, s.FirstAccount))
	}
	fmt.Fprintf(o.w, "\n%s\n  %s\n\n", all.String(), o.In(Grey, "Press Ctrl+C to stop."))
}

// Say prints a line by the way.
func (o Out) Say(text string) { o.Print(o.In(Grey, text) + "\n") }

// Print prints lines, a little away from the edge of a window.
func (o Out) Print(lines string) {
	if o.IsTerminal {
		all := strings.SplitAfter(lines, "\n")
		for i, line := range all {
			if strings.Trim(line, "\n") != "" {
				all[i] = "  " + line
			}
		}
		lines = strings.Join(all, "")
	}
	_, _ = io.WriteString(o.w, lines)
}
