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
