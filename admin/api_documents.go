package admin

import (
	"fmt"
	"net/http"
	"reflect"
	"strconv"
	"strings"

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

func documentRowFrom(doc *media.Document) documentRow {
	return documentRow{
		ID:      doc.ID,
		Title:   doc.Title,
		SizeKB:  fmt.Sprintf("%.1f KB", float64(doc.FileSize)/1024),
		Mime:    doc.MimeType,
		FileURL: doc.URL(),
	}
}

// apiDocumentList returns the document library, newest first. Optional ?q
// searches titles; ?page/?per_page paginate; ?id returns a single item;
// ?formats=pdf,docx keeps only those file types, which is how a chooser that
// accepts only certain ones narrows its picker.
func (s *Server) apiDocumentList(w http.ResponseWriter, r *http.Request) {
	p := parseListPaging(r)
	formats := listFilter(r.URL.Query().Get("formats"))
	if p.ID != 0 {
		doc, err := s.mediaStore.DocumentByID(r.Context(), p.ID)
		if err != nil {
			apiError(w, http.StatusNotFound, "document not found")
			return
		}
		row := documentRowFrom(doc.Base())
		writeJSON(w, http.StatusOK, H{"documents": []documentRow{row}, "total": 1, "page": 1, "per_page": 1})
		return
	}
	docs, total, err := s.mediaStore.DocumentsPage(r.Context(), media.DocumentFilter{
		Query:  p.Query,
		Mimes:  mimesForFormats(formats),
		Limit:  p.PerPage,
		Offset: (p.Page - 1) * p.PerPage,
	})
	if err != nil {
		apiError(w, http.StatusInternalServerError, "listing documents: "+err.Error())
		return
	}
	rows := make([]documentRow, 0, len(docs))
	for i := range docs {
		rows = append(rows, documentRowFrom(&docs[i]))
	}
	writeJSON(w, http.StatusOK, H{
		"documents": rows,
		"total":     total,
		"page":      p.Page,
		"per_page":  effectivePerPage(p, total),
	})
}

// apiDocumentUpload accepts a multipart upload (fields: file, optional title).
func (s *Server) apiDocumentUpload(w http.ResponseWriter, r *http.Request) {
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
	userID := uint(0)
	if sess := currentSession(r); sess != nil {
		userID = sess.UserID
	}
	doc, err := s.mediaStore.UploadDocument(r.Context(), title, header.Filename, file, userID)
	if err != nil {
		uploadStoreError(w, err)
		return
	}
	s.searchDocument(r.Context(), doc.ID)
	writeJSON(w, http.StatusCreated, H{"document": documentRowFrom(doc)})
}

// apiDocumentGet returns the document edit form for one document: the fields
// every document has, plus whatever the registered document model adds.
func (s *Server) apiDocumentGet(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil || id == 0 {
		apiError(w, http.StatusBadRequest, "invalid document id")
		return
	}
	m, err := s.mediaStore.DocumentByID(r.Context(), uint(id))
	if err != nil {
		apiError(w, http.StatusNotFound, "document not found")
		return
	}
	writeJSON(w, http.StatusOK, H{
		"document": documentRowFrom(m.Base()),
		"fields":   s.documentFormFields(m),
	})
}

// apiDocumentUpdate edits a document. Only the fields the body carries are
// written, so a caller that sends the title alone leaves everything else alone.
func (s *Server) apiDocumentUpdate(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil || id == 0 {
		apiError(w, http.StatusBadRequest, "invalid document id")
		return
	}
	var in map[string]string
	if err := decodeJSON(r, &in); err != nil {
		apiError(w, http.StatusBadRequest, "invalid body")
		return
	}
	m, err := s.mediaStore.DocumentByID(r.Context(), uint(id))
	if err != nil {
		apiError(w, http.StatusNotFound, "document not found")
		return
	}
	if title, carried := in["title"]; carried {
		title = strings.TrimSpace(title)
		if title == "" {
			apiError(w, http.StatusBadRequest, "field Title is required")
			return
		}
		m.Base().Title = title
	}
	if err := bindFormValues(reflect.ValueOf(m), in, formBindOptions{skip: documentFieldNames, present: true}); err != nil {
		apiError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := s.mediaStore.SaveDocument(r.Context(), m); err != nil {
		apiError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.searchDocument(r.Context(), m.Base().ID)
	writeJSON(w, http.StatusOK, H{"document": documentRowFrom(m.Base())})
}

// apiDocumentDelete removes a document record and its file.
func (s *Server) apiDocumentDelete(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil || id == 0 {
		apiError(w, http.StatusBadRequest, "invalid document id")
		return
	}
	if err := s.mediaStore.DeleteDocument(r.Context(), uint(id)); err != nil {
		apiError(w, http.StatusInternalServerError, "delete: "+err.Error())
		return
	}
	s.searchDocumentRemoved(r.Context(), uint(id))
	w.WriteHeader(http.StatusNoContent)
}
