package media

import (
	"bytes"
	"cmp"
	"context"
	"fmt"
	"io"
	"path"
	"path/filepath"
	"reflect"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"gotail.org/internal/refusal"
	"gotail.org/internal/trash"
)

// filed is a row with a file: an *Image or a *Document, or a model of the project that embeds one of them.
type filed interface {
	shelf() *shelf
	parts() parts
	// become takes over the fields of GoTail from another image or document.
	become(other filed)
	clean()
}

// parts are the fields that images, documents and former files have in common around a file. What one of them lacks leads nowhere.
type parts struct {
	id          *uint
	title, file *string
	w, h        *int
	size        *int64
	mime, name  *string // name is what the file was called where it comes from
	x, y        **int   // the focal point
	updated     *time.Time
	upload      *io.Reader
	deleted     *gorm.DeletedAt
}

func nowhere() parts {
	return parts{new(uint), new(string), new(string), new(int), new(int), new(int64), new(string), new(string), new(*int), new(*int), new(time.Time), new(io.Reader), new(gorm.DeletedAt)}
}

// take gives p the file of another one, with all that belongs to it.
func (p parts) take(from parts) {
	*p.file, *p.w, *p.h, *p.size = *from.file, *from.w, *from.h, *from.size
	*p.mime, *p.name, *p.x, *p.y = *from.mime, *from.name, *from.x, *from.y
}

func (i *Image) shelf() *shelf      { return images }
func (i *Image) become(other filed) { *i = *other.(interface{ Base() *Image }).Base() }
func (i *Image) clean() {
	i.Title, i.AltText, i.OriginalFilename = storable(i.Title), storable(i.AltText), nameOnly(i.OriginalFilename)
}

func (i *Image) parts() parts {
	return parts{&i.ID, &i.Title, &i.File, &i.Width, &i.Height, &i.FileSize, &i.MimeType, &i.OriginalFilename, &i.FocalPointX, &i.FocalPointY, &i.UpdatedAt, &i.Upload, &i.DeletedAt}
}

func (d *Document) shelf() *shelf      { return documents }
func (d *Document) become(other filed) { *d = *other.(interface{ Base() *Document }).Base() }
func (d *Document) clean() {
	d.Title, d.DownloadFilename = storable(d.Title), nameOnly(d.DownloadFilename)
}

func (d *Document) parts() parts {
	p := nowhere()
	p.id, p.title, p.file, p.size, p.mime, p.name = &d.ID, &d.Title, &d.File, &d.FileSize, &d.MimeType, &d.DownloadFilename
	p.updated, p.upload, p.deleted = &d.UpdatedAt, &d.Upload, &d.DeletedAt
	return p
}

// rowIn returns nil when v is neither an image nor a document.
func rowIn(v reflect.Value) filed {
	if v = reflect.Indirect(v); v.Kind() != reflect.Struct {
		return nil
	}
	if !v.CanAddr() {
		own := reflect.New(v.Type()).Elem()
		own.Set(v)
		v = own
	}
	row, _ := v.Addr().Interface().(filed)
	return row
}

// shelf is one of the two halves of the library.
type shelf struct {
	kind    string // as in the trash bin
	dir     string
	columns []string // about the file
	name    string   // the column with its name
	blank   func() filed
}

// table is that of the library, which the project may have changed.
func (sh *shelf) table() clause.Table {
	return clause.Table{Name: sh.blank().(interface{ TableName() string }).TableName()}
}

var (
	images = &shelf{
		kind: trash.Image, dir: originalDir, name: "original_filename", blank: func() filed { return NewImage().(filed) },
		columns: []string{"file", "width", "height", "file_size", "mime_type", "original_filename", "focal_point_x", "focal_point_y"},
	}
	documents = &shelf{
		kind: trash.Document, dir: documentsDir, name: "download_filename", blank: func() filed { return NewDocument().(filed) },
		columns: []string{"file", "file_size", "mime_type", "download_filename"},
	}
)

func shelfOf(kind string) *shelf {
	if kind == trash.Document {
		return documents
	}
	return images
}

var imageExts = map[string]bool{".jpg": true, ".jpeg": true, ".png": true, ".gif": true, ".webp": true, ".svg": true}

// refuses says why a new file cannot take the place of the one that old has.
func (sh *shelf) refuses(old parts, in *incoming) error {
	const svg = "image/" + svgFormat
	ext := strings.ToLower(path.Ext(*old.file))
	switch {
	case sh == images && *old.mime == svg && *in.mime != svg:
		return refusal.New("Only another SVG can take the place of this one.")
	case sh == images && *old.mime != svg && *in.mime == svg:
		return refusal.New("An SVG cannot take the place of a photo.")
	case sh == documents && ext != "" && in.ext != ext:
		return refusal.New("Only another %s file can take the place of this one.", strings.ToUpper(ext[1:]))
	}
	return nil
}

