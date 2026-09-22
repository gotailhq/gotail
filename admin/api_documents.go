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

type documentRow struct {
	ID      uint   `json:"id"`
	Title   string `json:"title"`
	SizeKB  string `json:"size_kb"`
	Mime    string `json:"mime"`
	FileURL string `json:"file_url"`
}

// documentFieldNames are the names the document form owns (see
// core/media.Document); a project's document model is read for the fields it
// adds.
var documentFieldNames = map[string]bool{
	"id": true, "ID": true,
	"title": true, "Title": true,
	"file": true, "File": true,
	"file_size": true, "FileSize": true,
	"mime_type": true, "MimeType": true,
	"uploaded_by": true, "UploadedBy": true,
	"created_at": true, "CreatedAt": true,
	"updated_at": true, "UpdatedAt": true,
}

// documentFormFields describes the document edit form: the fields every document
// has, followed by the fields the registered document model adds
// (Config.DocumentModel).
func (s *Server) documentFormFields(m media.DocumentModel) []FieldView {
	fields := []FieldView{
		{Name: "title", Label: "Title", Kind: "text", Value: m.Base().Title, Required: true},
	}
	return append(fields, modelExtraFields(m, documentFieldNames)...)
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
	where := ""
	var args []any
	if p.ID != 0 {
		where, args = "id = ?", []any{p.ID}
	} else if p.Query != "" {
		where, args = `title LIKE ? ESCAPE '\'`, []any{likePattern(p.Query)}
	}
	docs, err := s.mediaStore.Documents(c.Request.Context(), where, args...)
	if err != nil {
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

// apiDocumentGet returns the document edit form for one document: the fields
// every document has, plus whatever the registered document model adds.
func (s *Server) apiDocumentGet(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id == 0 {
		apiError(c, http.StatusBadRequest, "invalid document id")
		return
	}
	m, err := s.mediaStore.DocumentByID(c.Request.Context(), uint(id))
	if err != nil {
		apiError(c, http.StatusNotFound, "document not found")
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"document": documentRowFrom(m.Base(), s.mediaStore),
		"fields":   s.documentFormFields(m),
	})
}

// apiDocumentUpdate edits a document. Only the fields the body carries are
// written, so a caller that sends the title alone leaves everything else alone.
func (s *Server) apiDocumentUpdate(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id == 0 {
		apiError(c, http.StatusBadRequest, "invalid document id")
		return
	}
	var in map[string]string
	if err := c.ShouldBindJSON(&in); err != nil {
		apiError(c, http.StatusBadRequest, "invalid body")
		return
	}
	m, err := s.mediaStore.DocumentByID(c.Request.Context(), uint(id))
	if err != nil {
		apiError(c, http.StatusNotFound, "document not found")
		return
	}
	if title, carried := in["title"]; carried {
		title = strings.TrimSpace(title)
		if title == "" {
			apiError(c, http.StatusBadRequest, "field Title is required")
			return
		}
		m.Base().Title = title
	}
	if err := bindFormValues(reflect.ValueOf(m), in, formBindOptions{skip: documentFieldNames, present: true}); err != nil {
		apiError(c, http.StatusBadRequest, err.Error())
		return
	}
	if err := s.mediaStore.SaveDocument(c.Request.Context(), m); err != nil {
		apiError(c, http.StatusInternalServerError, err.Error())
		return
	}
	c.JSON(http.StatusOK, gin.H{"document": documentRowFrom(m.Base(), s.mediaStore)})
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
