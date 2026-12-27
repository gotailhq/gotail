// Package update knows which GoTail is in this program, and asks whether there is a newer one.
package update

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"runtime/debug"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

const module = "gotail.org"

// source is Go's public module server, which go get asks as well.
var source = "https://proxy.golang.org/" + module + "/@latest"

// Running is the version of GoTail in this program, such as "0.1.0", or a commit:
// "0.0.0-20270115093000-8c386bfbce56". It is empty when something else takes its place: a fork, or
// a folder while somebody works on it.
func Running() string {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return ""
	}
	return versionIn(info)
}

func versionIn(info *debug.BuildInfo) string {
	for _, m := range info.Deps {
		if m.Path == module && m.Replace == nil && m.Version != "(devel)" {
			return strings.TrimPrefix(m.Version, "v")
		}
	}
	return ""
}

// Check finds out about newer versions. A nil one asks nobody, and knows of none.
type Check struct {
	running string
	client  http.Client
	newer   atomic.Value // the string that Newer returns
}

// NewCheck asks nobody before Run.
func NewCheck(running string) *Check {
	return &Check{running: running, client: http.Client{Timeout: 10 * time.Second}}
}

// Found is a check that has found a newer version already. For tests.
func Found(version string) *Check {
	c := NewCheck("")
	c.newer.Store(version)
	return c
}

// Newer is the newest version, if this program has an older one, or else empty.
func (c *Check) Newer() string {
	if c == nil {
		return ""
	}
	version, _ := c.newer.Load().(string)
	return version
}

// Run looks for a newer version once a day until ctx ends. It begins after a minute, so that a
// program that somebody starts again and again asks nobody.
func (c *Check) Run(ctx context.Context, failed func(error)) {
	if c == nil {
		return
	}
	for wait := time.Minute; ; wait = 24 * time.Hour {
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		if err := c.look(ctx); err != nil && ctx.Err() == nil {
			failed(err)
		}
	}
}

func (c *Check) look(ctx context.Context) error {
	r, err := http.NewRequestWithContext(ctx, http.MethodGet, source, nil)
	if err != nil {
		return err
	}
	res, err := c.client.Do(r)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("%s answers %s", source, res.Status)
	}
	var newest struct {
		Version string
		Time    time.Time
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 4<<10)).Decode(&newest); err != nil {
		return err
	}
	version := ""
	if isNewer(newest.Version, newest.Time, c.running) {
		version = strings.TrimPrefix(newest.Version, "v")
	}
	c.newer.Store(version)
	return nil
}

var (
	numbers = regexp.MustCompile(`^v?(\d{1,6})\.(\d{1,6})\.(\d{1,6})$`)
	commit  = regexp.MustCompile(`[-.](\d{14})-[0-9a-f]{12}$`)
)

// isNewer compares a release, and when it was made, with what is running. The numbers of a commit
// say nothing, because the releases are not on the main branch, but its time is in its name.
func isNewer(release string, made time.Time, running string) bool {
	a, b := numbers.FindStringSubmatch(release), numbers.FindStringSubmatch(running)
	if a == nil {
		return false
	}
	if c := commit.FindStringSubmatch(running); c != nil {
		at, err := time.Parse("20060102150405", c[1])
		return err == nil && made.After(at)
	}
	for i := 1; i < len(b); i++ {
		x, _ := strconv.Atoi(a[i])
		y, _ := strconv.Atoi(b[i])
		if x != y {
			return x > y
		}
	}
	return false
}
