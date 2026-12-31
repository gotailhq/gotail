package media

import (
	"context"
	"io"
	"time"

	"gorm.io/gorm"

	"gotail.org/internal/lookup"
)

// Document is a non-image file in the media library (PDF, DOCX, XLSX, ...).
// DownloadFilename is what a download is saved as; the stored file keeps its own name. It also
// says what kind of document an Upload without a name is, such as the body of an http.Response.
type Document struct {
	ID               uint      `gorm:"primarykey" json:"id"`
	Title            string    `gorm:"not null" json:"title"`
	File             string    `gorm:"not null" json:"file"` // Storage path
	FileSize         int64     `gorm:"not null" json:"file_size"`
	MimeType         string    `gorm:"not null" json:"mime_type"`
	DownloadFilename string    `json:"download_filename"`
	UploadedBy       uint      `json:"uploaded_by"`
	CreatedAt        time.Time `json:"created_at"`
	UpdatedAt        time.Time `json:"updated_at"`

	// Upload is a new file. Create and Save store it, and set the fields about the file. It is nil again then.
	Upload   io.Reader `gorm:"-" json:"-"`
	FileHook fileHook  `gorm:"-" json:"-"` // lets the file follow what GORM does with the row. It has to come before DeletedAt.

	DeletedAt gorm.DeletedAt `gorm:"index:,where:deleted_at IS NOT NULL" json:"deleted_at,omitzero"` // since when it is in the trash bin
}

// TableName pins the table name.
func (Document) TableName() string { return "gotail_documents" }

// Base returns the document record itself, promoted into a project's own model.
func (d *Document) Base() *Document { return d }

var documentMimes = map[string]string{
	".pdf":  "application/pdf",
	".doc":  "application/msword",
	".docx": "application/vnd.openxmlformats-officedocument.wordprocessingml.document",
	".xls":  "application/vnd.ms-excel",
	".xlsx": "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet",
	".ppt":  "application/vnd.ms-powerpoint",
	".pptx": "application/vnd.openxmlformats-officedocument.presentationml.presentation",
	".rtf":  "application/rtf",
	".txt":  "text/plain",
	".md":   "text/markdown",
	".csv":  "text/csv",
	".zip":  "application/zip",
	".tar":  "application/x-tar",
	".gz":   "application/gzip",
}

// DocumentsPage returns one page of documents, newest first, and how many match in total.
func (s *Store) DocumentsPage(ctx context.Context, f LibraryFilter) ([]Document, int, error) {
	var out []Document
	total, err := f.find(s.db.WithContext(ctx).Model(NewDocument()), &out, "title")
	return out, total, err
}

// DocumentByID loads a document of the registered model, with a project's own fields.
func (s *Store) DocumentByID(ctx context.Context, id uint) (DocumentModel, error) {
	m := NewDocument()
	if err := lookup.First(s.db.WithContext(ctx), m, id); err != nil {
		return nil, err
	}
	return m, nil
}

func (s *Store) GetDocument(ctx context.Context, id uint) (*Document, error) {
	m, err := s.DocumentByID(ctx, id)
	if err != nil {
		return nil, err
	}
	return m.Base(), nil
}
