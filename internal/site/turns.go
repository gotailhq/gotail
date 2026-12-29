package site

import (
	"sync"
	"time"
)

// turns lets one visitor make a page that is not kept yet, while the others of that moment wait for it. After every change of the site
// all pages have to be made again, and a hundred visitors who make a long list at the same time need a hundred times the memory.
type turns struct {
	mu     sync.Mutex
	taken  map[string]*turn
	unkept map[uint]bool // pages whose last answer was not kept, because it was for one visitor or an error. Nobody waits for these.
}

// turn is that of the visitor who makes a page.
type turn struct {
	of   *turns
	page uint
	key  string
	over chan struct{}
	once sync.Once
}

const longestTurn = 10 * time.Second // the page may ask another server, which does not answer

// take returns the turn of this visitor, or that of another one who makes the same page already. For a page that is not kept it is
// always their own.
func (t *turns) take(page uint, key string) (own, other *turn) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if other = t.taken[key]; other != nil && !t.unkept[page] {
		return nil, other
	}
	own = &turn{of: t, page: page, key: key, over: make(chan struct{})}
	if t.taken == nil {
		t.taken, t.unkept = map[string]*turn{}, map[uint]bool{}
	}
	t.taken[key] = own
	return own, nil
}

// end lets the others go on. Only the first call counts, and one for no turn does nothing.
func (t *turn) end(isKept bool) {
	if t == nil {
		return
	}
	t.once.Do(func() {
		t.of.mu.Lock()
		defer t.of.mu.Unlock()
		if t.of.taken[t.key] == t {
			delete(t.of.taken, t.key)
		}
		if isKept {
			delete(t.of.unkept, t.page)
		} else {
			t.of.unkept[t.page] = true
		}
		close(t.over)
	})
}
