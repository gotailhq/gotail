package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"math/rand/v2"
	"mime/multipart"
	"net/http/httptest"
	"time"

	"gotail.org/core/media"
)

func (s *site) steps() []step {
	open := func(path string) func(int) { return func(int) { s.get(path) } }
	list := func(path string) func(int) { return open("/admin/api" + path) }
	story := func(n int) string { return fmt.Sprint("/news/story-", n) }
	edit := func(n int) string { return fmt.Sprint("/admin/api/pages/", firstStory+n) }
	forget := func(int) { s.app.ReloadSite() } // no page is kept any more
	save := func(path string) func(int) {
		return func(int) {
			form := s.form(path)
			form["summary"] = fmt.Sprint("Changed at ", time.Now())
			s.ask("PUT", path, form)
		}
	}
	form := map[string]string{} // the one that is sent next
	fillIn := func(path string) func(int) {
		return func(int) {
			form = s.form(path)
			form["summary"] = fmt.Sprint("Changed at ", time.Now())
		}
	}
	bulk := func(action string, parent int) (trashed uint) {
		var answer struct {
			Results []struct {
				OK      bool
				Error   string
				Trashed uint
			}
		}
		must(json.Unmarshal(s.ask("POST", "/admin/api/pages/bulk", map[string]any{"action": action, "ids": []int{news}, "parent": parent}).Body.Bytes(), &answer))
		if !answer.Results[0].OK {
			log.Fatal(action, ": ", answer.Results[0].Error)
		}
		return answer.Results[0].Trashed
	}
	var inTrash uint
	remove := func(int) { inTrash = bulk("delete", 0) }
	restore := func(int) { s.ask("POST", fmt.Sprintf("/admin/api/trash/%d/restore", inTrash), nil) }
	var twenty []int
	for i := range 20 {
		twenty = append(twenty, firstStory+200+i)
	}
	large, uploaded := photo(99, 4000, 3000), []uint{}

	return []step{
		{"a story, kept", 60, nil, open(story(100)), limit{2, 1, 0.1}},
		{"a story", 30, forget, open(story(100)), limit{15, 20, 1.6}},
		{"a story of 80 blocks", 10, forget, open(story(1)), limit{30, 20, 5}},
		{"the front page", 20, forget, open("/"), limit{50, 10, 1}},
		{"a list with 24 cards", 20, nil, open("/news"), limit{40, 6, 2.5}},
		{"its last screen", 10, nil, open("/news?page=118"), limit{40, 6, 2.5}},
		{"the sitemap", 5, nil, open("/sitemap.xml"), limit{130, 1, 35}},
		{"an address that is not there", 20, nil, open("/news/nothing"), limit{3, 2, 0.1}},
		{"an old address", 20, nil, open("/old/7"), limit{3, 6, 0.1}},
		{"search on the site, a frequent word", 3, nil, open("/search?q=harvest"), limit{1000, 40, 400}},
		{"search on the site, a rare word", 3, nil, open("/search?q=quillwort"), limit{700, 40, 5}},
		{"a list with 24 new images", 1, nil, open("/fresh"), limit{4000, 320, 360}},

		{"the dashboard", 7, nil, list("/dashboard"), limit{15, 14, 0.5}},
		{"the pages of the top", 7, nil, list("/pages?page=1&per_page=20"), limit{5, 10, 0.3}},
		{"a section of 3,000 pages", 7, nil, list("/pages?parent_id=1000&page=1&per_page=20"), limit{10, 12, 0.4}},
		{"its last screen in the admin", 7, nil, list("/pages?parent_id=1000&page=150&per_page=20"), limit{20, 12, 0.4}},
		{"all pages", 7, nil, list("/pages?flat=true&page=1&per_page=20"), limit{10, 12, 0.4}},
		{"pages with a word in the title", 7, nil, list("/pages?flat=true&q=harvest&page=1&per_page=20"), limit{25, 12, 0.4}},
		{"the images", 7, nil, list("/media?page=1&per_page=20"), limit{5, 6, 0.3}},
		{"where an image is used", 3, nil, list("/media/77/uses"), limit{2500, 30, 400}},
		{"where an author is used", 3, nil, list("/snippets/authors/7/uses"), limit{40, 6, 0.3}},
		{"the last screen of the audit log", 7, nil, list("/audit?page=2500&per_page=20"), limit{10, 6, 0.3}},
		{"search in the admin, a rare word", 3, nil, list("/search?q=quillwort"), limit{700, 55, 5}},
		{"search in the admin, three words", 3, nil, list("/search?q=harvest+oyster+museum"), limit{1200, 55, 460}},
		{"uploading a photo of 12 megapixels", 3, nil, func(int) { uploaded = append(uploaded, s.upload(large)) }, limit{500, 17, 48}},
		{"four sizes of it", 3, func(i int) {
			if i == len(uploaded) { // it is measured alone
				uploaded = append(uploaded, s.upload(large))
			}
		}, func(i int) {
			image, err := media.LibraryOf(s.app.DB()).GetImage(context.Background(), uploaded[i])
			must(err)
			_, err = image.Renditions(context.Background(), "width-400|format-webp", "width-800|format-webp", "width-1600|format-webp", "fill-1200x630")
			must(err)
		}, limit{3500, 21, 77}},

		{"opening a page of 5 blocks", 9, nil, open(edit(0)), limit{10, 12, 0.8}},
		{"opening a page of 80 blocks", 9, nil, open(edit(1)), limit{20, 12, 8}},
		{"a preview of 80 blocks", 9, fillIn(edit(1)), func(int) { s.ask("PUT", edit(1)+"/preview", form) }, limit{30, 10, 10}},
		{"saving 5 blocks", 9, fillIn(edit(0)), func(int) { s.ask("PUT", edit(0), form) }, limit{40, 45, 3.5}},
		{"saving 80 blocks", 9, fillIn(edit(1)), func(int) { s.ask("PUT", edit(1), form) }, limit{100, 45, 43}},
		{"publishing 80 blocks", 9, save(edit(1)), func(int) { s.ask("POST", edit(1)+"/publish", nil) }, limit{80, 36, 34}},
		{"a new page in that section", 5, nil, func(i int) {
			s.ask("POST", "/admin/api/pages", map[string]string{"parent": "1000", "content_type": "models.Story", "title": "New", "slug": fmt.Sprint("new-", i)})
		}, limit{30, 31, 0.6}},
		{"publishing 20 pages at once", 3, func(int) {
			s.ask("POST", "/admin/api/pages/bulk", map[string]any{"action": "unpublish", "ids": twenty})
		},
			func(int) { s.ask("POST", "/admin/api/pages/bulk", map[string]any{"action": "publish", "ids": twenty}) }, limit{500, 800, 95}},
		{"moving that section", 4, nil, func(i int) { bulk("move", []int{news + 1, 2}[i%2]) }, limit{100, 33, 0.6}},
		{"deleting that section", 2, func(i int) {
			if i > 0 {
				restore(i)
			}
		}, remove, limit{1200, 450, 200}},
		{"restoring that section", 2, func(i int) {
			if i > 0 || inTrash == 0 {
				remove(i)
			}
		}, restore, limit{9000, 2000, 2800}},
		{"emptying a trash bin of 1,000 pages and 200 images", 2, func(int) { s.throwAway(1000, 200) }, func(int) {
			s.ask("POST", "/admin/api/trash/empty", map[string]int{"newest": 1 << 30})
		}, limit{2000, 850, 22}},
	}
}

