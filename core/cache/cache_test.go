package cache_test

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/gotailhq/gotail/core/cache"
)

// runContract is the behaviour every Cache implementation must have.
func runContract(t *testing.T, newCache func() cache.Cache) {
	t.Helper()
	ctx := context.Background()

	t.Run("round trip", func(t *testing.T) {
		c := newCache()
		if err := c.Set(ctx, "k", []byte("value"), time.Minute); err != nil {
			t.Fatal(err)
		}
		got, ok, err := c.Get(ctx, "k")
		if err != nil || !ok || string(got) != "value" {
			t.Fatalf("got %q ok=%v err=%v, want \"value\"", got, ok, err)
		}
		if err := c.Set(ctx, "k", []byte("other"), time.Minute); err != nil {
			t.Fatal(err)
		}
		if got, _, _ := c.Get(ctx, "k"); string(got) != "other" {
			t.Errorf("got %q after overwrite, want \"other\"", got)
		}
	})

	t.Run("miss", func(t *testing.T) {
		c := newCache()
		got, ok, err := c.Get(ctx, "absent")
		if err != nil {
			t.Fatalf("a miss must not be an error: %v", err)
		}
		if ok || got != nil {
			t.Errorf("got %q ok=%v, want a miss", got, ok)
		}
	})

	t.Run("empty value", func(t *testing.T) {
		c := newCache()
		if err := c.Set(ctx, "k", []byte{}, time.Minute); err != nil {
			t.Fatal(err)
		}
		got, ok, err := c.Get(ctx, "k")
		if err != nil || !ok || len(got) != 0 {
			t.Fatalf("got %q ok=%v err=%v, want an empty value stored and found", got, ok, err)
		}
	})

	t.Run("delete", func(t *testing.T) {
		c := newCache()
		if err := c.Set(ctx, "k", []byte("v"), time.Minute); err != nil {
			t.Fatal(err)
		}
		if err := c.Delete(ctx, "k"); err != nil {
			t.Fatal(err)
		}
		if _, ok, _ := c.Get(ctx, "k"); ok {
			t.Error("the value survived Delete")
		}
		if err := c.Delete(ctx, "absent"); err != nil {
			t.Errorf("deleting a missing key must not fail: %v", err)
		}
	})

	t.Run("ttl", func(t *testing.T) {
		c := newCache()
		if err := c.Set(ctx, "k", []byte("v"), 150*time.Millisecond); err != nil {
			t.Fatal(err)
		}
		time.Sleep(300 * time.Millisecond)
		if _, ok, _ := c.Get(ctx, "k"); ok {
			t.Error("the value outlived its ttl")
		}
	})

	t.Run("no ttl", func(t *testing.T) {
		c := newCache()
		if err := c.Set(ctx, "k", []byte("v"), 0); err != nil {
			t.Fatal(err)
		}
		time.Sleep(50 * time.Millisecond)
		if _, ok, _ := c.Get(ctx, "k"); !ok {
			t.Error("a ttl of zero must not expire the value")
		}
	})

	t.Run("counters", func(t *testing.T) {
		c := newCache()
		for want := int64(1); want <= 3; want++ {
			got, err := c.Incr(ctx, "gen:pages")
			if err != nil {
				t.Fatal(err)
			}
			if got != want {
				t.Fatalf("Incr = %d, want %d", got, want)
			}
		}
	})

	t.Run("concurrent incr", func(t *testing.T) {
		c := newCache()
		var wg sync.WaitGroup
		for i := 0; i < 8; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for j := 0; j < 50; j++ {
					if _, err := c.Incr(ctx, "gen:sites"); err != nil {
						t.Error(err)
						return
					}
				}
			}()
		}
		wg.Wait()
		got, ok, err := c.Get(ctx, "gen:sites")
		if err != nil {
			t.Fatal(err)
		}
		if !ok {
			t.Fatal("Get does not see a counter")
		}
		if string(got) != "400" {
			t.Errorf("counter = %s after 400 increments, want 400", got)
		}
	})
}

// TestMemoryContract runs the shared suite against the in-process cache.
func TestMemoryContract(t *testing.T) {
	runContract(t, func() cache.Cache { return cache.NewMemory() })
}

