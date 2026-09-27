package media

import "time"

// Document is a non-image file in the media library (PDF, DOCX, XLSX, ...).
// Unlike Image it carries no dimensions or renditions: documents are served
// as downloads.
//
// DownloadFilename is the name a download is saved under, and it is editable —
// "team-photo-9f8a1c.pdf" is not what anyone wants in their downloads folder, and
// renaming the record should be able to fix that. The stored file's own name is
// the content address and never changes; this is the name shown to whoever
// receives the file.
type Document struct {
	ID               uint   `gorm:"primarykey"`
	Title            string `gorm:"size:255;not null"`
	File             string `gorm:"size:500;not null"` // Storage path
	FileSize         int64  `gorm:"not null"`
	MimeType         string `gorm:"size:100;not null"`
	DownloadFilename string `gorm:"size:255"`
	UploadedBy       uint
	CreatedAt        time.Time
	UpdatedAt        time.Time
}

// TableName pins the table name.
func (Document) TableName() string { return "documents" }

// Base returns the document record itself, promoted into a project's own
// document model the same way Image.Base is (see model.go).
func (d *Document) Base() *Document { return d }
