package tests

import (
	"context"
	"sync"
	"testing"

	"gotail.org"
	"gotail.org/internal/testutil"
)

// Go keeps two connections when nobody says a number, and would open the others again and again.
func TestConnectionsStayOpen(t *testing.T) {
	for set, want := range map[int]int{0: 10, 3: 3} {
		db := testutil.NewTestDB(t)
		pool, err := db.DB()
		if err != nil {
			t.Fatal(err)
		}
		if set > 0 {
			pool.SetMaxIdleConns(set)
		}
		app, err := gotail.New(gotail.Config{DB: db, SecretKey: testutil.SecretKey, MediaDir: t.TempDir()})
		if err != nil {
			t.Fatal(err)
		}
		var all, open sync.WaitGroup
		open.Add(12)
		for range 12 {
			all.Go(func() {
				conn, err := pool.Conn(context.Background())
				open.Done()
				if err != nil {
					t.Error(err)
					return
				}
				open.Wait()
				conn.Close()
			})
		}
		all.Wait()
		if got := pool.Stats().Idle; got != want {
			t.Errorf("with SetMaxIdleConns(%d) %d connections stay open, want %d", set, got, want)
		}
		if err := app.Close(); err != nil {
			t.Error(err)
		}
	}
}
