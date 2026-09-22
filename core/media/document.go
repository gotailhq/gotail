package media

import "time"

// Document is a non-image file in the media library (PDF, DOCX, XLSX, ...).
// Unlike Image it carries no dimensions or renditions: documents are served
// as downloads, so only the file, its size and MIME type matter.
type Document struct {
	ID         uint   `gorm:"primarykey"`
	Title      string `gorm:"size:255;not null"`
	File       string `gorm:"size:500;not null"` // Storage path
	FileSize   int64  `gorm:"not null"`
	MimeType   string `gorm:"size:100;not null"`
	UploadedBy uint
	CreatedAt  time.Time
	UpdatedAt  time.Time
}

// TableName pins the table name.
func (Document) TableName() string { return "documents" }

// Base returns the document record itself, promoted into a project's own
// document model the same way Image.Base is (see model.go).
func (d *Document) Base() *Document { return d }
