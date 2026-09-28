package admin

import (
	"context"
	"fmt"
	"net/http"
	"reflect"
	"strconv"
	"strings"

	"github.com/gotailhq/gotail/core/media"
	"github.com/gotailhq/gotail/core/streamfield"
)

type mediaRow struct {
	ID       uint   `json:"id"`
	Title    string `json:"title"`
	AltText  string `json:"alt_text"`
	Width    int    `json:"width"`
	Height   int    `json:"height"`
	SizeKB   string `json:"size_kb"`
	Mime     string `json:"mime"`
	FileURL  string `json:"file_url"`
	ThumbURL string `json:"thumb_url"`
}

// imageFieldNames are the names the image form owns: the fields every image has
// (see core/media.Image). A project's image model is read for the fields it adds,
// and one that shadows a base field is left to the base definition.
var imageFieldNames = map[string]bool{
	"id": true, "ID": true,
	"title": true, "Title": true,
	"alt_text": true, "AltText": true,
	"file": true, "File": true,
	"width": true, "Width": true,
	"height": true, "Height": true,
	"file_size": true, "FileSize": true,
	"mime_type": true, "MimeType": true,
	"focal_point_x": true, "FocalPointX": true,
	"focal_point_y": true, "FocalPointY": true,
	"uploaded_by": true, "UploadedBy": true,
	"created_at": true, "CreatedAt": true,
	"updated_at": true, "UpdatedAt": true,
}

// imageFormFields describes the image edit form: the fields every image has,
// followed by the fields the registered image model adds (Config.ImageModel). A
// project's own fields need no form code — they are rendered by the same
// reflective builder pages and snippets use. Focal points stay API-only for now:
// they steer cropping but no screen offers them yet.
func (s *Server) imageFormFields(m media.ImageModel) []FieldView {
	img := m.Base()
	fields := []FieldView{
		{Name: "title", Label: "Title", Kind: "text", Value: img.Title, Required: true},
		{
			Name:     "alt_text",
			Label:    "Alt text",
			Kind:     "text",
			Value:    img.AltText,
			HelpText: "Describes the picture for screen readers; rendered as the alt attribute wherever the image appears.",
		},
	}
	return append(fields, modelExtraFields(m, imageFieldNames)...)
}

// mediaRowFrom builds a list row, making the thumbnail if the upload did not.
func (s *Server) mediaRowFrom(ctx context.Context, img *media.Image) (mediaRow, error) {
	row := mediaRowOf(img)
	if !wantsThumbnail(img) {
		return row, nil
	}
	rd, err := s.mediaStore.Thumbnail(ctx, img.ID)
	if err != nil {
		return row, err
	}
	row.ThumbURL = s.mediaStore.FileURL(rd.File)
	return row, nil
}

// mediaRows builds the rows for a page of images. The thumbnails that exist come
// from one query; an image without one takes the expensive path on its own.
func (s *Server) mediaRows(ctx context.Context, imgs []media.Image) []mediaRow {
	ids := make([]uint, 0, len(imgs))
	for i := range imgs {
		if wantsThumbnail(&imgs[i]) {
			ids = append(ids, imgs[i].ID)
		}
	}
	thumbs, err := s.mediaStore.Thumbnails(ctx, ids)
	if err != nil {
		s.logf("thumbnails: %v", err)
	}
	rows := make([]mediaRow, 0, len(imgs))
	for i := range imgs {
		img := &imgs[i]
		row := mediaRowOf(img)
		if !wantsThumbnail(img) {
			rows = append(rows, row)
			continue
		}
		rd := thumbs[img.ID]
		if rd == nil {
			s.logf("thumbnail for image %d is missing, making it", img.ID)
			if rd, err = s.mediaStore.Thumbnail(ctx, img.ID); err != nil {
				s.logf("thumbnail for image %d: %v", img.ID, err)
				rows = append(rows, row)
				continue
			}
		}
		row.ThumbURL = s.mediaStore.FileURL(rd.File)
		rows = append(rows, row)
	}
	return rows
}

// mediaRowOf is a row's own fields, without the thumbnail.
func mediaRowOf(img *media.Image) mediaRow {
	return mediaRow{
		ID:      img.ID,
		Title:   img.Title,
		AltText: img.AltText,
		Width:   img.Width,
		Height:  img.Height,
		SizeKB:  fmt.Sprintf("%.1f KB", float64(img.FileSize)/1024),
		Mime:    img.MimeType,
		FileURL: img.URL(),
	}
}

// wantsThumbnail reports whether a row gets a thumbnail: only images have one.
func wantsThumbnail(img *media.Image) bool {
	return strings.HasPrefix(img.MimeType, "image/")
}

// apiMediaList returns the media library, newest first. Optional ?q searches
// title and alt text; ?page/?per_page paginate; ?id returns a single item;
// ?formats=png,jpeg keeps only those image formats, which is how a chooser that
// accepts only certain ones narrows its picker.
func (s *Server) apiMediaList(w http.ResponseWriter, r *http.Request) {
	p := parseListPaging(r)
	formats := listFilter(r.URL.Query().Get("formats"))
	if p.ID != 0 {
		img, err := s.mediaStore.ImageByID(r.Context(), p.ID)
		if err != nil {
			apiError(w, http.StatusNotFound, "image not found")
			return
		}
		row, err := s.mediaRowFrom(r.Context(), img.Base())
		if err != nil {
			s.logf("thumbnail for image %d: %v", p.ID, err)
		}
		writeJSON(w, http.StatusOK, H{"images": []mediaRow{row}, "total": 1, "page": 1, "per_page": 1})
		return
	}
	imgs, total, err := s.mediaStore.ImagesPage(r.Context(), media.ImageFilter{
		Query:  p.Query,
		Mimes:  mimesForFormats(formats),
		Limit:  p.PerPage,
		Offset: (p.Page - 1) * p.PerPage,
	})
	if err != nil {
		apiError(w, http.StatusInternalServerError, "listing images: "+err.Error())
		return
	}
	// Only the rows being returned have their thumbnails resolved: the rest of
	// the library is a count and a slice, not twenty round trips per page.
	rows := s.mediaRows(r.Context(), imgs)
	writeJSON(w, http.StatusOK, H{
		"images":   rows,
		"total":    total,
		"page":     p.Page,
		"per_page": effectivePerPage(p, total),
	})
}

