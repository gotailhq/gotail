package admin

import (
	"cmp"
	"context"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"path"
	"strconv"
	"strings"

	"gorm.io/gorm"

	"gotail.org/core/media"
	"gotail.org/internal/lookup"
	"gotail.org/internal/trash"
)

// Somebody can give an image or a document another file, and use an earlier one again.

// formerRow is a file that an image or a document had before.
type formerRow struct {
	ID     uint   `json:"id"`
	URL    string `json:"url"` // of the thumbnail, and of the document itself
	Name   string `json:"name"`
	Width  int    `json:"width"`
	Height int    `json:"height"`
	Size   int64  `json:"size"` // in bytes
	Mime   string `json:"mime"`
	By     string `json:"by"` // who has replaced it
	Until  string `json:"until"`
}

// formerRows are about something with a title, which is also the name of a document that has no other one.
func (s *Server) formerRows(ctx context.Context, kind string, id uint, title string) []formerRow {
	files, err := s.Media.FormerFiles(ctx, kind, id)
	if err != nil {
		s.logf("the former files of %s %d: %v", kind, id, err)
	}
	accounts := make([]uint, len(files))
	for i, f := range files {
		accounts[i] = f.ReplacedBy
	}
	names, err := s.accountNames(ctx, accounts)
	if err != nil {
		s.logf("who has replaced the files of %s %d: %v", kind, id, err)
	}
	folder := map[string]string{trash.Image: "media", trash.Document: "documents"}[kind]
	rows := make([]formerRow, len(files))
	for i, f := range files {
		rows[i] = formerRow{
			ID: f.ID, URL: "/admin/api/" + folder + "/" + strconv.FormatUint(uint64(id), 10) + "/former/" + strconv.FormatUint(uint64(f.ID), 10),
			Name: cmp.Or(f.OriginalFilename, title), Width: f.Width, Height: f.Height, Size: f.FileSize, Mime: f.MimeType, By: names[f.ReplacedBy], Until: fmtTime(&f.ReplacedAt),
		}
	}
	return rows
}

// named is an upload with the name that it had on the computer that it comes from.
type named struct {
	multipart.File
	name string
}

func (n named) Name() string { return n.name }

// storing is a handle for a new file. GORM would begin a transaction and keep its connection until the picture is read and the storage has the
// file, and with few connections everybody else would wait. The library begins one of its own after that.
func (s *Server) storing(r *http.Request) *gorm.DB {
	return s.DB.Session(&gorm.Session{Context: r.Context(), SkipDefaultTransaction: true})
}

// replaceFile gives a record of the library the file of a multipart upload. row has its ID, and with has the file. Both are of GoTail's own
// types, so that the methods of a model of the project, such as BeforeSave, get the record with the new file, and only once.
func (s *Server) replaceFile(w http.ResponseWriter, r *http.Request, row any, with func(file io.Reader) any) bool {
	file, _, name, ok := s.uploadedFile(w, r)
	if !ok {
		return false
	}
	defer file.Close()
	changed := s.storing(r).Model(row).Updates(with(named{file, name}))
	if changed.Error == nil && changed.RowsAffected == 0 {
		changed.Error = gorm.ErrRecordNotFound
	}
	if changed.Error != nil {
		s.uploadStoreError(w, r, changed.Error)
	}
	return changed.Error == nil
}

func (s *Server) apiMediaReplace(w http.ResponseWriter, r *http.Request) {
	m, ok := s.loadImage(w, r)
	if ok && s.replaceFile(w, r, &media.Image{ID: m.Base().ID}, func(file io.Reader) any { return media.Image{Upload: file} }) {
		s.apiMediaGet(w, r)
	}
}

func (s *Server) apiDocumentReplace(w http.ResponseWriter, r *http.Request) {
	m, ok := s.loadDocument(w, r)
	if ok && s.replaceFile(w, r, &media.Document{ID: m.Base().ID}, func(file io.Reader) any { return media.Document{Upload: file} }) {
		s.apiDocumentGet(w, r)
	}
}

func (s *Server) apiMediaUseFormer(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.loadImage(w, r); ok && s.useFormer(w, r, trash.Image) {
		s.apiMediaGet(w, r)
	}
}

func (s *Server) apiDocumentUseFormer(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.loadDocument(w, r); ok && s.useFormer(w, r, trash.Document) {
		s.apiDocumentGet(w, r)
	}
}

func (s *Server) useFormer(w http.ResponseWriter, r *http.Request, kind string) bool {
	f, ok := s.formerFile(w, r, kind)
	if !ok {
		return false
	}
	if err := s.Media.UseAgain(r.Context(), f.ID); err != nil {
		s.saveError(w, r, err)
		return false
	}
	return true
}

// formerFile finds the file of a route with {former}, or answers with an error.
func (s *Server) formerFile(w http.ResponseWriter, r *http.Request, kind string) (*media.FormerFile, bool) {
	var f media.FormerFile
	id, _ := pathID(r, "id")
	former, _ := pathID(r, "former")
	if err := lookup.First(s.DB.WithContext(r.Context()).Where("kind = ? AND object_id = ?", kind, id), &f, former); err != nil {
		s.loadError(w, r, err, "file")
		return nil, false
	}
	return &f, true
}

// apiFormerFile gives out the thumbnail of a former picture, or a former document. No other address leads to what is below trash.Dir.
func (s *Server) apiFormerFile(kind string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		f, ok := s.formerFile(w, r, kind)
		if !ok {
			return
		}
		file, mimeType, err := s.Media.OpenFormer(r.Context(), f, kind == trash.Image)
		if err != nil {
			s.loadError(w, r, err, "file")
			return
		}
		defer file.Close()
		header := w.Header()
		header.Set("Content-Type", mimeType)
		header.Set("X-Content-Type-Options", "nosniff")
		header.Set("Content-Security-Policy", "default-src 'none'; img-src data:; font-src data:; style-src 'unsafe-inline'; sandbox") // as for files on the site
		header.Set("Cache-Control", "private, max-age=3600")
		if kind == trash.Document {
			name, ext := f.OriginalFilename, path.Ext(f.File)
			if name == "" {
				if doc, err := s.Media.GetDocument(r.Context(), f.ObjectID); err == nil {
					name = doc.Title
				}
			}
			if !strings.EqualFold(path.Ext(name), ext) { // as on the site
				name += ext
			}
			header.Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name}))
		}
		_, _ = io.Copy(w, file)
	}
}
