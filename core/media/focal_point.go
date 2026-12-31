package media

import (
	"strconv"
	"strings"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// FocalPoint is where the focal point is in the original, in the words of CSS: "63% 40%", and
// "50% 50%" for an image without one. In a copy that is cropped it may be somewhere else, see
// ImageRef.FocalPoint.
func (i *Image) FocalPoint() string { return i.frame().position() }

func (i *Image) frame() frame { return frameOf(i.Width, i.Height, i.FocalPointX, i.FocalPointY) }

// focusIn is FocalPoint for the copy that filters make, or "" when there is none, or no telling
// where it is.
func (i *Image) focusIn(filters []Filter) string {
	if i.FocalPointX == nil && i.FocalPointY == nil || i.Width <= 0 || i.Height <= 0 {
		return ""
	}
	fr := i.frame()
	if i.isSVG() {
		filters = nil // it is not cropped
	}
	for _, f := range filters {
		fr, _, _ = fr.through(f)
	}
	return fr.position()
}

// crops reports whether a filter cuts something off, so that the focal point matters.
func crops(spec string) bool { return strings.Contains(spec, "fill-") }

// copyFor is what a copy is kept under, as StoredRendition.FilterSpec: its filter, and for a crop the
// focal point behind it: "fill-300x200@820,410". So a new point makes a new copy, with an
// address that no browser has seen. The old one stays for the pages that somebody else keeps.
func (i *Image) copyFor(spec string) string {
	if crops(spec) && i.FocalPointX != nil {
		spec += "@" + strconv.Itoa(*i.FocalPointX)
	}
	if crops(spec) && i.FocalPointY != nil {
		spec += "," + strconv.Itoa(*i.FocalPointY)
	}
	return spec
}

// whereCopyFor is copyFor in a query for renditions, for every image with its own focal point and with the file that it has now.
func whereCopyFor(db *gorm.DB, spec string) *gorm.DB {
	db = db.Joins("JOIN ? AS i ON i.id = gotail_renditions.image_id AND i.file = gotail_renditions.source", clause.Table{Name: ImageTable()})
	if !crops(spec) {
		return db.Where("gotail_renditions.filter_spec = ?", spec)
	}
	return db.Where("gotail_renditions.filter_spec = ? || COALESCE('@' || i.focal_point_x, '') || COALESCE(',' || i.focal_point_y, '')", spec)
}
