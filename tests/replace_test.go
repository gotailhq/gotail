package tests

import (
	"bytes"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"

	"gorm.io/gorm"

	"gotail.org"
	"gotail.org/core/media"
	"gotail.org/core/page"
	"gotail.org/internal/testutil"
)

// Several people replace files at the same moment, while others save something else and visitors look at the old addresses.
func TestFilesAreReplacedWhileOthersAreWriting(t *testing.T) {
	p := newProject(t, gotail.Config{}, map[string]string{"section.html": `{{.Title}}`}, &section{})
	if err := p.DB().AutoMigrate(&diary{}); err != nil {
		t.Fatal(err)
	}
	const people, rounds = 4, 5
	var pictures []*media.Image
	var addresses []string
	for i := range people {
		img := testutil.Stored(t, p.DB(), media.Image{Title: fmt.Sprint("Boat ", i), Upload: bytes.NewReader(jpegOf(t, 40, 20))})
		pictures, addresses = append(pictures, img), append(addresses, img.URL())
	}
	var all sync.WaitGroup
	over := make(chan struct{})
	for i, img := range pictures {
		all.Go(func() {
			for round := range rounds {
				var err error
				file := bytes.NewReader(jpegOf(t, 60+round, 20))
				switch i % 3 {
				case 0:
					img.Upload = file
					err = p.DB().Save(img).Error
				case 1:
					err = p.DB().Model(img).Updates(media.Image{Upload: file}).Error
				default:
					err = p.DB().Transaction(func(tx *gorm.DB) error { return tx.Model(img).Updates(media.Image{Upload: file}).Error })
				}
				if err != nil {
					t.Errorf("%s, round %d: %v", img.Title, round, err)
				}
			}
		})
	}
	var others sync.WaitGroup
	others.Go(func() {
		for n := 0; ; n++ {
			select {
			case <-over:
				return
			default:
				if err := errors.Join(p.DB().Create(&diary{Text: fmt.Sprint(n)}).Error, p.DB().Create(&section{BasePage: page.BasePage{Title: fmt.Sprint("News ", n)}}).Error); err != nil {
					t.Error("somebody else: ", err)
				}
			}
		}
	})
	others.Go(func() {
		for n := 0; ; n++ {
			select {
			case <-over:
				return
			default:
				if code, _ := p.visit(addresses[n%people]); code != http.StatusOK {
					t.Errorf("%s answers %d", addresses[n%people], code)
				}
			}
		}
	})
	all.Wait()
	close(over)
	others.Wait()
	if err := p.Media().FinishReplacing(t.Context()); err != nil {
		t.Fatal(err)
	}
	for i, img := range pictures {
		var stored media.Image
		if err := p.DB().First(&stored, img.ID).Error; err != nil || stored.Width != 60+rounds-1 || stored.File != img.File {
			t.Errorf("the image is %+v, %v, want %+v", stored, err, img)
		}
		if former, err := p.Media().FormerFiles(t.Context(), "image", img.ID); err != nil || len(former) != rounds {
			t.Errorf("%s has %d former files, %v", img.Title, len(former), err)
		}
		_, now := p.visit(img.URL())
		if code, old := p.visit(addresses[i]); code != http.StatusOK || old != now || strings.HasPrefix(now, "<") {
			t.Errorf("the old address answers %d, with another picture: %v", code, old != now)
		}
	}
}
