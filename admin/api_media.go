package admin

import (
	"cmp"
	"context"
	"fmt"
	"net/http"
	"reflect"
	"strconv"
	"strings"

	"gotail.org/core/auth"
	"gotail.org/core/media"
	"gotail.org/core/search"
	"gotail.org/core/streamfield"
	"gotail.org/internal/formfield"
	"gotail.org/internal/refusal"
)

type mediaRow struct {
	ID       uint   `json:"id"`
	Title    string `json:"title"`
	AltText  string `json:"alt_text"`
	Width    int    `json:"width"`
	Height   int    `json:"height"`
	Size     int64  `json:"size"` // in bytes
	Mime     string `json:"mime"`
	FileURL  string `json:"file_url"`
	ThumbURL string `json:"thumb_url"`
	Position string `json:"position"` // of the focal point, for object-position
}

// A project's own fields cannot take the names of the base fields.
var (
	imageFieldNames    = formfield.Names(reflect.TypeFor[media.Image](), "focal_point")
	documentFieldNames = formfield.Names(reflect.TypeFor[media.Document]())
	accountFieldNames  = formfield.Names(reflect.TypeFor[auth.User](), "password")
)

// imageFormFields is the image edit form, with the fields of Config.ImageModel. The focal point
// has its place on the picture, beside the other fields.
func (s *Server) imageFormFields(m media.ImageModel) []FieldView {
	img := m.Base()
	fields := []FieldView{
		{Name: "title", Label: "Title", Kind: "text", Value: img.Title, Required: true},
		{
			Name:     "alt_text",
			Label:    "Alt text",
			Kind:     "text",
			Value:    img.AltText,
			HelpText: "Says what the picture shows, for people who cannot see it.",
		},
		{Name: "focal_point", Label: "Focal point", Kind: "focal_point", Value: focalPoint(img)},
	}
	return append(fields, modelExtraFields(m, imageFieldNames)...)
}

// focalPoint is the value of the field: "820,410", in pixels of the original, or "" for none.
func focalPoint(img *media.Image) string {
	x, y := img.FocalPointX, img.FocalPointY
	if x == nil && y == nil {
		return ""
	}
	middleX, middleY := img.Width/2, img.Height/2 // for one that code has set only halfway
	return fmt.Sprintf("%d,%d", *cmp.Or(x, &middleX), *cmp.Or(y, &middleY))
}

func setFocalPoint(img *media.Image, value string) error {
	if value == "" {
		img.FocalPointX, img.FocalPointY = nil, nil
		return nil
	}
	across, down, _ := strings.Cut(value, ",")
	x, errX := strconv.Atoi(across)
	y, errY := strconv.Atoi(down)
	if errX != nil || errY != nil || x < 0 || y < 0 || x > img.Width || y > img.Height {
		return refusal.On("focal_point", "The focal point has to be inside the picture.")
	}
	img.FocalPointX, img.FocalPointY = &x, &y
	return nil
}

// mediaRowFrom builds a list row, making the thumbnail if the upload did not.
func (s *Server) mediaRowFrom(ctx context.Context, img *media.Image) mediaRow {
	row := mediaRowOf(img)
	if wantsThumbnail(img) {
		thumb, err := s.Media.Thumbnail(ctx, img.ID)
		if err != nil {
			s.logf("thumbnail for image %d: %v", img.ID, err)
			return row
		}
		row.ThumbURL = s.Media.FileURL(thumb.File)
	}
	return row
}

// mediaRows builds several rows with one query for their thumbnails.
func (s *Server) mediaRows(ctx context.Context, imgs []media.Image) []mediaRow {
	var ids []uint
	for i := range imgs {
		if wantsThumbnail(&imgs[i]) {
			ids = append(ids, imgs[i].ID)
		}
	}
	thumbs, err := s.Media.Thumbnails(ctx, ids)
	if err != nil {
		s.logf("thumbnails: %v", err)
	}
	rows := make([]mediaRow, len(imgs))
	for i := range imgs {
		if thumb := thumbs[imgs[i].ID]; thumb != nil {
			rows[i] = mediaRowOf(&imgs[i])
			rows[i].ThumbURL = s.Media.FileURL(thumb.File)
		} else {
			rows[i] = s.mediaRowFrom(ctx, &imgs[i])
		}
	}
	return rows
}

// mediaRowOf is a row's own fields, without the thumbnail.
func mediaRowOf(img *media.Image) mediaRow {
	return mediaRow{
		ID:       img.ID,
		Title:    img.Title,
		AltText:  img.AltText,
		Width:    img.Width,
		Height:   img.Height,
		Size:     img.FileSize,
		Mime:     img.MimeType,
		FileURL:  img.URL(),
		Position: img.FocalPoint(),
	}
}

func wantsThumbnail(img *media.Image) bool {
	return strings.HasPrefix(img.MimeType, "image/")
}

