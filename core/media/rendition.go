package media

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"gorm.io/gorm/clause"

	"gotail.org/core/streamfield"
	"gotail.org/internal/lookup"
	"gotail.org/internal/slugs"
	"gotail.org/internal/together"
)

// Rendition is an image as a page shows it, in its original size or as a copy.
type Rendition = streamfield.Rendition

// StoredRendition is a copy that has been made.
type StoredRendition struct {
	ID         uint   `gorm:"primarykey"`
	ImageID    uint   `gorm:"uniqueIndex:idx_gotail_renditions_image_spec;not null"`
	FilterSpec string `gorm:"uniqueIndex:idx_gotail_renditions_image_spec;not null"` // see copyFor
	File       string `gorm:"not null"`
	Width      int
	Height     int
}

func (StoredRendition) TableName() string { return "gotail_renditions" }

var errNoStore = errors.New("media: gotail.New has to run first")

// Rendition is this image at a given size, made on first use. The spec is a filter chain (see
// ParseFilter): "fill-300x200|format-webp".
func (i *Image) Rendition(ctx context.Context, spec string) (Rendition, error) {
	sizes, err := i.Renditions(ctx, spec)
	if err != nil {
		return Rendition{}, err
	}
	return sizes[0], nil
}

// Renditions are several sizes in one call, in the order asked for.
//
//	sizes, err := img.Renditions(ctx, "width-400", "width-800", "width-1600")
func (i *Image) Renditions(ctx context.Context, specs ...string) ([]Rendition, error) {
	s := defaultStore.Load()
	if s == nil {
		return nil, errNoStore
	}

	out := make([]Rendition, 0, len(specs))
	if i.isSVG() {
		for _, spec := range specs {
			rd, err := i.drawn(spec)
			if err != nil {
				return nil, err
			}
			out = append(out, s.rendition(i, spec, rd))
		}
		return out, nil
	}

	wanted := make([]string, 0, len(specs))
	for _, spec := range specs {
		wanted = append(wanted, i.copyFor(spec))
	}
	var rows []StoredRendition
	if err := s.db.WithContext(ctx).
		Where("image_id = ? AND filter_spec IN ?", i.ID, wanted).
		Find(&rows).Error; err != nil {
		return nil, fmt.Errorf("media: reading renditions: %w", err)
	}
	stored := make(map[string]*StoredRendition, len(wanted))
	for n := range rows {
		stored[rows[n].FilterSpec] = &rows[n]
	}

	var missing []string
	for n, spec := range specs {
		if stored[wanted[n]] == nil && !slices.Contains(missing, spec) {
			missing = append(missing, spec)
		}
	}
	if len(missing) > 0 {
		made, err := s.makeRenditions(ctx, i.ID, missing)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", strings.Join(missing, ", "), err)
		}
		for n, spec := range missing {
			stored[i.copyFor(spec)] = made[n]
		}
	}

	for n, spec := range specs {
		out = append(out, s.rendition(i, spec, stored[wanted[n]]))
	}
	return out, nil
}

func (s *Store) rendition(img *Image, spec string, rd *StoredRendition) Rendition {
	filters, _ := ParseFilter(spec)
	return Rendition{URL: s.FileURL(rd.File), Alt: img.AltText, Width: rd.Width, Height: rd.Height, Focus: img.focusIn(filters)}
}

// MakeRendition returns the stored copy for spec, making it on first use, and again when its
// file is gone. Its File is a storage path; FileURL turns it into a URL.
func (s *Store) MakeRendition(ctx context.Context, imageID uint, spec string) (*StoredRendition, error) {
	if _, err := ParseFilter(spec); err != nil {
		return nil, err
	}
	if rd, err := s.storedRendition(ctx, imageID, spec); rd != nil || err != nil {
		return rd, err
	}
	made, err := s.makeRenditions(ctx, imageID, []string{spec})
	if err != nil {
		return nil, err
	}
	return made[0], nil
}