// isNamedByFile reports whether a document is called as its file was, and nobody has given it another name for downloads.
func isNamedByFile(doc parts) bool {
	is, was := withoutExt(path.Base(*doc.file)), firstSlug(withoutExt(*doc.name), *doc.title)
	return *doc.name != "" && (is == was || len(is) == len(withSuffix(was)) && strings.HasPrefix(is, was+"_"))
}

// nameOnly is the name of a file without the folders and what a database cannot store.
func nameOnly(filename string) string { return baseName(strings.TrimSpace(storable(filename))) }

// calledBy is the name that a file has by itself, as one of the disk does.
func calledBy(file io.Reader) string {
	if named, ok := file.(interface{ Name() string }); ok {
		if name := nameOnly(named.Name()); !strings.HasPrefix(name, "multipart-") { // what Go calls the file that it keeps an upload in
			return name
		}
	}
	return ""
}

// extOf is the extension of the first name that has one.
func extOf(names ...string) string {
	for _, name := range names {
		if ext := filepath.Ext(name); ext != "" {
			return strings.ToLower(ext)
		}
	}
	return ""
}

// incoming is a new file on its way into the library.
type incoming struct {
	parts // file is where the storage has it by now
	src   io.ReadSeeker
	ext   string
	thumb *newCopy
	leave func() // others may take its name
}

// release lets others have the name of the file.
func (in *incoming) release() {
	in.leave()
	in.leave = func() {}
}

// again is the file for another try.
func (in *incoming) again() io.Reader {
	_, _ = in.src.Seek(0, io.SeekStart)
	return in.src
}

// receive reads a new file, and refuses what does not belong on the shelf. ext says what a document is.
func (s *Store) receive(ctx context.Context, sh *shelf, file io.Reader, ext string) (*incoming, error) {
	filename := calledBy(file)
	src, size, err := s.rereadable(file, filename)
	if err != nil {
		return nil, err
	}
	in := &incoming{parts: nowhere(), src: src, leave: func() {}}
	*in.size, *in.name = size, filename
	if sh == documents {
		in.ext = ext
		return in, in.readDocument()
	}
	data := make([]byte, size)
	if _, err := io.ReadFull(src, data); err != nil {
		return in, fmt.Errorf("media: reading upload: %w", err)
	}
	photo, thumb, err := s.openUpload(ctx, filename, data)
	if err != nil {
		return in, err
	}
	in.ext, in.thumb = formatExts[photo.format], thumb
	*in.w, *in.h, *in.mime = photo.w, photo.h, "image/"+photo.format
	return in, nil
}

func (in *incoming) readDocument() error {
	start := make([]byte, min(*in.size, 1<<20)) // the rest never has to be in memory
	if _, err := io.ReadFull(in.src, start); err != nil {
		return fmt.Errorf("media: reading upload: %w", err)
	}
	if _, _, _, err := imageHeader(start); err == nil || in.ext == ".svg" { // which is looked through there
		return refusal.New("This file is an image. Upload it under Images.")
	}
	if in.ext != "" && !safeExt(in.ext) {
		in.ext = ".bin"
	}
	*in.mime = cmp.Or(documentMimes[in.ext], "application/octet-stream")
	return nil
}

// place stores the file under a free name. That is in its address, so it says what a picture shows, and which document it is. called is the
// name of the file.
func (s *Store) place(ctx context.Context, db *gorm.DB, sh *shelf, in *incoming, called, title string) error {
	filename := withoutExt(called)
	if imageExts[strings.ToLower(filepath.Ext(title))] {
		title = withoutExt(title)
	}
	name := firstSlug(title, filename)
	if sh == documents {
		name = firstSlug(filename, title)
	}
	file, leave, err := s.saveNew(ctx, db, sh.dir, name+in.ext, in.src)
	if err == nil {
		*in.file, in.leave = file, leave
	}
	return err
}

// rereadable returns r itself if it is a file, on the disk or in memory, and what is in it if it can only be read once.
func (s *Store) rereadable(r io.Reader, filename string) (io.ReadSeeker, int64, error) {
	if file, size, err := s.openFile(r); file != nil || err != nil {
		return file, size, err
	}
	data, err := s.readUpload(r)
	return buffered{bytes.NewReader(data), filename}, int64(len(data)), err
}

// buffered is a file that was read from something else.
type buffered struct {
	*bytes.Reader
	name string
}

func (b buffered) Name() string { return b.name }