// mimesForFormats turns the extension vocabulary a chooser is written in
// ("jpeg", "pdf") into the MIME types the library stores. An unrecognised format
// contributes nothing — it can match nothing anyway.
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

// effectivePerPage is the per_page echoed in list responses: the requested
// page size, or the full count when the request was unpaginated.
func effectivePerPage(p listPaging, total int) int {
	if p.PerPage > 0 {
		return p.PerPage
	}
	return total
}

// apiMediaUpload accepts a multipart upload (fields: file, optional title,
// optional alt_text).
func (s *Server) apiMediaUpload(w http.ResponseWriter, r *http.Request) {
	// Only wrap the body when there is a cap: MaxBytesReader with a limit of 0
	// refuses every body outright, so "no limit" has to mean leaving it alone.
	if limit := s.uploadLimit(); limit > 0 {
		r.Body = http.MaxBytesReader(w, r.Body, limit)
	}
	file, header, err := r.FormFile("file")
	if err != nil {
		uploadRequestError(w, err)
		return
	}
	defer file.Close()
	title := strings.TrimSpace(r.PostFormValue("title"))
	if title == "" {
		title = header.Filename
	}
	altText := strings.TrimSpace(r.PostFormValue("alt_text"))
	userID := uint(0)
	if sess := currentSession(r); sess != nil {
		userID = sess.UserID
	}
	img, err := s.mediaStore.UploadNamed(r.Context(), title, header.Filename, file, userID)
	if err != nil {
		uploadStoreError(w, err)
		return
	}
	if altText != "" {
		if err := s.mediaStore.UpdateImage(r.Context(), img.ID, img.Title, altText); err != nil {
			apiError(w, http.StatusInternalServerError, "saving image: "+err.Error())
			return
		}
		img.AltText = altText
	}
	s.searchImage(r.Context(), img.ID)
	row, err := s.mediaRowFrom(r.Context(), img)
	if err != nil {
		s.logf("thumbnail for image %d: %v", img.ID, err)
	}
	writeJSON(w, http.StatusCreated, H{"image": row})
}

// apiMediaGet returns the image edit form for one image: the fields every image
// has, plus whatever the registered image model adds. It is what the image
// screen renders, and the reason a custom image model needs no screen of its
// own.
func (s *Server) apiMediaGet(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil || id == 0 {
		apiError(w, http.StatusBadRequest, "invalid image id")
		return
	}
	m, err := s.mediaStore.ImageByID(r.Context(), uint(id))
	if err != nil {
		apiError(w, http.StatusNotFound, "image not found")
		return
	}
	row, err := s.mediaRowFrom(r.Context(), m.Base())
	if err != nil {
		s.logf("thumbnail for image %d: %v", m.Base().ID, err)
	}
	writeJSON(w, http.StatusOK, H{
		"image":  row,
		"fields": s.imageFormFields(m),
	})
}

// apiMediaUpdate edits an image. The edit screen submits the whole form; the
// library's inline alt-text save submits one field. An update therefore writes
// only the fields the body carries, so either caller is safe — and a required
// title, or a required field the project's model declares, is refused when it is
// submitted empty.
func (s *Server) apiMediaUpdate(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil || id == 0 {
		apiError(w, http.StatusBadRequest, "invalid image id")
		return
	}
	var in map[string]string
	if err := decodeJSON(r, &in); err != nil {
		apiError(w, http.StatusBadRequest, "invalid body")
		return
	}
	m, err := s.mediaStore.ImageByID(r.Context(), uint(id))
	if err != nil {
		apiError(w, http.StatusNotFound, "image not found")
		return
	}
	img := m.Base()
	if title, carried := in["title"]; carried {
		title = strings.TrimSpace(title)
		if title == "" {
			apiError(w, http.StatusBadRequest, "field Title is required")
			return
		}
		img.Title = title
	}
	if alt, carried := in["alt_text"]; carried {
		img.AltText = strings.TrimSpace(alt)
	}
	// The project's own fields, through the same reflective binder the rest of
	// the admin uses. Only the fields this body carries are written.
	if err := bindFormValues(reflect.ValueOf(m), in, formBindOptions{skip: imageFieldNames, present: true}); err != nil {
		apiError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := s.mediaStore.SaveImage(r.Context(), m); err != nil {
		apiError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.searchImage(r.Context(), img.ID)
	row, err := s.mediaRowFrom(r.Context(), img)
	if err != nil {
		s.logf("thumbnail for image %d: %v", img.ID, err)
	}
	writeJSON(w, http.StatusOK, H{"image": row})
}

// apiMediaDelete removes an image record and its files.
func (s *Server) apiMediaDelete(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil || id == 0 {
		apiError(w, http.StatusBadRequest, "invalid image id")
		return
	}
	if err := s.mediaStore.Delete(r.Context(), uint(id)); err != nil {
		apiError(w, http.StatusInternalServerError, "delete: "+err.Error())
		return
	}
	s.searchImageRemoved(r.Context(), uint(id))
	w.WriteHeader(http.StatusNoContent)
}
