package media

import (
	"reflect"
	"sync/atomic"
)

// ImageModel is what a project's own image model must satisfy: embed Image, add fields,
// name the table, and set it as gotail.Config.ImageModel.
//
// It decides which table images live in, so changing it later is a data migration.
type ImageModel interface {
	// Base is the embedded image record; embedding Image provides it.
	Base() *Image
	// TableName is where images live. A custom model cannot use the built-in "images".
	TableName() string
}

// DocumentModel is the same arrangement for the document library.
type DocumentModel interface {
	Base() *Document
	TableName() string
}

// Read on every request, so they are swapped atomically. The last registration wins.
var (
	imageModel    atomic.Pointer[ImageModel]
	documentModel atomic.Pointer[DocumentModel]
)

// RegisterImageModel makes m the image model for this process. It panics on a model that
// cannot be used.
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

// RegisterDocumentModel is RegisterImageModel for documents.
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

// elemType strips the pointer from a model registered as one.
func elemType(t reflect.Type) reflect.Type {
	if t.Kind() == reflect.Pointer {
		return t.Elem()
	}
	return t
}

// ImagePrototype is the registered image model.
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

// ImageTable is the table images live in.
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

// ResetModels puts the built-in image and document models back.
func ResetModels() {
	imageModel.Store(nil)
	documentModel.Store(nil)
}
