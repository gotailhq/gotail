package gotail

import (
	"context"
	"fmt"
	"sync"
	"testing"

	"github.com/gotailhq/gotail/core/page"
	"github.com/gotailhq/gotail/internal/testutil"
)

func TestSavesAtTheSameMomentAllSucceed(t *testing.T) {
	t.Chdir(t.TempDir())
	page.ResetPageTypes()
	page.RegisterPageType(&e2ePage{})
	app, err := New(Config{SecretKey: testutil.SecretKey})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = app.Close() })
	app.Setup()

	ctx := context.Background()
	store := page.NewStore(app.DB())
	site, err := store.FindDefaultSite(ctx)
	if err != nil {
		t.Fatal(err)
	}
	home, err := store.GetPage(ctx, site.RootPageID)
	if err != nil {
		t.Fatal(err)
	}

	const editors, saves = 8, 10
	errs := make(chan error, editors*saves)
	var wg sync.WaitGroup
	for i := range editors {
		wg.Go(func() {
			for j := range saves {
				p := &e2ePage{}
				p.Title, p.Slug = "Page", fmt.Sprintf("page-%d-%d", i, j)
				errs <- store.CreatePage(ctx, home, p)
			}
		})
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
}

func TestOpenSQLitePaths(t *testing.T) {
	t.Chdir(t.TempDir())
	for _, path := range []string{"site.db", "file:site.db?_pragma=foreign_keys(1)"} {
		db, err := OpenSQLite(path)
		if err != nil {
			t.Errorf("%s: %v", path, err)
			continue
		}
		var timeout int
		db.Raw("PRAGMA busy_timeout").Scan(&timeout)
		if timeout != 5000 {
			t.Errorf("%s: busy_timeout = %d", path, timeout)
		}
		if conn, err := db.DB(); err == nil {
			_ = conn.Close()
		}
	}
	if _, err := OpenSQLite(":memory:"); err == nil {
		t.Error("a database in memory was accepted")
	}
}
