package cache_test

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"gotail.org/core/cache"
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

func TestMemoryContract(t *testing.T) {
	runContract(t, func() cache.Cache { return cache.NewMemory() })
}

// TestMemoryTTLFollowsTheClock also checks that reading an expired entry drops it.
func TestMemoryTTLFollowsTheClock(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx := t.Context()
		m := cache.NewMemory()
		if err := m.Set(ctx, "k", []byte("v"), time.Minute); err != nil {
			t.Fatal(err)
		}
		time.Sleep(30 * time.Second)
		if _, ok, _ := m.Get(ctx, "k"); !ok {
			t.Fatal("the value expired early")
		}
		time.Sleep(31 * time.Second)
		if _, ok, _ := m.Get(ctx, "k"); ok {
			t.Error("the value outlived its ttl")
		}
		if n := m.Size(); n != 0 {
			t.Errorf("the cache holds %d entries after the only one expired, want 0", n)
		}
	})
}

// Every change of a site gives all of its pages other keys, and nobody asks for the old ones again.
func TestMemoryForgetsWhatNobodyAsksForAnyMore(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := cache.NewMemory()
		for i := range 300 {
			if err := m.Set(t.Context(), fmt.Sprint("page ", i), []byte("a page"), time.Minute); err != nil {
				t.Fatal(err)
			}
			time.Sleep(time.Second)
		}
		if n := m.Size(); n > 61 {
			t.Errorf("the cache holds %d entries, and only the last 60 are younger than a minute", n)
		}
	})
}

func TestMemoryHasRoomForAFewLargeValues(t *testing.T) {
	for most, want := range map[int]int{512: 32, 1024: 64} {
		m, large := cache.NewMemory().SetMaxValues(most), make([]byte, 1<<20)
		for i := range 100 {
			if err := m.Set(t.Context(), fmt.Sprint(i), large, time.Minute); err != nil {
				t.Fatal(err)
			}
		}
		if _, ok, _ := m.Get(t.Context(), "99"); !ok || m.Size() != want {
			t.Errorf("of 100 values with a megabyte each it holds %d, want %d", m.Size(), want)
		}
		for i := range 100 { // the same key again takes no more room
			if err := m.Set(t.Context(), "99", large[i:], time.Minute); err != nil {
				t.Fatal(err)
			}
		}
		if m.Size() != want {
			t.Errorf("after 100 changes of one value it holds %d, want %d", m.Size(), want)
		}
		if err := m.Set(t.Context(), "99", make([]byte, want<<20+1), time.Minute); err != nil {
			t.Fatal(err)
		}
		if _, ok, _ := m.Get(t.Context(), "99"); ok || m.Size() != want-1 {
			t.Errorf("a value that is larger than the whole room leaves %d of the others, want %d", m.Size(), want-1)
		}
	}
}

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

func TestMemoryCountersSurviveCulling(t *testing.T) {
	ctx := context.Background()
	m := cache.NewMemory().SetMaxValues(1)
	gens := cache.NewGenerations(m)

	if err := gens.Bump(ctx, cache.ScopePolicy); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 5; i++ {
		if err := m.Set(ctx, "value"+string(rune('a'+i)), []byte("v"), time.Minute); err != nil {
			t.Fatal(err)
		}
	}
	stamp := gens.Stamp(ctx, cache.ScopePolicy)
	if stamp != "1" {
		t.Errorf("stamp = %q after culling, want \"1\"", stamp)
	}
}

// TestMemorySetCopiesTheValue: a caller may reuse its buffer.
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

func TestGenerationsStamp(t *testing.T) {
	ctx := context.Background()
	gens := cache.NewGenerations(cache.NewMemory())

	if stamp := gens.Stamp(ctx, cache.ScopeSites); stamp != "0" {
		t.Errorf("stamp before any write = %q, want \"0\"", stamp)
	}
	if err := gens.Bump(ctx, cache.ScopeSites); err != nil {
		t.Fatal(err)
	}
	if stamp := gens.Stamp(ctx, cache.ScopeSites); stamp != "1" {
		t.Errorf("stamp = %q, want \"1\"", stamp)
	}
	if err := gens.Bump(ctx, cache.ScopeSites); err != nil {
		t.Fatal(err)
	}
	if stamp := gens.Stamp(ctx, cache.ScopeSites); stamp != "2" {
		t.Errorf("stamp of one scope = %q, want \"2\"", stamp)
	}
}

// TestGenerationsWithoutACache: a caller given no cache keeps working.
func TestGenerationsWithoutACache(t *testing.T) {
	ctx := context.Background()
	gens := cache.NewGenerations(nil)

	stamp := gens.Stamp(ctx, cache.ScopeSites)
	if stamp != "0" {
		t.Errorf("stamp = %q, want \"0\"", stamp)
	}
	if err := gens.Bump(ctx, cache.ScopeSites); err != nil {
		t.Errorf("Bump: %v", err)
	}
}
