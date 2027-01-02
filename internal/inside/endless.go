package inside

import (
	"errors"
	"html/template"
	"reflect"
	"runtime"
	"sync/atomic"
)

// ErrEndless is the error of a template that is too deep inside of others. Only blocks are left out by their place, see Ends, so only the
// depth tells that {{.Friend.HTML}} is the friend of a friend.
var ErrEndless = errors.New("it is inside itself, or too deep inside of others")

const maxFrames = 600 // of the stack. One level takes some 30.

func TooDeep() bool { return runtime.Callers(maxFrames, make([]uintptr, 1)) > 0 }

// Endless is for a template that calls itself with {{template}}. Go ends that after 100,000 levels, which take 400 MB. This is some
// hundred levels.
func Endless() bool { return runtime.Callers(10_000, make([]uintptr, 1)) > 0 }

// Template runs the template of a block or an entry.
func Template(run func() ([]byte, error)) ([]byte, error) { return run() }

// OwnHTML runs the method of a block that makes its HTML, for which the same counts as for a template. It may show a page that shows the
// block again, and a stack that is full ends the whole program.
func OwnHTML(run func() (template.HTML, error)) (out template.HTML, err error) {
	if TooDeep() {
		return "", ErrEndless
	}
	defer func() {
		if v := recover(); v == ErrEndless { // see EndAll
			out, err = "", ErrEndless
		} else if v != nil {
			panic(v)
		}
	}()
	_, err = Template(func() (_ []byte, err error) { out, err = run(); return nil, err })
	return out, err
}

// OfEntry runs what shows an entry. IsOutermost is true in there, unless that is a part of another entry. The code of a project may lose
// every context in between, so only the stack can tell.
func OfEntry(run func(isOutermost bool)) { showEntry(run, !within(showEntry)) }

func showEntry(run func(isOutermost bool), isOutermost bool) { run(isOutermost) }

// InTemplate is true for everything that such a template asks for.
func InTemplate() bool { return within(Template) }

// EndAll panics when err is ErrEndless and the caller works for such a template, which ends with that error then, as all do around it.
// If each of them went on with what comes next, that had no end either, and two in each of 20 levels would make a million.
func EndAll(err error) {
	if errors.Is(err, ErrEndless) && InTemplate() {
		panic(ErrEndless)
	}
}

var alone atomic.Int32 // how many entries are being shown alone just now

// Alone shows an entry without others in it.
func Alone(show func()) {
	alone.Add(1)
	defer alone.Add(-1)
	show()
}

// IsAlone is true for everything that is asked for by what Alone shows.
func IsAlone() bool { return alone.Load() > 0 && within(Alone) }

// within is true if function is running, and has called what calls this.
func within(function any) bool {
	name := runtime.FuncForPC(reflect.ValueOf(function).Pointer()).Name()
	stack := make([]uintptr, 2*maxFrames)
	frames := runtime.CallersFrames(stack[:runtime.Callers(2, stack)])
	for {
		frame, more := frames.Next()
		if frame.Function == name {
			return true
		}
		if !more {
			return false
		}
	}
}
