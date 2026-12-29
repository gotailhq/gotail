package away_test

import (
	"context"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"gotail.org/core/cache"
	"gotail.org/internal/away"
)

type redis struct {
	cache.Cache
	takes time.Duration
	isUp  bool // after all
	asked int
}

func (r *redis) Get(ctx context.Context, key string) ([]byte, bool, error) {
	r.asked++
	time.Sleep(r.takes)
	if r.takes > 0 && !r.isUp {
		return nil, false, context.DeadlineExceeded
	}
	return r.Cache.Get(ctx, key)
}

func TestACacheThatDoesNotAnswerIsLeftAlone(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, behind := context.Background(), &redis{Cache: cache.NewMemory()}
		c := away.Watch(behind)
		if _, err := c.Incr(ctx, "sites"); err != nil {
			t.Fatal(err)
		}
		visit := func() (is string, took time.Duration) {
			began := time.Now()
			for range 6 {
				value, _, _ := c.Get(ctx, "sites")
				is = string(value)
			}
			return is, time.Since(began)
		}
		if is, took := visit(); is != "1" || took > 0 {
			t.Errorf("a visit gets %q after %v", is, took)
		}

		behind.takes, behind.asked = 5*time.Second, 0
		if _, took := visit(); took != 5*time.Second {
			t.Errorf("the first visit takes %v", took)
		}
		if _, took := visit(); took > 0 || behind.asked != 1 {
			t.Errorf("the next takes %v, and the cache was asked %d times", took, behind.asked)
		}

		behind.takes, behind.asked = 0, 0
		time.Sleep(6 * time.Second)
		if is, took := visit(); is != "1" || took > 0 || behind.asked != 6 {
			t.Errorf("when it is back, a visit gets %q after %v", is, took)
		}
	})
}

// One that is slow for a moment has the right answer. Without it every visitor would make every page.
func TestACacheThatIsSlowIsAskedAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		behind := &redis{Cache: cache.NewMemory(), takes: time.Second, isUp: true}
		c := away.Watch(behind)
		if _, err := c.Incr(t.Context(), "sites"); err != nil {
			t.Fatal(err)
		}
		for range 2 {
			if value, ok, err := c.Get(t.Context(), "sites"); string(value) != "1" || !ok || err != nil {
				t.Errorf("it gives %q, %v, %v", value, ok, err)
			}
		}
	})
}

// Of a hundred visitors only one tries whether it is back.
func TestOneAsksForAll(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		behind := &redis{Cache: cache.NewMemory(), takes: time.Second}
		c := away.Watch(behind)
		c.Get(t.Context(), "sites")
		time.Sleep(6 * time.Second)
		var all sync.WaitGroup
		for range 100 {
			all.Go(func() { c.Get(t.Context(), "sites") })
		}
		all.Wait()
		if behind.asked != 2 {
			t.Errorf("it was asked %d times", behind.asked)
		}
	})
}