// makeRenditions makes several copies of one image, which is read only once for them.
func (s *Store) makeRenditions(ctx context.Context, imageID uint, specs []string) ([]*StoredRendition, error) {
	inTime, stop := context.WithTimeoutCause(ctx, patience, errNoAnswer)
	defer stop()
	// Making one is slow, so requests that arrive meanwhile wait for the first.
	release, err := s.busy.wait(inTime, fmt.Sprintf("image %d", imageID))
	if err != nil {
		return nil, err
	}
	defer release()
	made := make([]*StoredRendition, len(specs))
	for i, spec := range specs {
		if made[i], err = s.storedRendition(ctx, imageID, spec); err != nil {
			return nil, err
		}
	}
	if !slices.Contains(made, nil) {
		return made, nil
	}

	img, err := s.GetImage(ctx, imageID)
	if err != nil {
		return nil, err
	}
	if img.isSVG() {
		for i, spec := range specs {
			if made[i], err = img.drawn(spec); err != nil {
				return nil, err
			}
		}
		return made, nil
	}
	copies, err := s.newCopies(ctx, img, specs, made)
	for i, c := range copies {
		if c == nil {
			continue
		}
		var failed error
		if made[i], failed = s.keepCopy(ctx, img, specs[i], c); failed != nil {
			return nil, failed
		}
	}
	if err != nil {
		return nil, err
	}
	return made, nil
}

// patience is how long a picture waits for a storage, which can be a disk in the network or a bucket somewhere else.
const patience = time.Minute

var errNoAnswer = errors.New("media: the storage has not answered for a minute")

// newCopies makes the copies that are not made yet, up to the first one that fails. While it runs, the original is in memory, and the
// picture in it. The room for that is for all visitors together, so nobody waits for the storage in there.
func (s *Store) newCopies(ctx context.Context, img *Image, specs []string, made []*StoredRendition) ([]*newCopy, error) {
	for isIn := false; !isIn; {
		select {
		case s.originals <- struct{}{}:
			isIn = true
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(patience): // others may only take long
			if last := s.hung.Load(); last != nil && time.Since(*last) < 2*patience {
				return nil, errNoAnswer
			}
		}
	}
	next := sync.OnceFunc(func() { <-s.originals })
	defer next()
	inTime, stop := context.WithTimeoutCause(ctx, patience, errNoAnswer)
	defer stop()
	data, err := s.readFile(inTime, img.File)
	if errors.Is(err, errNoAnswer) {
		s.hung.Store(new(time.Now()))
	}
	if err != nil {
		return nil, err
	}
	leave, err := s.room(ctx, img.Width, img.Height)
	if err != nil {
		return nil, err
	}
	defer leave()
	next() // this one does not wait any more
	photo, err := decodeImage(data)
	if err != nil {
		return nil, err
	}
	copies := make([]*newCopy, len(specs))
	for i, spec := range specs {
		if made[i] != nil {
			continue
		}
		if copies[i], err = photo.copy(img, spec); err != nil {
			return copies, err
		}
	}
	return copies, nil
}

// newCopy is a copy that is not stored yet.
type newCopy struct {
	data   []byte
	format string
	w, h   int
}

// copy makes the copy of img, whose original o is, that spec describes.
func (o *original) copy(img *Image, spec string) (*newCopy, error) {
	filters, err := ParseFilter(spec)
	if err != nil {
		return nil, err
	}
	out, err := applyFilters(o, filters, img.FocalPointX, img.FocalPointY)
	if err != nil {
		return nil, err
	}
	format, quality := o.copyFormat(filters), 0
	for _, f := range filters {
		quality = cmp.Or(f.Quality, quality)
	}
	data, err := encodeImage(out, format, quality, colorProfile(o.data, o.format))
	if err != nil {
		return nil, err
	}
	return &newCopy{data, format, out.Bounds().Dx(), out.Bounds().Dy()}, nil
}