// TestMemoryTTLFollowsTheClock ages a ttl past its expiry, and checks that the
// expired entry is dropped by the read that finds it.
func TestMemoryTTLFollowsTheClock(t *testing.T) {
	ctx := context.Background()
	now := time.Now()
	m := cache.NewMemory().SetClock(func() time.Time { return now })

	if err := m.Set(ctx, "k", []byte("v"), time.Minute); err != nil {
		t.Fatal(err)
	}
	now = now.Add(30 * time.Second)
	if _, ok, _ := m.Get(ctx, "k"); !ok {
		t.Fatal("the value expired early")
	}
	now = now.Add(31 * time.Second)
	if _, ok, _ := m.Get(ctx, "k"); ok {
		t.Error("the value outlived its ttl")
	}
	if n := m.Size(); n != 0 {
		t.Errorf("the cache holds %d entries after the only one expired, want 0", n)
	}
}

// TestMemoryCullsLeastRecentlyUsed: at the limit, the entry nothing has read
// since is the one culled.
func TestMemoryCullsLeastRecentlyUsed(t *testing.T) {
	ctx := context.Background()
	m := cache.NewMemory().SetMaxValues(2)

	for _, key := range []string{"a", "b"} {
		if err := m.Set(ctx, key, []byte(key), time.Minute); err != nil {
			t.Fatal(err)
		}
	}
	if _, ok, _ := m.Get(ctx, "a"); !ok {
		t.Fatal("a is missing before the cache is full")
	}
	if err := m.Set(ctx, "c", []byte("c"), time.Minute); err != nil {
		t.Fatal(err)
	}
	if n := m.Size(); n != 2 {
		t.Fatalf("the cache holds %d entries, want 2", n)
	}
	if _, ok, _ := m.Get(ctx, "b"); ok {
		t.Error("b was read least recently and should have been culled")
	}
	for _, key := range []string{"a", "c"} {
		if _, ok, _ := m.Get(ctx, key); !ok {
			t.Errorf("%s was culled, want it kept", key)
		}
	}
}

// TestMemoryCountersSurviveCulling: culling leaves counters alone.
func TestMemoryCountersSurviveCulling(t *testing.T) {
	ctx := context.Background()
	m := cache.NewMemory().SetMaxValues(1)
	gens := cache.NewGenerations(m)

	if err := gens.Bump(ctx, cache.ScopeSnippets); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 5; i++ {
		if err := m.Set(ctx, "value"+string(rune('a'+i)), []byte("v"), time.Minute); err != nil {
			t.Fatal(err)
		}
	}
	stamp := gens.Stamp(ctx, cache.ScopeSnippets)
	if stamp != "1" {
		t.Errorf("stamp = %q after culling, want \"1\"", stamp)
	}
}

// TestMemorySetCopiesTheValue: a caller reusing its buffer does not change what
// the cache holds.
func TestMemorySetCopiesTheValue(t *testing.T) {
	ctx := context.Background()
	m := cache.NewMemory()
	buf := []byte("original")
	if err := m.Set(ctx, "k", buf, time.Minute); err != nil {
		t.Fatal(err)
	}
	copy(buf, "changed!")
	got, _, _ := m.Get(ctx, "k")
	if string(got) != "original" {
		t.Errorf("the cache holds %q, want \"original\"", got)
	}
}

// TestGenerationsStamp: the stamp carries one counter per scope.
func TestGenerationsStamp(t *testing.T) {
	ctx := context.Background()
	gens := cache.NewGenerations(cache.NewMemory())

	if stamp := gens.Stamp(ctx, cache.ScopeSites, cache.ScopeSnippets); stamp != "0.0" {
		t.Errorf("stamp before any write = %q, want \"0.0\"", stamp)
	}
	if err := gens.Bump(ctx, cache.ScopeSites); err != nil {
		t.Fatal(err)
	}
	if stamp := gens.Stamp(ctx, cache.ScopeSites, cache.ScopeSnippets); stamp != "1.0" {
		t.Errorf("stamp = %q, want \"1.0\"", stamp)
	}
	if err := gens.Bump(ctx, cache.ScopeSites); err != nil {
		t.Fatal(err)
	}
	if stamp := gens.Stamp(ctx, cache.ScopeSites); stamp != "2" {
		t.Errorf("stamp of one scope = %q, want \"2\"", stamp)
	}
}

// TestGenerationsWithoutACache: a caller given no cache keeps working and never
// invalidates anything.
func TestGenerationsWithoutACache(t *testing.T) {
	ctx := context.Background()
	gens := cache.NewGenerations(nil)

	stamp := gens.Stamp(ctx, cache.ScopePages)
	if stamp != "0" {
		t.Errorf("stamp = %q, want \"0\"", stamp)
	}
	if err := gens.Bump(ctx, cache.ScopePages); err != nil {
		t.Errorf("Bump: %v", err)
	}
}
