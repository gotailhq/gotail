package media

import (
	"reflect"
	"sync/atomic"
)

// A project may bring its own image and document models, the same way it can
// bring its own account model (core/auth/model.go). Embed Image (or Document),
// add the fields the project needs, name the table, and hand the model to
// gotail.Config:
//
//	type MediaImage struct {
//	    media.Image `gorm:"embedded"`
//	    Credit      *string `json:"credit" label:"Credit"`
//	}
//
//	func (MediaImage) TableName() string { return "media_images" }
//
// Embedding is what makes it cheap: Base() is promoted from Image, so the
// project writes no methods beyond the table name, and every media field (title,
// alt text, storage path, dimensions, MIME type, uploader) keeps its own meaning.
// The framework reads and writes those through Base(); anything it needs to
// address generically — uploading, loading a row, saving one, naming the table —
// goes through this file's accessors, so a custom model is a registration rather
// than a fork.
//
// Renditions need no declaration at all: a rendition is a row of image id +
// filter spec in the framework's own table, not a foreign key into the image
// model, so it keeps working with whatever model a project brings. ImageRef
// values and chooser blocks are ids too, so they resolve through the registered
// model as well.
//
// Two rules, the same two accounts have. The media fields stay: they are what
// makes the row an image. And the model is registered before gotail.New migrates
// the database — naming it in Config does that — because it decides which table
// images live in. Swapping it later is a data migration.
type ImageModel interface {
	// Base is the embedded image record, promoted from Image, so a model that
	// embeds it satisfies this interface without declaring anything.
	Base() *Image
	// TableName is where images live (GORM's own interface), so a custom model
	// must answer something other than the built-in "images".
	TableName() string
}

// DocumentModel is the same arrangement for the document library.
type DocumentModel interface {
	Base() *Document
	TableName() string
}

// The registered models. Registration happens once at startup and reads happen
// on every request, so they are swapped atomically; last registration wins,
// which is also what lets a test build several apps in one process.
var (
	imageModel    atomic.Pointer[ImageModel]
	documentModel atomic.Pointer[DocumentModel]
)

// RegisterImageModel makes m the image model for this process. gotail.New calls
// it with Config.ImageModel; without one, images stay in the built-in table. It
// panics on a model that cannot be used, because that is a programming error
// rather than a runtime condition.
func RegisterImageModel(m ImageModel) {
	if m == nil {
		panic("media: the image model is nil")
	}
	if m.TableName() == "" {
		panic("media: an image model must name its table")
	}
	if m.Base() == nil {
		panic("media: an image model must embed media.Image")
	}
	if m.TableName() == (Image{}).TableName() && elemType(reflect.TypeOf(m)) != reflect.TypeOf(Image{}) {
		panic("media: a custom image model must use its own table name, not " + (Image{}).TableName())
	}
	imageModel.Store(&m)
}

// RegisterDocumentModel makes m the document model for this process, with the
// same rules as RegisterImageModel.
func RegisterDocumentModel(m DocumentModel) {
	if m == nil {
		panic("media: the document model is nil")
	}
	if m.TableName() == "" {
		panic("media: a document model must name its table")
	}
	if m.Base() == nil {
		panic("media: a document model must embed media.Document")
	}
	if m.TableName() == (Document{}).TableName() && elemType(reflect.TypeOf(m)) != reflect.TypeOf(Document{}) {
		panic("media: a custom document model must use its own table name, not " + (Document{}).TableName())
	}
	documentModel.Store(&m)
}

// elemType strips a pointer type: whether a model was registered as a value or
// as a pointer, rows are allocated as pointers to it.
func elemType(t reflect.Type) reflect.Type {
	if t.Kind() == reflect.Pointer {
		return t.Elem()
	}
	return t
}

// ImagePrototype is the registered image model, which is what the framework
// migrates and what new images are allocated from.
func ImagePrototype() ImageModel {
	if m := imageModel.Load(); m != nil {
		return *m
	}
	return &Image{}
}

// DocumentPrototype is the registered document model.
func DocumentPrototype() DocumentModel {
	if m := documentModel.Load(); m != nil {
		return *m
	}
	return &Document{}
}

// ImageTable is the table images live in. Queries the store cannot express
// through GORM's model — a raw count, a join — name it from here, so a custom
// model moves them along with it.
func ImageTable() string { return ImagePrototype().TableName() }

// DocumentTable is the table documents live in.
func DocumentTable() string { return DocumentPrototype().TableName() }

// NewImage allocates an empty image of the registered model.
func NewImage() ImageModel {
	return reflect.New(elemType(reflect.TypeOf(ImagePrototype()))).Interface().(ImageModel)
}

// NewDocument allocates an empty document of the registered model.
func NewDocument() DocumentModel {
	return reflect.New(elemType(reflect.TypeOf(DocumentPrototype()))).Interface().(DocumentModel)
}

// ResetModels puts the built-in image and document models back. gotail.New calls
// it for a Config that names neither, which is what keeps a process that builds
// several apps (a test suite) from inheriting the previous one's media.
func ResetModels() {
	imageModel.Store(nil)
	documentModel.Store(nil)
}
