package admin

import (
	"net/http"
	"strings"

	"gotail.org/core/hooks"
	"gotail.org/core/media"
	"gotail.org/core/search"
	"gotail.org/internal/refusal"
	"gotail.org/internal/trash"
)

type documentRow struct {
	ID      uint   `json:"id"`
	Title   string `json:"title"`
	Size    int64  `json:"size"` // in bytes
	Mime    string `json:"mime"`
	FileURL string `json:"file_url"`
}

// documentFormFields is the document edit form, with the fields of Config.DocumentModel.
func (s *Server) documentFormFields(m media.DocumentModel) []FieldView {
	fields := []FieldView{
		{Name: "title", Label: "Title", Kind: "text", Value: m.Base().Title, Required: true},
		{Name: "download_filename", Label: "File name", Kind: "text", Value: m.Base().DownloadFilename,
			HelpText: "What the file is called when somebody downloads it. Empty means the title."},
	}
	return append(fields, modelExtraFields(m, documentFieldNames)...)
}

func documentRowFrom(doc *media.Document) documentRow {
	return documentRow{
		ID:      doc.ID,
		Title:   doc.Title,
		Size:    doc.FileSize,
		Mime:    doc.MimeType,
		FileURL: doc.URL(),
	}
}

// apiDocumentList returns the document library, newest first. It takes q (searches
// titles), page, per_page, id (a single item) and formats ("pdf,docx").
func (s *Server) apiDocumentList(w http.ResponseWriter, r *http.Request) {
	p := parseListPaging(r)
	if p.ID != 0 {
		doc, err := s.Media.DocumentByID(r.Context(), p.ID)
		if err != nil {
			s.loadError(w, r, err, "document")
			return
		}
		row := documentRowFrom(doc.Base())
		writeJSON(w, http.StatusOK, H{"documents": []documentRow{row}, "total": 1, "page": 1, "per_page": 1})
		return
	}
	docs, total, err := s.Media.DocumentsPage(r.Context(), media.LibraryFilter{
		IDs:     p.IDs,
		Query:   p.Query,
		Formats: formatsOf(r),
		Limit:   p.PerPage,
		Offset:  (p.Page - 1) * p.PerPage,
	})
	if err != nil {
		s.fail(w, r, "listing documents", err)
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
	file, title, name, ok := s.uploadedFile(w, r)
	if !ok {
		return
	}
	defer file.Close()
	doc := media.Document{Title: title, DownloadFilename: name, UploadedBy: accountID(r.Context()), Upload: file}
	if err := s.DB.WithContext(r.Context()).Create(&doc).Error; err != nil {
		s.uploadStoreError(w, r, err)
		return
	}
	auditObject(r, "document", doc.ID, doc.Title)
	s.searchDocument(r.Context(), doc.ID)
	writeJSON(w, http.StatusCreated, H{"document": documentRowFrom(&doc)})
}

func (s *Server) loadDocument(w http.ResponseWriter, r *http.Request) (media.DocumentModel, bool) {
	return load(s, w, r, "document", s.Media.DocumentByID, func(m media.DocumentModel) string { return m.Base().Title })
}

func (s *Server) apiDocumentGet(w http.ResponseWriter, r *http.Request) {
	m, ok := s.loadDocument(w, r)
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, H{
		"document": documentRowFrom(m.Base()),
		"fields":   s.documentFormFields(m),
		"former":   s.formerRows(r.Context(), trash.Document, m.Base().ID, m.Base().Title),
	})
}

// apiDocumentUpdate edits a document. A field missing from the body is left alone.
func (s *Server) apiDocumentUpdate(w http.ResponseWriter, r *http.Request) {
	m, ok := s.loadDocument(w, r)
	if !ok {
		return
	}
	var in map[string]string
	if !s.readJSON(w, r, &in) {
		return
	}
	s.referToImages(r, m, in)
	err := s.saveRow(r.Context(), m, "document", false, func() error {
		if title, carried := in["title"]; carried {
			if m.Base().Title = strings.TrimSpace(title); m.Base().Title == "" {
				return refusal.On("title", "Title is required.")
			}
		}
		if name, carried := in["download_filename"]; carried {
			m.Base().DownloadFilename = strings.TrimSpace(name)
		}
		return bindForm(m, in, documentFieldNames, true)
	})
	if err != nil {
		s.saveError(w, r, err)
		return
	}
	hooks.Fire(r.Context(), hooks.HookAfterSave, m)
	s.searchDocument(r.Context(), m.Base().ID)
	writeJSON(w, http.StatusOK, H{"document": documentRowFrom(m.Base())})
}

func (s *Server) apiDocumentDelete(w http.ResponseWriter, r *http.Request) {
	m, ok := s.loadDocument(w, r)
	if !ok {
		return
	}
	id := m.Base().ID
	if err := s.Media.DeleteDocument(r.Context(), id); err != nil {
		s.saveError(w, r, err)
		return
	}
	s.searchRemoved(r.Context(), search.MediaDocumentKey, id)
	s.answerDeleted(w, r, trash.Document, id)
}