// throwAway puts new pages and images into the trash bin.
func (s *site) throwAway(pages, images int) {
	db, stories, pictures := s.app.DB(), make([]Story, pages), make([]media.Image, images)
	for i := range stories {
		stories[i].Title, stories[i].ParentID = fmt.Sprint("Old ", i), news+1
	}
	for i := range pictures {
		pictures[i].Title, pictures[i].Upload = fmt.Sprint("Old ", i), bytes.NewReader(photo(uint64(i), 60, 40))
	}
	must(errors.Join(db.Create(&stories).Error, db.Create(&pictures).Error, db.Delete(&stories).Error, db.Delete(&pictures).Error))
}

// crowd is many people at the same time.
type crowd struct {
	name    string
	people  int
	do      func(n int)
	atLeast float64 // answers in a second
}

func (s *site) crowds() []crowd {
	return []crowd{
		{"50 visitors all over the site", 50, func(n int) {
			switch n % 20 {
			case 0, 1:
				s.get("/")
			case 2, 3, 4:
				s.get(fmt.Sprintf("/news?page=%d", 1+n%30))
			default:
				s.get(fmt.Sprint("/news/story-", 100+20*(n%50)))
			}
		}, 1000},
		{"8 people who search the site", 8, func(n int) {
			s.get("/search?q=" + []string{"harvest", "oyster", "museum", "bridge+ferry", "quillwort", "council"}[n%6])
		}, 2},
		{"10 editors at work", 10, func(n int) {
			path := fmt.Sprint("/admin/api/pages/", firstStory+300+20*(n%10)+n/10%20)
			if n/10%3 > 0 || (n/10%20) == 7 {
				s.get("/admin/api/pages?parent_id=1000&per_page=20&page=" + fmt.Sprint(1+rand.IntN(100)))
				return
			}
			form := s.form(path)
			form["summary"] = fmt.Sprint("Changed at ", time.Now())
			s.ask("PUT", path, form)
			s.ask("POST", path+"/publish", nil)
		}, 40},
	}
}

// form is what the admin sends for a page.
func (s *site) form(path string) map[string]string {
	var in struct {
		Fields []struct{ Name, Value string }
	}
	must(json.Unmarshal(s.get(path).Body.Bytes(), &in))
	values := map[string]string{}
	for _, f := range in.Fields {
		values[f.Name] = f.Value
	}
	return values
}

func (s *site) upload(file []byte) uint {
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	part, err := form.CreateFormFile("file", "photo.jpg")
	must(err)
	_, _ = part.Write(file)
	must(form.Close())
	r := httptest.NewRequest("POST", "/admin/api/media/upload", &body)
	r.Header.Set("Content-Type", form.FormDataContentType())
	var made struct{ Image media.Image }
	must(json.Unmarshal(s.serve(r).Body.Bytes(), &made))
	return made.Image.ID
}
