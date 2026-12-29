package tests

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/png"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"gotail.org"
	"gotail.org/core/media"
	"gotail.org/core/page"
)

func TestTheNextVisitorSeesTheNewCrop(t *testing.T) {
	p := newProject(t, gotail.Config{}, map[string]string{"gallery.html": `{{.Cover.HTML "fill-20x20"}} at {{.Cover.FocalPoint "fill-20x20"}} of {{.Cover.FocalPoint}}`}, &gallery{})
	if _, err := p.CreateSuperuser("ada@test.dev", "a-long-password", "Ada", ""); err != nil {
		t.Fatal(err)
	}
	var file bytes.Buffer
	if err := png.Encode(&file, image.NewRGBA(image.Rect(0, 0, 80, 40))); err != nil {
		t.Fatal(err)
	}
	picture, err := p.Media().UploadImage(context.Background(), media.Image{Title: "Crane", OriginalFilename: "crane.png"}, &file)
	if err != nil {
		t.Fatal(err)
	}
	p.publish(p.home, "crane", &gallery{Cover: media.ImageRef(picture.ID)})
	p.Mux().HandleFunc("GET /api/cover", func(w http.ResponseWriter, r *http.Request) {
		cover, err := media.ImageRef(picture.ID).URL("fill-20x20")
		fmt.Fprint(w, cover, err)
	})
	if _, cover := p.visit("/api/cover"); !strings.HasSuffix(cover, "crane.fill-20x20.png<nil>") {
		t.Errorf("the API has %s", cover)
	}
	sees := func(want ...string) {
		t.Helper()
		code, body := p.visit("/crane")
		for _, part := range want {
			if code != http.StatusOK || !strings.Contains(body, part) {
				t.Errorf("a visitor gets %d %s, without %s", code, body, part)
			}
		}
	}
	sees(`crane.fill-20x20.png" alt="" width="20" height="20"> at 50% 50% of 50% 50%`)
	if err := p.DB().Model(&media.Image{}).Where("id = ?", picture.ID).Update("alt_text", "Unseen").Error; err != nil {
		t.Fatal(err)
	}
	sees(`alt=""`) // the page is kept

	editor := &previewed{p, signIn(t, p.App, "ada@test.dev", "a-long-password")}
	if w := editor.ask("PUT", fmt.Sprint("/admin/api/media/", picture.ID), map[string]string{"focal_point": "70,10"}); w.Code != http.StatusOK {
		t.Fatalf("saving the focal point: %d %s", w.Code, w.Body)
	}
	if _, cover := p.visit("/api/cover"); !strings.HasSuffix(cover, "crane.fill-20x20.at-70-10.png<nil>") { // before any page is asked for
		t.Errorf("after that the API has %s", cover)
	}
	sees(`crane.fill-20x20.at-70-10.png"`, ` style="--focal-point: 75% 25%"> at 75% 25% of 88% 25%`)
}

// The first visitor would wait for them otherwise.
func TestThePicturesOfANewPageAreMadeBeforeAnybodyComes(t *testing.T) {
	p := newProject(t, gotail.Config{}, map[string]string{
		"gallery.html": `{{.Cover.HTML "fill-20x20"}}`,
		"section.html": `{{range .Children}}{{.Cover.HTML "fill-10x10"}}{{end}}`,
	}, &gallery{}, &section{})
	var file bytes.Buffer
	if err := png.Encode(&file, image.NewRGBA(image.Rect(0, 0, 80, 40))); err != nil {
		t.Fatal(err)
	}
	picture, err := p.Media().UploadImage(t.Context(), media.Image{Title: "Crane", OriginalFilename: "crane.png"}, &file)
	if err != nil {
		t.Fatal(err)
	}
	p.StartJobs()
	defer p.Close()
	news := p.publish(p.home, "news", &section{})
	p.publish(news, "crane", &gallery{Cover: media.ImageRef(picture.ID)})
	var made []string
	for end := time.Now().Add(20 * time.Second); len(made) < 2 && time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
		if err := p.DB().Model(&media.StoredRendition{}).Where("filter_spec LIKE 'fill-_0x_0'").Order("filter_spec").Pluck("filter_spec", &made).Error; err != nil {
			t.Fatal(err)
		}
	}
	if fmt.Sprint(made) != "[fill-10x10 fill-20x20]" {
		t.Errorf("there are %v", made)
	}
}

type counted struct {
	page.BasePage `gorm:"embedded"`
}

func (counted) ContentType() string          { return "news.Counted" }
func (counted) TemplatePath() string         { return "templates/counted.html" }
func (counted) AllowedParentTypes() []string { return nil }
func (counted) AllowedChildTypes() []string  { return nil }

var readers, others atomic.Int32

func (c counted) GetContext(request *gotail.Request) (any, error) {
	if request.IsPreview() {
		others.Add(1)
	} else {
		readers.Add(1)
	}
	return c, nil
}

func TestGoTailItselfIsNoReader(t *testing.T) {
	readers.Store(0)
	others.Store(0)
	p := newProject(t, gotail.Config{}, map[string]string{"counted.html": `{{if .IsPreview}}nobody{{else}}a reader{{end}}`}, &counted{})
	p.StartJobs()
	defer p.Close()
	p.publish(p.home, "story", &counted{})
	for end := time.Now().Add(20 * time.Second); others.Load() == 0 && time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
	}
	if others.Load() == 0 || readers.Load() != 0 {
		t.Errorf("before anybody came, the page has %d readers and %d others", readers.Load(), others.Load())
	}
	if _, body := p.visit("/story"); body != "a reader" || readers.Load() != 1 {
		t.Errorf("the first reader gets %q, and is number %d", body, readers.Load())
	}
}
