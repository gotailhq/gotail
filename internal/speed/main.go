// Command speed makes a newspaper with 10,000 pages, and measures what its visitors and editors have to wait for. It ends with an
// error when something takes more than its limit. Run it before a release, while the computer has nothing else to do:
//
//	go run ./internal/speed                      with SQLite, about two minutes
//	go run ./internal/speed -db postgres://…     with an empty database of PostgreSQL
package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime/metrics"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"gotail.org"
	"gotail.org/core/search"
)

func main() {
	database := flag.String("db", "", "the address of an empty database of PostgreSQL, instead of SQLite")
	only := flag.String("only", "", "measure only what has this in its name")
	scale := flag.Float64("scale", 1, "0.1 makes a tenth of the site, to try something quickly. The limits are for the whole one")
	flag.Parse()
	dir, err := os.MkdirTemp("", "gotail-speed-")
	must(err)
	s := open(dir, *database)
	start := time.Now()
	s.fill(*scale)
	fmt.Printf("The site was made in %.0f s.\n", time.Since(start).Seconds())
	s.app.StartJobs()
	isFine := s.measure(*only)
	must(s.app.Close())
	pool, err := s.app.DB().DB()
	must(err)
	must(pool.Close())
	must(os.RemoveAll(dir))
	if !isFine {
		os.Exit(1)
	}
}

func must(err error) {
	if err != nil {
		log.Fatal(err)
	}
}

type site struct {
	app     *gotail.App
	session *http.Cookie
	queries atomic.Int64
}

// rest waits until the program has done what it does by itself after a change, or its queries would count as well.
func (s *site) rest() int64 {
	for before := int64(-1); ; time.Sleep(20 * time.Millisecond) {
		if now := s.queries.Load(); now == before {
			return now
		} else {
			before = now
		}
	}
}

func open(dir, database string) *site {
	where := sqlite.Open(filepath.Join(dir, "gotail.db"))
	if database != "" {
		where = postgres.Open(database)
	}
	db, err := gorm.Open(where, &gorm.Config{Logger: logger.Default.LogMode(logger.Error)})
	must(err)
	var find search.SearchBackend
	if database != "" { // as in guides/postgresql.md
		pool, err := db.DB()
		must(err)
		pool.SetMaxOpenConns(10)
		pool.SetMaxIdleConns(10)
		find, err = search.NewPostgresFTSBackend(db, "english")
		must(err)
	}
	gotail.Embed(files)
	app, err := gotail.New(gotail.Config{
		DB: db, Search: find, SiteName: "The Harbour Post", SecretKey: strings.Repeat("the key of a site for measuring ", 2), MediaDir: filepath.Join(dir, "media"),
		AuditRetentionDays: -1, DisableUpdateCheck: true, Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	must(err)
	app.RegisterPageType(&HomePage{})
	app.RegisterPageType(&Section{})
	app.RegisterPageType(&Story{})
	app.RegisterPageType(&SearchPage{})
	app.RegisterSnippet(&Author{})
	app.Setup()
	s := &site{app: app}
	count, on := func(*gorm.DB) { s.queries.Add(1) }, app.DB().Callback()
	must(errors.Join(
		on.Query().After("*").Register("speed", count), on.Row().After("*").Register("speed", count), on.Raw().After("*").Register("speed", count),
		on.Create().After("*").Register("speed", count), on.Update().After("*").Register("speed", count), on.Delete().After("*").Register("speed", count),
	))
	return s
}

// ask sends a request to the program, without a network in between.
func (s *site) ask(method, path string, in any) *httptest.ResponseRecorder {
	body, isJSON := in.(*bytes.Buffer)
	if !isJSON {
		raw, err := json.Marshal(in)
		must(err)
		body = bytes.NewBuffer(raw)
	}
	r := httptest.NewRequest(method, path, body)
	r.Header.Set("Content-Type", "application/json")
	return s.serve(r)
}

func (s *site) serve(r *http.Request) *httptest.ResponseRecorder {
	if s.session != nil && strings.HasPrefix(r.URL.Path, "/admin/") {
		r.AddCookie(s.session)
	}
	w := httptest.NewRecorder()
	s.app.Handler().ServeHTTP(w, r)
	if w.Code >= 400 && w.Code != http.StatusNotFound {
		log.Fatalf("%s %s: %d %.500s", r.Method, r.URL, w.Code, w.Body)
	}
	return w
}

func (s *site) get(path string) *httptest.ResponseRecorder { return s.ask("GET", path, nil) }

// step is something that people wait for, and what it may cost: milliseconds and megabytes on the way as the median of all times, and
// queries. The time is for the computer of a developer, with about three times what it takes there.
type step struct {
	name   string
	times  int
	before func(i int) // does not count
	do     func(i int)
	limit
}

type limit struct {
	ms      float64
	queries int64
	mb      float64
}

func (s *site) measure(only string) (isFine bool) {
	isFine = true
	report := func(isOver bool, format string, args ...any) {
		line := fmt.Sprintf(format, args...)
		if isOver {
			isFine, line = false, line+"  <- TOO MUCH"
		}
		fmt.Println(line)
	}
	for _, step := range s.steps() {
		if !strings.Contains(step.name, only) {
			continue
		}
		var took, used []float64
		var asked []int64
		for i := range step.times {
			if step.before != nil {
				step.before(i)
			}
			before, memory, start := s.rest(), allocated(), time.Now()
			step.do(i)
			took = append(took, float64(time.Since(start).Microseconds())/1000)
			asked, used = append(asked, s.queries.Load()-before), append(used, allocated()-memory)
		}
		slices.Sort(took)
		slices.Sort(used)
		slices.Sort(asked)
		half := step.times / 2
		if s.app.DB().Name() == "postgres" { // every query goes through a network
			step.ms += 1.5 * float64(step.queries)
		}
		report(took[half] > step.ms || asked[half] > step.queries || used[half] > step.mb,
			"%7.1f ms of %-5.0f %5d queries of %-4d %6.1f MB of %-6.1f %s", took[half], step.ms, asked[half], step.queries, used[half], step.mb, step.name)
	}
	for _, crowd := range s.crowds() {
		if !strings.Contains(crowd.name, only) {
			continue
		}
		const long = 5 * time.Second
		var answers atomic.Int64
		var all sync.WaitGroup
		start := time.Now()
		for i := range crowd.people {
			all.Go(func() {
				for n := i; time.Since(start) < long; n += crowd.people {
					crowd.do(n)
					answers.Add(1)
				}
			})
		}
		all.Wait()
		perSecond := float64(answers.Load()) / time.Since(start).Seconds()
		report(perSecond < crowd.atLeast, "%7.0f answers a second, at least %-22.0f %s", perSecond, crowd.atLeast, crowd.name)
	}
	return isFine
}

// allocated is how many megabytes the program has asked for since its start.
func allocated() float64 {
	sample := []metrics.Sample{{Name: "/gc/heap/allocs:bytes"}}
	metrics.Read(sample)
	return float64(sample[0].Value.Uint64()) / (1 << 20)
}
