package admin

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/gotailhq/gotail/core/media"
)

type documentRow struct {
	ID      uint   `json:"id"`
	Title   string `json:"title"`
	SizeKB  string `json:"size_kb"`
	Mime    string `json:"mime"`
	FileURL string `json:"file_url"`
}

func documentRowFrom(doc *media.Document, store *media.Store) documentRow {
	return documentRow{
		ID:      doc.ID,
		Title:   doc.Title,
		SizeKB:  fmt.Sprintf("%.1f KB", float64(doc.FileSize)/1024),
		Mime:    doc.MimeType,
		FileURL: store.FileURL(doc.File),
	}
}

// apiDocumentList returns the document library, newest first. Optional ?q
// searches titles; ?page/?per_page paginate; ?id returns a single item.
func (s *Server) apiDocumentList(c *gin.Context) {
	p := parseListPaging(c)
	db := s.db.Order("id DESC")
	if p.ID != 0 {
		db = db.Where("id = ?", p.ID)
	} else if p.Query != "" {
		db = db.Where("title LIKE ? ESCAPE '\\'", likePattern(p.Query))
	}
	var docs []media.Document
	if err := db.Find(&docs).Error; err != nil {
		apiError(c, http.StatusInternalServerError, "listing documents: "+err.Error())
		return
	}
	rows := make([]documentRow, 0, len(docs))
	for i := range docs {
		rows = append(rows, documentRowFrom(&docs[i], s.mediaStore))
	}
	total, start, end := slicePage(rows, p)
	c.JSON(http.StatusOK, gin.H{
		"documents": rows[start:end],
		"total":     total,
		"page":      p.Page,
		"per_page":  effectivePerPage(p, total),
	})
}

// apiDocumentUpload accepts a multipart upload (fields: file, optional title).
func (s *Server) apiDocumentUpload(c *gin.Context) {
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
	doc, err := s.mediaStore.UploadDocument(c.Request.Context(), title, header.Filename, file, userID)
	if err != nil {
		apiError(c, http.StatusBadRequest, err.Error())
		return
	}
	c.JSON(http.StatusCreated, gin.H{"document": documentRowFrom(doc, s.mediaStore)})
}

// apiDocumentUpdate edits a document record's title.
func (s *Server) apiDocumentUpdate(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id == 0 {
		apiError(c, http.StatusBadRequest, "invalid document id")
		return
	}
	var in struct {
		Title string `json:"title"`
	}
	if err := c.ShouldBindJSON(&in); err != nil {
		apiError(c, http.StatusBadRequest, "invalid body")
		return
	}
	doc, err := s.mediaStore.GetDocument(c.Request.Context(), uint(id))
	if err != nil {
		apiError(c, http.StatusNotFound, "document not found")
		return
	}
	title := strings.TrimSpace(in.Title)
	if title == "" {
		title = doc.Title
	}
	if err := s.mediaStore.UpdateDocument(c.Request.Context(), doc.ID, title); err != nil {
		apiError(c, http.StatusInternalServerError, "saving document: "+err.Error())
		return
	}
	doc.Title = title
	c.JSON(http.StatusOK, gin.H{"document": documentRowFrom(doc, s.mediaStore)})
}

// apiDocumentDelete removes a document record and its file.
func (s *Server) apiDocumentDelete(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id == 0 {
		apiError(c, http.StatusBadRequest, "invalid document id")
		return
	}
	if err := s.mediaStore.DeleteDocument(c.Request.Context(), uint(id)); err != nil {
		apiError(c, http.StatusInternalServerError, "delete: "+err.Error())
		return
	}
	c.Status(http.StatusNoContent)
}
