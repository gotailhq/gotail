package media

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"time"

	"gotail.org/core/hooks"
	"gotail.org/internal/lookup"
	"gotail.org/internal/refusal"
	"gotail.org/internal/trash"
	"gotail.org/internal/unique"
)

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

// UploadDocument stores a new file with the title, uploader and file name of info. It
// refuses an image, whatever its name: those belong to the Images library.
func (s *Store) UploadDocument(ctx context.Context, info Document, r io.Reader) (*Document, error) {
	file, size, err := s.openFile(r)
	if err != nil {
		return nil, err
	}
	if file == nil {
		data, err := s.readUpload(r)
		if err != nil {
			return nil, err
		}
		file, size = bytes.NewReader(data), int64(len(data))
	}
	start := make([]byte, min(size, 1<<20)) // the rest never has to be in memory
	if _, err := io.ReadFull(file, start); err != nil {
		return nil, fmt.Errorf("media: reading upload: %w", err)
	}
	title, filename := storable(info.Title), baseName(strings.TrimSpace(storable(info.DownloadFilename)))
	ext := strings.ToLower(filepath.Ext(filename))
	if _, _, _, err := imageHeader(start); err == nil || ext == ".svg" { // which is looked through there
		return nil, refusal.New("This file is an image. Upload it under Images.")
	}
	if ext != "" && !safeExt(ext) {
		ext = ".bin"
	}
	mime, known := documentMimes[ext]
	if !known {
		mime = "application/octet-stream"
	}
	path, release, err := s.saveNew(ctx, documentsDir, firstSlug(withoutExt(filename), title)+ext, file)
	if err != nil {
		return nil, err
	}
	defer release()

	doc := NewDocument()
	base := doc.Base()
	base.Title = title
	base.File = path
	base.FileSize = size
	base.MimeType = mime
	base.UploadedBy = info.UploadedBy
	base.DownloadFilename = filename
	if err := s.SaveDocument(ctx, doc); err != nil {
		s.deleteFile(ctx, documentsDir, path)
		return nil, err
	}
	return base, nil
}

func (s *Store) SaveDocument(ctx context.Context, m DocumentModel) error {
	if err := hooks.Fire(ctx, hooks.HookBeforeSave, m); err != nil {
		return err
	}
	if err := unique.Check(s.db.WithContext(ctx), m, "document"); err != nil {
		return err
	}
	if err := lookup.Save(s.db.WithContext(ctx), m); err != nil {
		return fmt.Errorf("media: saving document: %w", err)
	}
	hooks.Fire(ctx, hooks.HookAfterSave, m)
	return nil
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

// DeleteDocument is Delete for a document.
func (s *Store) DeleteDocument(ctx context.Context, id uint) error {
	doc, err := s.DocumentByID(ctx, id)
	if err != nil {
		return err
	}
	e := trash.Entry{Kind: trash.Document, ObjectID: id, Title: doc.Base().Title}
	if err := s.discard(ctx, NewDocument(), e); err != nil {
		return err
	}
	hooks.Fire(ctx, hooks.HookAfterDelete, doc)
	return nil
}
