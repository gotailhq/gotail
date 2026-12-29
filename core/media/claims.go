package media

import (
	"context"
	"sync"
)

// claims is the set of file names and images held by calls in progress.
type claims struct {
	mu   sync.Mutex
	held map[string]chan struct{}
}

// take claims key. When key is held it returns no release, only a channel that closes when
// the holder lets go.
func (c *claims) take(key string) (release func(), held <-chan struct{}) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if done, ok := c.held[key]; ok {
		return nil, done
	}
	if c.held == nil {
		c.held = map[string]chan struct{}{}
	}
	done := make(chan struct{})
	c.held[key] = done
	return func() {
		c.mu.Lock()
		delete(c.held, key)
		c.mu.Unlock()
		close(done)
	}, nil
}

func (c *claims) wait(ctx context.Context, key string) (release func(), err error) {
	for {
		release, held := c.take(key)
		if release != nil {
			return release, nil
		}
		select {
		case <-held:
		case <-ctx.Done():
			return nil, context.Cause(ctx)
		}
	}
}
