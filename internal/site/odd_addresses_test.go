package site_test

import (
	"bytes"
	"context"
	"log"
	"net/http/httptest"
	"testing"
	"time"

	"gorm.io/gorm/logger"

	"gotail.org/core/page"
)

func TestAddressesThatNoPageCanHaveAreNotFound(t *testing.T) {
	mux, _, db, _, hello := newServingEnv(t, true)
	ctx, pages := context.Background(), page.NewStore(db)
	again := &testPage{}
	again.Title, again.Slug = "Again", "again"
	if err := pages.CreatePage(ctx, hello, again); err != nil {
		t.Fatal(err)
	}
	if err := pages.Publish(ctx, again); err != nil {
		t.Fatal(err)
	}

	var failures bytes.Buffer
	db.Logger = logger.New(log.New(&failures, "", 0), logger.Config{LogLevel: logger.Error, SlowThreshold: time.Hour})
	for path, want := range map[string]int{
		"/hello/again": 200, "/hello.again": 404, "/HELLO": 404,
		"/%00": 404, "/hello%00": 404, "/%ff": 404, "/hello/%c3%28": 404,
		"/media/%00": 404, "/media/documents/%ff.pdf": 404, "/static/%00": 404,
	} {
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		if w.Code != want {
			t.Errorf("GET %s = %d, want %d", path, w.Code, want)
		}
	}
	if failures.Len() > 0 {
		t.Errorf("the database was asked for them:\n%s", &failures)
	}
}
