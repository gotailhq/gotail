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
	size   int       // of all values, in bytes
	swept  time.Time // see sweepLocked
}

const (
	maxValues = 512      // the default limit of a Memory
	roomFor   = 64 << 10 // bytes for each of them on average, so that a few hundred large pages do not fill a small server
)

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
	if !e.expires.IsZero() && !time.Now().Before(e.expires) {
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

func (m *Memory) storeLocked(key string, value []byte, ttl time.Duration, counter bool) {
	var expires time.Time
	if ttl > 0 {
		expires = time.Now().Add(ttl)
	}
	if e, ok := m.values[key]; ok {
		m.removeLocked(key, e)
	}
	if !counter && len(value) > m.max*roomFor {
		return // it would drive out all others, and then itself
	}
	m.values[key] = &memEntry{value: value, expires: expires, counter: counter, elem: m.order.PushBack(key)}
	m.size += len(value)
	m.sweepLocked()
	m.cullLocked()
}

// sweepLocked drops what has expired. Nobody asks for a page any more that was kept before the last change of the site.
func (m *Memory) sweepLocked() {
	now := time.Now()
	if now.Sub(m.swept) < time.Second {
		return
	}
	m.swept = now
	for key, e := range m.values {
		if !e.expires.IsZero() && !now.Before(e.expires) {
			m.removeLocked(key, e)
		}
	}
}

// cullLocked drops the least recently used values, never counters, down to the limit.
func (m *Memory) cullLocked() {
	for e := m.order.Front(); e != nil && (len(m.values) > m.max || m.size > m.max*roomFor); {
		key, next := e.Value.(string), e.Next()
		if entry := m.values[key]; !entry.counter {
			m.removeLocked(key, entry)
		}
		e = next
	}
}

func (m *Memory) removeLocked(key string, e *memEntry) {
	delete(m.values, key)
	m.order.Remove(e.elem)
	m.size -= len(e.value)
}

// SetMaxValues changes how many entries are held before culling, and with it their room, which is 64 KB for each of them on average.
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

var _ Cache = (*Memory)(nil)
