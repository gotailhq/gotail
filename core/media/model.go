package media

import (
	"reflect"
	"sync/atomic"
)

// ImageModel is what a project's own image model must satisfy: embed Image, add fields, and
// set it as gotail.Config.ImageModel.
//
// The fields are added to the table of Image, so the images that are in it stay. A model that
// names another table starts without any.
type ImageModel interface {
	// Base is the embedded image record; embedding Image provides it.
	Base() *Image
	// TableName is where images live. Embedding Image provides it too.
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
