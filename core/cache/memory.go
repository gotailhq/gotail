package cache

import (
	"container/list"
	"context"
	"strconv"
	"sync"
	"time"
)

// Memory is a Cache in one process's memory. Values are culled by least recent
// use when the cache is over its limit; counters are neither culled nor expired.
type Memory struct {
	mu     sync.Mutex
	values map[string]*memEntry
	order  *list.List // keys, least recently used first
	max    int
	now    func() time.Time // replaceable, so a test can age a ttl
}

// maxValues is how many entries one process holds before culling.
const maxValues = 512

type memEntry struct {
	value   []byte
	expires time.Time // zero means no expiry
	counter bool      // written by Incr
	elem    *list.Element
}

// NewMemory builds an in-process cache.
func NewMemory() *Memory {
	return &Memory{
		values: map[string]*memEntry{},
		order:  list.New(),
		max:    maxValues,
		now:    time.Now,
	}
}

// Get returns the value at key, counters included. The returned slice is
// read-only.
func (m *Memory) Get(_ context.Context, key string) ([]byte, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	e, ok := m.values[key]
	if !ok {
		return nil, false, nil
	}
	if !e.expires.IsZero() && !m.now().Before(e.expires) {
		m.removeLocked(key, e)
		return nil, false, nil
	}
	m.order.MoveToBack(e.elem)
	return e.value, true, nil
}

// Set stores value at key for ttl. A ttl of zero means no expiry.
func (m *Memory) Set(_ context.Context, key string, value []byte, ttl time.Duration) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.storeLocked(key, append([]byte(nil), value...), ttl, false)
	return nil
}

// Incr adds one to the counter at key, creating it at 1, and returns the new
// value.
func (m *Memory) Incr(_ context.Context, key string) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var n int64
	if e, ok := m.values[key]; ok && e.counter {
		n, _ = strconv.ParseInt(string(e.value), 10, 64)
	}
	n++
	m.storeLocked(key, []byte(strconv.FormatInt(n, 10)), 0, true)
	return n, nil
}

// Delete removes a value or a counter.
func (m *Memory) Delete(_ context.Context, key string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if e, ok := m.values[key]; ok {
		m.removeLocked(key, e)
	}
	return nil
}

// storeLocked writes an entry and culls when the cache is over its limit.
func (m *Memory) storeLocked(key string, value []byte, ttl time.Duration, counter bool) {
	var expires time.Time
	if ttl > 0 {
		expires = m.now().Add(ttl)
	}
	if e, ok := m.values[key]; ok {
		e.value, e.expires, e.counter = value, expires, counter
		m.order.MoveToBack(e.elem)
		return
	}
	m.values[key] = &memEntry{value: value, expires: expires, counter: counter, elem: m.order.PushBack(key)}
	m.cullLocked()
}

// cullLocked drops least recently used values until the cache is within its
// limit. Counters are left alone.
func (m *Memory) cullLocked() {
	for e := m.order.Front(); e != nil && len(m.values) > m.max; {
		key := e.Value.(string)
		next := e.Next()
		entry, ok := m.values[key]
		if ok && !entry.counter {
			m.removeLocked(key, entry)
		}
		e = next
	}
}

// removeLocked drops one entry and its place in the order.
func (m *Memory) removeLocked(key string, e *memEntry) {
	delete(m.values, key)
	if e.elem != nil {
		m.order.Remove(e.elem)
	}
}

// SetClock replaces the clock, so a test can age a ttl without sleeping.
func (m *Memory) SetClock(now func() time.Time) *Memory {
	if now == nil {
		return m
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.now = now
	return m
}

// SetMaxValues changes how many entries are held before culling.
func (m *Memory) SetMaxValues(n int) *Memory {
	if n < 1 {
		return m
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.max = n
	m.cullLocked()
	return m
}

// Size is how many entries the cache holds.
func (m *Memory) Size() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.values)
}

// Memory is a Cache.
var _ Cache = (*Memory)(nil)