// apiMediaList returns the media library, newest first. It takes q (searches title and
// alt text), page, per_page, id (a single item) and formats ("png,jpeg").
func (s *Server) apiMediaList(w http.ResponseWriter, r *http.Request) {
	p := parseListPaging(r)
	formats := listFilter(r.URL.Query().Get("formats"))
	if p.ID != 0 {
		img, err := s.Media.ImageByID(r.Context(), p.ID)
		if err != nil {
			s.loadError(w, r, err, "image")
			return
		}
		row := s.mediaRowFrom(r.Context(), img.Base())
		writeJSON(w, http.StatusOK, H{"images": []mediaRow{row}, "total": 1, "page": 1, "per_page": 1})
		return
	}
	imgs, total, err := s.Media.ImagesPage(r.Context(), media.ImageFilter{
		Query:  p.Query,
		Mimes:  mimesForFormats(formats),
		Limit:  p.PerPage,
		Offset: (p.Page - 1) * p.PerPage,
	})
	if err != nil {
		s.fail(w, r, "listing images", err)
		return
	}
	rows := s.mediaRows(r.Context(), imgs)
	writeJSON(w, http.StatusOK, H{
		"images":   rows,
		"total":    total,
		"page":     p.Page,
		"per_page": effectivePerPage(p, total),
	})
}

// mimesForFormats turns formats ("jpeg", "pdf") into MIME types, ignoring unknown ones.
func mimesForFormats(formats map[string]bool) []string {
	if len(formats) == 0 {
		return nil
	}
	out := make([]string, 0, len(formats))
	for ext := range formats {
		out = append(out, streamfield.MimesForExt(ext)...)
	}
	return out
}

// effectivePerPage is the per_page of a list response: the total when there is no paging.
func effectivePerPage(p listPaging, total int) int {
	if p.PerPage > 0 {
		return p.PerPage
	}
	return total
}

// apiMediaUpload accepts a multipart upload: file, and optionally title and alt_text.
func (s *Server) apiMediaUpload(w http.ResponseWriter, r *http.Request) {
	file, title, name, ok := s.uploadedFile(w, r)
	if !ok {
		return
	}
	defer file.Close()
	info := media.Image{Title: title, AltText: strings.TrimSpace(r.PostFormValue("alt_text")), OriginalFilename: name, UploadedBy: accountID(r.Context())}
	img, err := s.Media.UploadImage(r.Context(), info, file)
	if err != nil {
		s.uploadStoreError(w, r, err)
		return
	}
	auditObject(r, "image", img.ID, img.Title)
	s.searchImage(r.Context(), img.ID)
	row := s.mediaRowFrom(r.Context(), img)
	writeJSON(w, http.StatusCreated, H{"image": row})
}

func (s *Server) loadImage(w http.ResponseWriter, r *http.Request) (media.ImageModel, bool) {
	id, ok := routeID(w, r, "image")
	if !ok {
		return nil, false
	}
	m, err := s.Media.ImageByID(r.Context(), id)
	if err != nil {
		s.loadError(w, r, err, "image")
		return nil, false
	}
	auditObject(r, "image", id, m.Base().Title)
	return m, true
}

func (s *Server) apiMediaGet(w http.ResponseWriter, r *http.Request) {
	m, ok := s.loadImage(w, r)
	if !ok {
		return
	}
	row := s.mediaRowFrom(r.Context(), m.Base())
	writeJSON(w, http.StatusOK, H{
		"image":  row,
		"fields": s.imageFormFields(m),
	})
}

// apiMediaUpdate edits an image. A field missing from the body is left alone, because the
// media list sends the alt text alone.
func (s *Server) apiMediaUpdate(w http.ResponseWriter, r *http.Request) {
	m, ok := s.loadImage(w, r)
	if !ok {
		return
	}
	var in map[string]string
	if !readJSON(w, r, &in) {
		return
	}
	img := m.Base()
	if title, carried := in["title"]; carried {
		title = strings.TrimSpace(title)
		if title == "" {
			apiFieldError(w, http.StatusBadRequest, "Title is required.", "title")
			return
		}
		img.Title = title
	}
	if alt, carried := in["alt_text"]; carried {
		img.AltText = strings.TrimSpace(alt)
	}
	if point, carried := in["focal_point"]; carried {
		if err := setFocalPoint(img, point); err != nil {
			s.saveError(w, r, err)
			return
		}
	}
	if err := bindForm(m, in, imageFieldNames, true); err != nil {
		s.saveError(w, r, err)
		return
	}
	if err := s.Media.SaveImage(r.Context(), m); err != nil {
		s.saveError(w, r, err)
		return
	}
	s.searchImage(r.Context(), img.ID)
	row := s.mediaRowFrom(r.Context(), img)
	writeJSON(w, http.StatusOK, H{"image": row})
}

func (s *Server) apiMediaDelete(w http.ResponseWriter, r *http.Request) {
	m, ok := s.loadImage(w, r)
	if !ok {
		return
	}
	id := m.Base().ID
	if err := s.Media.Delete(r.Context(), id); err != nil {
		s.saveError(w, r, err)
		return
	}
	s.searchRemoved(r.Context(), search.MediaImageKey, id)
	w.WriteHeader(http.StatusNoContent)
}
