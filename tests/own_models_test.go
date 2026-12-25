package tests

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"gotail.org"
	"gotail.org/core/auth"
	"gotail.org/core/media"
	"gotail.org/core/page"
	"gotail.org/internal/testutil"
)

type staff struct {
	auth.User `gorm:"embedded"`
	JobTitle  *string         `json:"job_title"`
	Desk      string          `json:"desk"`
	Portrait  *media.ImageRef `json:"portrait"`
}

type credited struct {
	media.Image `gorm:"embedded"`
	Credit      *string `json:"credit" gorm:"uniqueIndex"`
}

type dated struct {
	media.Document `gorm:"embedded"`
	Season         *string `json:"season"`
}

type covered struct {
	page.BasePage `gorm:"embedded"`
	Cover         media.ImageRef    `json:"cover"`
	Plan          media.DocumentRef `json:"plan"`
}

func (covered) ContentType() string          { return "news.Covered" }
func (covered) TemplatePath() string         { return "templates/covered.html" }
func (covered) AllowedParentTypes() []string { return nil }
func (covered) AllowedChildTypes() []string  { return nil }

// Models of the project's own add their fields to the accounts and files that it has already.
func TestOwnModelsForAProjectThatHasContent(t *testing.T) {
	db := testutil.NewTestDB(t)
	t.Chdir(t.TempDir())
	templates := map[string]string{"covered.html": `{{.Title}} by {{with .Cover.Get}}{{.Title}}{{end}}`}
	start := func(cfg gotail.Config) *project {
		t.Helper()
		cfg.DB, cfg.SecretKey = db, testutil.SecretKey
		return startProject(t, cfg, templates, &covered{})
	}

	before := start(gotail.Config{})
	if _, err := before.CreateSuperuser("ada@test.dev", "a-long-password", "Ada", ""); err != nil {
		t.Fatal(err)
	}
	var picture bytes.Buffer
	if err := png.Encode(&picture, image.NewRGBA(image.Rect(0, 0, 9, 9))); err != nil {
		t.Fatal(err)
	}
	img, err := before.Media().UploadImage(context.Background(), media.Image{Title: "Crane", OriginalFilename: "crane.png"}, &picture)
	if err != nil {
		t.Fatal(err)
	}
	doc, err := before.Media().UploadDocument(context.Background(), media.Document{Title: "Plan", DownloadFilename: "plan.pdf"}, strings.NewReader("%PDF-1.4"))
	if err != nil {
		t.Fatal(err)
	}
	before.publish(before.home, "story", &covered{Cover: media.ImageRef(img.ID), Plan: media.DocumentRef(doc.ID)})
	cookie := signIn(t, before.App, "ada@test.dev", "a-long-password")
	if err := before.Close(); err != nil {
		t.Fatal(err)
	}

	templates["covered.html"] = `{{.Title}} by {{.Cover.Get.Credit}}, {{.Plan.Get.Season}}{{with .Cover.HTML "fill-4x4"}}, seen{{end}}`
	after := start(gotail.Config{AuthUserModel: &staff{}, ImageModel: &credited{}, DocumentModel: &dated{}})
	signIn(t, after.App, "ada@test.dev", "a-long-password")
	p := &previewed{after, cookie} // the session from before
	for path, vals := range map[string]map[string]string{
		"/admin/api/media/1":     {"title": "Crane", "credit": "Yann"},
		"/admin/api/documents/1": {"title": "Plan", "season": "Winter"},
		"/admin/api/users/1":     {"email": "ada@test.dev", "first_name": "Ada", "job_title": "Editor", "desk": "Sea", "portrait": "1"},
	} {
		if w := p.ask("PUT", path, vals); w.Code != http.StatusOK {
			t.Errorf("PUT %s: %d %s", path, w.Code, w.Body)
		}
	}
	if code, body := after.visit("/story"); code != 200 || body != "STORY by Yann, Winter, seen" {
		t.Errorf("the page shows %d %q", code, body)
	}
	r := httptest.NewRequest("GET", "/", nil)
	r.AddCookie(&http.Cookie{Name: auth.SessionCookieName, Value: p.cookie})
	ada, ok := gotail.RequestOf(r).User().(*staff)
	if !ok || ada.FirstName != "Ada" || ada.JobTitle == nil || *ada.JobTitle != "Editor" || ada.Desk != "Sea" || ada.Portrait == nil || *ada.Portrait != 1 {
		t.Errorf("the account is %+v", ada)
	}
	// Everybody can change what belongs to their own account.
	hash, err := auth.HashPassword("another-password")
	if err != nil {
		t.Fatal(err)
	}
	yann := &staff{User: auth.User{Email: "yann@test.dev", PasswordHash: hash, FirstName: "Yann", IsActive: true, Role: "editor"}, Desk: "Harbour"}
	if err := auth.NewUserStore(after.DB()).Create(context.Background(), yann); err != nil {
		t.Fatal(err)
	}
	own := &previewed{after, signIn(t, after.App, "yann@test.dev", "another-password")}
	if w := own.ask("PUT", fmt.Sprint("/admin/api/users/", yann.ID), map[string]string{"email": "yann@test.dev", "desk": "Pier"}); w.Code != http.StatusOK {
		t.Errorf("Yann changes his desk: %d %s", w.Code, w.Body)
	}
	if err := after.DB().First(yann, yann.ID).Error; err != nil || yann.Desk != "Pier" {
		t.Errorf("Yann sits at %q, %v", yann.Desk, err)
	}
	if nobody, ok := gotail.RequestOf(httptest.NewRequest("GET", "/", nil)).User().(*staff); ok {
		t.Errorf("without a session the account is %+v", nobody)
	}
	var n int64
	if err := after.DB().Model(&credited{}).Where("credit = ?", "Yann").Count(&n).Error; err != nil || n != 1 {
		t.Errorf("GORM finds %d pictures by Yann, %v", n, err)
	}
}
