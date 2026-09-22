package admin

import (
	"fmt"
	"net/http"
	"reflect"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/gotailhq/gotail/core/media"
)

type mediaRow struct {
	ID      uint   `json:"id"`
	Title   string `json:"title"`
	AltText string `json:"alt_text"`
	Width   int    `json:"width"`
	Height  int    `json:"height"`
	SizeKB  string `json:"size_kb"`
	Mime    string `json:"mime"`
	FileURL string `json:"file_url"`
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

func mediaRowFrom(img *media.Image, store *media.Store) mediaRow {
	return mediaRow{
		ID:      img.ID,
		Title:   img.Title,
		AltText: img.AltText,
		Width:   img.Width,
		Height:  img.Height,
		SizeKB:  fmt.Sprintf("%.1f KB", float64(img.FileSize)/1024),
		Mime:    img.MimeType,
		FileURL: store.FileURL(img.File),
	}
}

// apiMediaList returns the media library, newest first. Optional ?q searches
// title and alt text; ?page/?per_page paginate; ?id returns a single item.
func (s *Server) apiMediaList(c *gin.Context) {
	p := parseListPaging(c)
	where := ""
	var args []any
	if p.ID != 0 {
		where, args = "id = ?", []any{p.ID}
	} else if p.Query != "" {
		like := likePattern(p.Query)
		where = `title LIKE ? ESCAPE '\' OR alt_text LIKE ? ESCAPE '\'`
		args = []any{like, like}
	}
	imgs, err := s.mediaStore.Images(c.Request.Context(), where, args...)
	if err != nil {
		apiError(c, http.StatusInternalServerError, "listing images: "+err.Error())
		return
	}
	rows := make([]mediaRow, 0, len(imgs))
	for i := range imgs {
		rows = append(rows, mediaRowFrom(&imgs[i], s.mediaStore))
	}
	total, start, end := slicePage(rows, p)
	c.JSON(http.StatusOK, gin.H{
		"images":   rows[start:end],
		"total":    total,
		"page":     p.Page,
		"per_page": effectivePerPage(p, total),
	})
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
func (s *Server) apiMediaUpload(c *gin.Context) {
	file, header, err := c.Request.FormFile("file")
	if err != nil {
		apiError(c, http.StatusBadRequest, "No file uploaded.")
		return
	}
	defer file.Close()
	title := strings.TrimSpace(c.PostForm("title"))
	if title == "" {
		title = header.Filename
	}
	altText := strings.TrimSpace(c.PostForm("alt_text"))
	userID := uint(0)
	if sess := currentSession(c); sess != nil {
		userID = sess.UserID
	}
	img, err := s.mediaStore.Upload(c.Request.Context(), title, file, userID)
	if err != nil {
		apiError(c, http.StatusBadRequest, err.Error())
		return
	}
	if altText != "" {
		if err := s.mediaStore.UpdateImage(c.Request.Context(), img.ID, img.Title, altText); err != nil {
			apiError(c, http.StatusInternalServerError, "saving image: "+err.Error())
			return
		}
		img.AltText = altText
	}
	c.JSON(http.StatusCreated, gin.H{"image": mediaRowFrom(img, s.mediaStore)})
}

// apiMediaGet returns the image edit form for one image: the fields every image
// has, plus whatever the registered image model adds. It is what the image
// screen renders, and the reason a custom image model needs no screen of its
// own.
func (s *Server) apiMediaGet(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id == 0 {
		apiError(c, http.StatusBadRequest, "invalid image id")
		return
	}
	m, err := s.mediaStore.ImageByID(c.Request.Context(), uint(id))
	if err != nil {
		apiError(c, http.StatusNotFound, "image not found")
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"image":  mediaRowFrom(m.Base(), s.mediaStore),
		"fields": s.imageFormFields(m),
	})
}

// apiMediaUpdate edits an image. The edit screen submits the whole form; the
// library's inline alt-text save submits one field. An update therefore writes
// only the fields the body carries, so either caller is safe — and a required
// title, or a required field the project's model declares, is refused when it is
// submitted empty.
func (s *Server) apiMediaUpdate(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id == 0 {
		apiError(c, http.StatusBadRequest, "invalid image id")
		return
	}
	var in map[string]string
	if err := c.ShouldBindJSON(&in); err != nil {
		apiError(c, http.StatusBadRequest, "invalid body")
		return
	}
	m, err := s.mediaStore.ImageByID(c.Request.Context(), uint(id))
	if err != nil {
		apiError(c, http.StatusNotFound, "image not found")
		return
	}
	img := m.Base()
	if title, carried := in["title"]; carried {
		title = strings.TrimSpace(title)
		if title == "" {
			apiError(c, http.StatusBadRequest, "field Title is required")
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
		apiError(c, http.StatusBadRequest, err.Error())
		return
	}
	if err := s.mediaStore.SaveImage(c.Request.Context(), m); err != nil {
		apiError(c, http.StatusInternalServerError, err.Error())
		return
	}
	c.JSON(http.StatusOK, gin.H{"image": mediaRowFrom(img, s.mediaStore)})
}

// apiMediaDelete removes an image record and its files.
func (s *Server) apiMediaDelete(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id == 0 {
		apiError(c, http.StatusBadRequest, "invalid image id")
		return
	}
	if err := s.mediaStore.Delete(c.Request.Context(), uint(id)); err != nil {
		apiError(c, http.StatusInternalServerError, "delete: "+err.Error())
		return
	}
	c.Status(http.StatusNoContent)
}
