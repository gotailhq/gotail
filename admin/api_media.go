package admin

import (
	"fmt"
	"net/http"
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
	db := s.db.Order("id DESC")
	if p.ID != 0 {
		db = db.Where("id = ?", p.ID)
	} else if p.Query != "" {
		like := likePattern(p.Query)
		db = db.Where("title LIKE ? ESCAPE '\\' OR alt_text LIKE ? ESCAPE '\\'", like, like)
	}
	var imgs []media.Image
	if err := db.Find(&imgs).Error; err != nil {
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

// apiMediaUpdate edits an image record's title and alt text.
func (s *Server) apiMediaUpdate(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id == 0 {
		apiError(c, http.StatusBadRequest, "invalid image id")
		return
	}
	var in struct {
		Title   string `json:"title"`
		AltText string `json:"alt_text"`
	}
	if err := c.ShouldBindJSON(&in); err != nil {
		apiError(c, http.StatusBadRequest, "invalid body")
		return
	}
	img, err := s.mediaStore.GetImage(c.Request.Context(), uint(id))
	if err != nil {
		apiError(c, http.StatusNotFound, "image not found")
		return
	}
	title := strings.TrimSpace(in.Title)
	if title == "" {
		title = img.Title
	}
	if err := s.mediaStore.UpdateImage(c.Request.Context(), img.ID, title, strings.TrimSpace(in.AltText)); err != nil {
		apiError(c, http.StatusInternalServerError, "saving image: "+err.Error())
		return
	}
	img.Title = title
	img.AltText = strings.TrimSpace(in.AltText)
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
