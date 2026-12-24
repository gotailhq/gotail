package media

import "time"

// Document is a non-image file in the media library (PDF, DOCX, XLSX, ...).
// DownloadFilename is what a download is saved as; the stored file keeps its own name.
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
}

// TableName pins the table name.
func (Document) TableName() string { return "gotail_documents" }

// Base returns the document record itself, promoted into a project's own model.
func (d *Document) Base() *Document { return d }