func (s *Store) keepCopy(ctx context.Context, img *Image, spec string, c *newCopy) (*StoredRendition, error) {
	kept := img.copyFor(spec)
	path, release, err := s.saveNew(ctx, renditionsDir, renditionFilename(img, kept, c.format), bytes.NewReader(c.data))
	if err != nil {
		return nil, err
	}
	defer release()

	rd := StoredRendition{
		ImageID:    img.ID,
		FilterSpec: kept,
		File:       path,
		Width:      c.w,
		Height:     c.h,
	}
	// Another server may store the same copy first. That is no error, or the page that waits for it would not be kept.
	created := s.db.WithContext(ctx).Clauses(clause.OnConflict{DoNothing: true}).Create(&rd)
	if created.Error == nil && created.RowsAffected > 0 {
		return &rd, nil
	}
	s.deleteFile(ctx, renditionsDir, path)
	var stored StoredRendition
	if err = created.Error; err == nil {
		err = lookup.First(s.db.WithContext(ctx).Where("image_id = ? AND filter_spec = ?", img.ID, kept), &stored)
	}
	if err == nil && s.isLost(ctx, &stored) {
		err = s.storage.Save(ctx, stored.File, bytes.NewReader(c.data)) // pages have this address
	}
	if err != nil {
		return nil, fmt.Errorf("media: recording rendition: %w", err)
	}
	return &stored, nil
}

// isLost reports whether the file of a copy is gone. Not every backup has them, because they can be made again.
func (s *Store) isLost(ctx context.Context, rd *StoredRendition) bool {
	there, err := s.storage.Exists(ctx, rd.File)
	return err == nil && !there
}

// deleteCopies deletes the copies of these images, or of all, if they are not in the library any more. It returns how many there
// were. The files go first: after a crash only the rows tell where they are.
func (s *Store) deleteCopies(ctx context.Context, images ...uint) (int64, error) {
	db := s.db.WithContext(ctx)
	inLibrary := db.Model(NewImage()).Select("1").Where("id = gotail_renditions.image_id")
	which := db.Where("NOT EXISTS (?)", inLibrary)
	if len(images) > 0 {
		which = which.Where("image_id IN ?", images)
	}
	var copies, gone []StoredRendition
	if err := which.Limit(1000).Find(&copies).Error; err != nil { // if there are more, the next FinishDeleting goes on
		return 0, err
	}
	var failed []error
	for _, c := range copies {
		var others int64 // with the same file
		err := db.Model(&StoredRendition{}).Where("file = ? AND EXISTS (?)", c.File, inLibrary).Count(&others).Error
		if err == nil && others == 0 && strings.HasPrefix(c.File, renditionsDir+"/") { // anywhere else a file may be an original
			err = s.storage.Delete(ctx, c.File)
		}
		if err != nil {
			failed = append(failed, err)
			continue
		}
		gone = append(gone, c)
	}
	if len(gone) > 0 {
		failed = append(failed, db.Delete(&gone).Error)
	}
	return int64(len(gone)), errors.Join(failed...)
}

// Rendition is an image for a page, as the copy that filter describes unless that is empty.
func (s *Store) Rendition(ctx context.Context, id uint, filter string) (Rendition, error) {
	m := NewImage()
	if err := together.First(s.db.WithContext(ctx), m, id); err != nil {
		return Rendition{}, err
	}
	img := m.Base()
	original := Rendition{URL: s.FileURL(img.File), Alt: img.AltText, Width: img.Width, Height: img.Height, Focus: img.focusIn(nil)}
	if filter == "" {
		return original, nil
	}
	rd, err := s.copyOf(ctx, img, filter)
	if err != nil {
		s.logf("image %d stays in its original size, not %s: %v", id, filter, err)
		return original, nil
	}
	return s.rendition(img, filter, rd), nil
}

// copyOf finds or makes the copy of img that filter describes.
func (s *Store) copyOf(ctx context.Context, img *Image, filter string) (*StoredRendition, error) {
	if img.isSVG() {
		return img.drawn(filter)
	}
	others := func() []uint { return together.Listed(s.db, ImageTable(), img.ID) }
	rd, ok, err := together.Find(s.db, ImageTable(), img.ID, others, (StoredRendition{}).TableName(), filter, func(ids []uint) (map[uint]*StoredRendition, error) {
		return s.storedRenditions(ctx, ids, filter)
	})
	if ok && err == nil && rd.FilterSpec == img.copyFor(filter) { // or the point has just been moved
		return rd, nil
	}
	s.makeNext(ctx, others(), filter)
	return s.MakeRendition(ctx, img.ID, filter)
}

