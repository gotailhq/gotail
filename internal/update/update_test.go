package update

import (
	"context"
	"io"
	"net/http"
	"runtime/debug"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

func TestWhatIsNewer(t *testing.T) {
	made := time.Date(2027, 1, 15, 9, 30, 0, 0, time.UTC)
	for _, c := range []struct {
		release, running string
		want             bool
	}{
		{"v0.2.0", "0.1.0", true},
		{"v0.1.10", "0.1.9", true},
		{"v1.0.0", "0.12.3", true},
		{"v0.1.0", "0.1.0", false},
		{"v0.1.0", "0.2.0", false},
		{"v0.2.0", "0.0.0-20270115092959-8c386bfbce56", true},
		{"v0.2.0", "0.0.0-20270115093001-8c386bfbce56", false},  // a commit after the release
		{"v0.2.0", "0.1.1-0.20270115092959-8c386bfbce56", true}, // Go's other names for a commit
		{"v0.2.0", "0.2.1-0.20270115093001-8c386bfbce56", false},
		{"v0.2.0", "0.2.0-rc.1.0.20270115092959-8c386bfbce56", true},
		{"v0.2.0", "0.0.0-20279999999999-8c386bfbce56", false},
		{"v0.2.0-rc.1", "0.1.0", false}, // nobody is asked to try something that is not ready
		{"v0.0.0-20270115093000-8c386bfbce56", "0.0.0-20261226000000-000000000000", false},
		{"", "0.1.0", false},
		{"v0.2.0", "", false},
		{"<b>v0.2.0</b>", "0.1.0", false},
	} {
		if got := isNewer(c.release, made, c.running); got != c.want {
			t.Errorf("%q is newer than %q: %v", c.release, c.running, got)
		}
	}
}

func TestTheVersionInAProgram(t *testing.T) {
	for _, c := range []struct {
		dep  debug.Module
		want string
	}{
		{debug.Module{Path: "gotail.org", Version: "v0.1.0"}, "0.1.0"},
		{debug.Module{Path: "gotail.org", Version: "v0.1.0", Replace: &debug.Module{Path: "../gotail"}}, ""},
		{debug.Module{Path: "gotail.org", Version: "(devel)"}, ""}, // in a workspace
	} {
		info := &debug.BuildInfo{Deps: []*debug.Module{{Path: "gorm.io/gorm", Version: "v1.31.2"}, &c.dep}}
		if got := versionIn(info); got != c.want {
			t.Errorf("%+v is version %q, want %q", c.dep, got, c.want)
		}
	}
	if got := Running(); got != "" {
		t.Errorf("GoTail's own tests are version %q", got)
	}
}

type answer func(r *http.Request) (*http.Response, error)

func (a answer) RoundTrip(r *http.Request) (*http.Response, error) { return a(r) }

func TestTheCheckAsksOnceADay(t *testing.T) {
	days := []struct {
		status        int
		answer, newer string // newer is what is known from then on
	}{
		{200, `{"Version":"v0.1.0","Time":"2027-01-01T00:00:00Z"}`, ""},
		{200, `{"Version":"v0.2.0","Time":"2027-01-02T00:00:00Z"}`, "0.2.0"},
		{404, "not found", "0.2.0"},
		{200, "<html>Sign in to this network</html>", "0.2.0"},
		{200, `{"Version":"v0.1.0"}`, ""}, // 0.2.0 was taken back
	}
	synctest.Test(t, func(t *testing.T) {
		c, start, asked, failures := NewCheck("0.1.0"), time.Now(), 0, 0
		knows := func(want string) {
			if got := c.Newer(); got != want {
				t.Errorf("after %d answers there is %q, want %q", asked, got, want)
			}
		}
		c.client.Transport = answer(func(r *http.Request) (*http.Response, error) {
			if r.URL.String() != "https://proxy.golang.org/gotail.org/@latest" || len(r.Header) != 0 {
				t.Errorf("it asks %s with %v", r.URL, r.Header)
			}
			if at, want := time.Since(start), time.Minute+time.Duration(asked)*24*time.Hour; at != want {
				t.Errorf("it asks after %v, want %v", at, want)
			}
			if asked > 0 {
				knows(days[asked-1].newer)
			}
			day := days[asked]
			asked++
			return &http.Response{StatusCode: day.status, Status: http.StatusText(day.status), Body: io.NopCloser(strings.NewReader(day.answer))}, nil
		})
		knows("")
		ctx, stop := context.WithTimeout(t.Context(), 5*24*time.Hour)
		defer stop()
		c.Run(ctx, func(error) { failures++ })
		knows("")
		if asked != len(days) || failures != 2 {
			t.Errorf("asked %d times with %d failures", asked, failures)
		}
	})
	var none *Check
	none.Run(t.Context(), nil)
	if none.Newer() != "" {
		t.Error("without a check there is something newer")
	}
}
