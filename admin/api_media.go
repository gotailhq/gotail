package admin

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	"gotail/core/media"
)

type mediaRow struct {
	ID     uint   `json:"id"`
	Title  string `json:"title"`
	Width  int    `json:"width"`
	Height int    `json:"height"`
	SizeKB string `json:"size_kb"`
	Mime   string `json:"mime"`
	FileURL string `json:"file_url"`
}

// apiMediaList returns the media library, newest first.
func (s *Server) apiMediaList(c *gin.Context) {
	var imgs []media.Image
	if err := s.db.Order("id DESC").Find(&imgs).Error; err != nil {
		apiError(c, http.StatusInternalServerError, "listing images: "+err.Error())
		return
	}
	rows := make([]mediaRow, 0, len(imgs))
	for _, img := range imgs {
		rows = append(rows, mediaRow{
			ID:      img.ID,
			Title:   img.Title,
			Width:   img.Width,
			Height:  img.Height,
			SizeKB:  fmt.Sprintf("%.1f KB", float64(img.FileSize)/1024),
			Mime:    img.MimeType,
			FileURL: s.mediaStore.FileURL(img.File),
		})
	}
	c.JSON(http.StatusOK, gin.H{"images": rows})
}

// apiMediaUpload accepts a multipart upload (fields: file, optional title).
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
	userID := uint(0)
	if sess := currentSession(c); sess != nil {
		userID = sess.UserID
	}
	img, err := s.mediaStore.Upload(c.Request.Context(), title, file, userID)
	if err != nil {
		apiError(c, http.StatusBadRequest, err.Error())
		return
	}
	c.JSON(http.StatusCreated, gin.H{"image": mediaRow{
		ID:      img.ID,
		Title:   img.Title,
		Width:   img.Width,
		Height:  img.Height,
		SizeKB:  fmt.Sprintf("%.1f KB", float64(img.FileSize)/1024),
		Mime:    img.MimeType,
		FileURL: s.mediaStore.FileURL(img.File),
	}})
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
