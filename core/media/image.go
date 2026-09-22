package media

import "time"

// Image is the media library image model. AltText carries the author's
// description of the picture; it is rendered as the alt attribute wherever
// the image appears (for example in stream field chooser blocks).
type Image struct {
	ID          uint      `gorm:"primarykey"`
	Title       string    `gorm:"size:255;not null"`
	AltText     string    `gorm:"size:500"`
	File        string    `gorm:"size:500;not null"` // Storage path
	Width       int       `gorm:"not null"`
	Height      int       `gorm:"not null"`
	FileSize    int64     `gorm:"not null"`
	MimeType    string    `gorm:"size:100;not null"`
	FocalPointX *int
	FocalPointY *int
	UploadedBy  uint
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

// TableName pins the table name.
func (Image) TableName() string { return "images" }

// Base returns the image record itself. A project's own image model embeds
// Image, which promotes this method: that is what lets such a model satisfy
// ImageModel without writing a line (see model.go).
func (i *Image) Base() *Image { return i }

// Rendition is a derived image variant for a filter spec.
type Rendition struct {
	ID         uint   `gorm:"primarykey"`
	ImageID    uint   `gorm:"index;not null"`
	FilterSpec string `gorm:"size:255;not null"` // e.g., "fill-300x200", "width-800"
	File       string `gorm:"size:500;not null"`
	Width      int
	Height     int
}

// TableName pins the table name.
func (Rendition) TableName() string { return "renditions" }