// makeNext begins with the copies that a template asks for next, so that a page with many new pictures does not wait
// for one after the other. It begins with three at most, and with fewer on a small server: a list may be longer than what
// the template shows of it, and visitors who wait for another picture come after these. The first picture often has a size
// of its own, so the one before has to have this size.
func (s *Store) makeNext(ctx context.Context, others []uint, spec string) {
	n := min(len(others), runtime.GOMAXPROCS(0), 4) - 1
	if n < 1 {
		return
	}
	next, before := others[:n], others[len(others)-1]
	stored, err := s.storedRenditions(ctx, append(slices.Clone(next), before), spec)
	if err != nil || stored[before] == nil {
		return
	}
	ctx = context.WithoutCancel(ctx) // the next visitor wants them as well
	for _, id := range next {
		if stored[id] != nil {
			continue
		}
		release, _ := s.begun.take(fmt.Sprintf("%d|%s", id, spec))
		if release == nil {
			continue
		}
		s.ahead.Go(func() {
			// A picture that cannot be read is not tried again for each one before it in the list.
			defer time.AfterFunc(10*time.Second, release)
			// The template asks for this copy itself and learns what is wrong with it. In here a panic would end the program.
			defer func() { _ = recover() }()
			_, _ = s.MakeRendition(ctx, id, spec)
		})
	}
}

// Wait returns when no copies are being made any more that nobody has asked for yet. App.Close calls it.
func (s *Store) Wait() { s.ahead.Wait() }

// storedRendition returns nil when the rendition has not been made yet, or when its file is gone.
func (s *Store) storedRendition(ctx context.Context, imageID uint, spec string) (*StoredRendition, error) {
	found, err := s.storedRenditions(ctx, []uint{imageID}, spec)
	if rd := found[imageID]; rd != nil && !s.isLost(ctx, rd) {
		return rd, nil
	}
	return nil, err
}

func (s *Store) storedRenditions(ctx context.Context, imageIDs []uint, spec string) (map[uint]*StoredRendition, error) {
	var rows []StoredRendition
	err := whereCopyFor(s.db.WithContext(ctx).Where("gotail_renditions.image_id IN ?", imageIDs), spec).Find(&rows).Error
	found := make(map[uint]*StoredRendition, len(rows))
	for i := range rows {
		found[rows[i].ImageID] = &rows[i]
	}
	return found, err
}

const thumbSpec = "max-400x400|format-webp"

// Thumbnail returns the small copy of an image that lists show, making it if needed.
func (s *Store) Thumbnail(ctx context.Context, imageID uint) (*StoredRendition, error) {
	return s.MakeRendition(ctx, imageID, thumbSpec)
}

// Thumbnails returns the stored thumbnails of several images, keyed by image id. An
// image without one is absent from the map.
func (s *Store) Thumbnails(ctx context.Context, imageIDs []uint) (map[uint]*StoredRendition, error) {
	if len(imageIDs) == 0 {
		return nil, nil
	}
	return s.storedRenditions(ctx, imageIDs, thumbSpec)
}

// renditionFilename joins the name of the stored file, what the copy is kept under and the extension:
// "roman-popov.fill-300x150.format-jpeg.quality-60.at-820-410.jpg".
func renditionFilename(img *Image, kept, format string) string {
	stem := cmp.Or(slugs.Of(withoutExt(baseName(img.File))), "file")
	end := "." + strings.NewReplacer(" ", "", "|", ".", "@", ".at-", ",", "-").Replace(kept) + formatExts[format]
	stem = stem[:max(1, min(len(stem), maxStoredName-len(end)))]
	return strings.Trim(stem, "-") + end
}

// copyFormat is the last format that filters name, or else that of the original. One still GIF frame is best as a PNG.
func (o *original) copyFormat(filters []Filter) string {
	format := o.format
	if format == "gif" {
		format = "png"
	}
	for _, f := range filters {
		format = cmp.Or(f.Format, format)
	}
	return format
}
