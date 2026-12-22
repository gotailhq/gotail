package media

import "time"

// Document is a non-image file in the media library (PDF, DOCX, XLSX, ...).
// DownloadFilename is what a download is saved as; the stored file keeps its own name.
type Document struct {
	ID               uint   `gorm:"primarykey"`
	Title            string `gorm:"not null"`
	File             string `gorm:"not null"` // Storage path
	FileSize         int64  `gorm:"not null"`
	MimeType         string `gorm:"not null"`
	DownloadFilename string
	UploadedBy       uint
	CreatedAt        time.Time
	UpdatedAt        time.Time
}

// TableName pins the table name.
func (Document) TableName() string { return "documents" }

// Base returns the document record itself, promoted into a project's own model.
func (d *Document) Base() *Document { return d }
