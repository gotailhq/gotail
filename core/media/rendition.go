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

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"gotail.org/core/streamfield"
	"gotail.org/internal/lookup"
	"gotail.org/internal/migrate"
	"gotail.org/internal/slugs"
	"gotail.org/internal/together"
	"gotail.org/internal/trash"
)

// Rendition is an image as a page shows it, in its original size or as a copy.
type Rendition = streamfield.Rendition

// StoredRendition is a copy that has been made.
type StoredRendition struct {
	ID         uint   `gorm:"primarykey"`
	ImageID    uint   `gorm:"uniqueIndex:idx_gotail_renditions_copy;not null"`
	FilterSpec string `gorm:"uniqueIndex:idx_gotail_renditions_copy;not null"`            // see copyFor
	Source     string `gorm:"uniqueIndex:idx_gotail_renditions_copy;not null;default:''"` // the file of the image that it was made of
	File       string `gorm:"not null"`
	// IsEmpty is set while it has no file: another program has only planned it, or its image got another file or went to the trash bin. GoTail
	// makes one when somebody asks for the address, but a storage that gives out its files itself does not.
	IsEmpty bool `gorm:"not null;default:false"`
	Width   int
	Height  int
}

func (StoredRendition) TableName() string { return "gotail_renditions" }

// Migrate creates or updates the tables of the copies and of the former files. That of the images has to be there.
func Migrate(db *gorm.DB) error {
	if err := migrate.Tables(db, &StoredRendition{}, &FormerFile{}); err != nil {
		return err
	}
	const old = "idx_gotail_renditions_image_spec" // before v0.1.4, when an image had one file for ever
	if !db.Migrator().HasIndex(&StoredRendition{}, old) {
		return nil
	}
	const fill = "UPDATE gotail_renditions SET source = COALESCE((SELECT i.file FROM ? AS i WHERE i.id = gotail_renditions.image_id), '')"
	if err := db.Exec(fill, clause.Table{Name: ImageTable()}).Error; err != nil {
		return err
	}
	return db.Migrator().DropIndex(&StoredRendition{}, old)
}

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
	s := library()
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
	if err := s.made(s.db.WithContext(ctx)).
		Where("image_id = ? AND filter_spec IN ? AND source = ?", i.ID, wanted, i.File).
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
	if err := s.comeHome(ctx, trash.Image, imageID); err != nil {
		return nil, err
	}
	for { // until nobody has replaced the file meanwhile
		img, err := s.GetImage(ctx, imageID)
		if err != nil {
			return nil, err
		}
		made, err := s.renditionsOf(ctx, img, specs)
		if isOld, errOld := s.removeOld(ctx, img); errOld != nil || !isOld {
			return made, cmp.Or(err, errOld)
		}
	}
}

// removeOld deletes the copies that were just made of img, if it has another file by now, or is in the trash bin. It reports whether that is so.
func (s *Store) removeOld(ctx context.Context, img *Image) (isOld bool, err error) {
	db, n := s.db.WithContext(ctx), int64(0)
	if err := db.Model(NewImage()).Where("id = ? AND file = ?", img.ID, img.File).Count(&n).Error; err != nil || n > 0 {
		return false, err
	}
	return true, s.emptyCopies(ctx, db, img.ID, img.File)
}

// renditionsOf finds the copies of an image as it is in img, and makes those that are missing.
func (s *Store) renditionsOf(ctx context.Context, img *Image, specs []string) (made []*StoredRendition, err error) {
	made = make([]*StoredRendition, len(specs))
	for i, spec := range specs {
		if made[i], err = s.storedRendition(ctx, img.ID, spec); err != nil {
			return nil, err
		}
	}
	if !slices.Contains(made, nil) {
		return made, nil
	}
	if img.isSVG() {
		for i, spec := range specs {
			if made[i], err = img.drawn(spec); err != nil {
				return nil, err
			}
		}
		return made, nil
	}
	if s.storage == nil {
		for i, spec := range specs {
			if made[i] == nil {
				if made[i], err = s.planned(ctx, img, spec); err != nil {
					return nil, err
				}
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

// keepThumbnail stores the thumbnail that receive has made.
func (s *Store) keepThumbnail(ctx context.Context, img *Image, thumb *newCopy) error {
	if _, err := s.keepCopy(ctx, img, thumbSpec, thumb); err != nil {
		return err
	}
	_, err := s.removeOld(ctx, img)
	return err
}

func (s *Store) keepCopy(ctx context.Context, img *Image, spec string, c *newCopy) (*StoredRendition, error) {
	kept := img.copyFor(spec)
	path, release, err := s.saveNew(ctx, s.db.WithContext(ctx), renditionsDir, renditionFilename(img, kept, c.format), bytes.NewReader(c.data))
	if err != nil {
		return nil, err
	}
	defer release()

	rd := StoredRendition{
		ImageID:    img.ID,
		FilterSpec: kept,
		Source:     img.File,
		File:       path,
		Width:      c.w,
		Height:     c.h,
	}
	isNew, err := s.keepRow(ctx, &rd)
	if err != nil || !isNew {
		s.deleteFile(ctx, renditionsDir, path)
	}
	if err == nil && !isNew && s.isLost(ctx, &rd) {
		err = s.storage.Save(ctx, rd.File, bytes.NewReader(c.data)) // pages have this address
	}
	if err == nil && rd.IsEmpty {
		err = s.db.WithContext(ctx).Model(&rd).UpdateColumn("is_empty", false).Error
	}
	if err != nil {
		return nil, fmt.Errorf("media: recording rendition: %w", err)
	}
	return &rd, nil
}

// keepRow stores rd, unless there is such a copy: then rd becomes that one. Another server may store the same copy first, which is no
// error, or the page that waits for it would not be kept.
func (s *Store) keepRow(ctx context.Context, rd *StoredRendition) (isNew bool, err error) {
	db := s.db.WithContext(ctx)
	created := db.Clauses(clause.OnConflict{DoNothing: true}).Create(rd)
	if created.Error != nil || created.RowsAffected > 0 {
		return created.Error == nil, created.Error
	}
	var stored StoredRendition
	err = lookup.First(db.Where("image_id = ? AND filter_spec = ? AND source = ?", rd.ImageID, rd.FilterSpec, rd.Source), &stored)
	*rd = stored
	return false, err
}

// planned stores what a copy will be, without its file. The site makes that when somebody asks for it, as it does for one that is
// lost. An address that no code has asked for stays one that is not there.
func (s *Store) planned(ctx context.Context, img *Image, spec string) (*StoredRendition, error) {
	filters, err := ParseFilter(spec)
	if err != nil {
		return nil, err
	}
	o := &original{format: strings.TrimPrefix(img.MimeType, "image/"), w: img.Width, h: img.Height}
	format := o.copyFormat(filters)
	if formatExts[format] == "" || o.w <= 0 || o.h <= 0 { // stored by code
		return nil, fmt.Errorf("media: nobody knows the type or the size of image %d", img.ID)
	}
	size := frameOf(o.w, o.h, img.FocalPointX, img.FocalPointY)
	for _, f := range filters {
		if size, _, err = size.through(f); err != nil {
			return nil, err
		}
		if format == "webp" {
			size = size.within(maxWebPSide)
		}
	}
	kept := img.copyFor(spec)
	path, release, err := s.freeName(ctx, s.db.WithContext(ctx), renditionsDir, renditionFilename(img, kept, format))
	if err != nil {
		return nil, err
	}
	defer release()
	rd := StoredRendition{ImageID: img.ID, FilterSpec: kept, Source: img.File, File: path, IsEmpty: true, Width: int(size.w), Height: int(size.h)}
	if _, err := s.keepRow(ctx, &rd); err != nil {
		return nil, fmt.Errorf("media: recording rendition: %w", err)
	}
	return &rd, nil
}

// isLost reports whether the file of a copy is gone. Not every backup has them, because they can be made again.
func (s *Store) isLost(ctx context.Context, rd *StoredRendition) bool {
	if s.storage == nil {
		return false // the site makes it again
	}
	there, err := s.storage.Exists(ctx, rd.File)
	return err == nil && !there
}

// deleteCopies deletes the copies of these images, or of all, if they are not in the library any more. The files go first: after a crash
// only the rows tell where they are. The rows stay as long as the image is in the trash bin, because it may come back: see emptyCopies. So do
// those of a former file, whose copies are gone unless the program has ended while it made one.
func (s *Store) deleteCopies(ctx context.Context, images ...uint) error {
	db := s.db.WithContext(ctx)
	image := db.Model(NewImage()).Select("1").Where("id = gotail_renditions.image_id").Session(&gorm.Session{})
	inLibrary := image.Where("file = gotail_renditions.source OR gotail_renditions.is_empty").Session(&gorm.Session{})
	isGone := db.Where("NOT EXISTS (?)", image.Unscoped()).Session(&gorm.Session{})
	which := db.Where("NOT EXISTS (?)", inLibrary)
	if len(images) > 0 {
		which = which.Where("image_id IN ?", images)
	}
	which = which.Order("id").Limit(atOnce).Session(&gorm.Session{})
	var failed []error
	for last, isMore := uint(0), true; isMore; {
		var some, gone []StoredRendition
		if err := which.Where("id > ?", last).Find(&some).Error; err != nil || len(some) == 0 {
			return errors.Join(append(failed, err)...)
		}
		last = some[len(some)-1].ID
		var files, shared []string // with a copy of an image that is there
		for _, c := range some {
			files = append(files, c.File)
		}
		if err := db.Model(&StoredRendition{}).Where("file IN ? AND EXISTS (?)", files, inLibrary).Pluck("file", &shared).Error; err != nil {
			return errors.Join(append(failed, err)...)
		}
		for _, c := range some {
			if !slices.Contains(shared, c.File) && strings.HasPrefix(c.File, renditionsDir+"/") { // anywhere else a file may be an original
				if err := s.storage.Delete(ctx, c.File); err != nil {
					failed = append(failed, err)
					continue
				}
			}
			gone = append(gone, c)
		}
		isMore = len(some) == atOnce && len(gone) > 0 // or the storage does not answer
		if len(gone) > 0 {
			failed = append(failed, isGone.Delete(&gone).Error)
		}
		if len(gone) > 0 && len(images) == 0 { // the images of the others are still there
			failed = append(failed, db.Model(&gone).UpdateColumn("is_empty", true).Error)
		}
	}
	return errors.Join(failed...)
}

// emptyCopies deletes the files of the copies that were made of a former file of an image. Their rows stay: somebody may have the
// addresses, see NowAt.
func (s *Store) emptyCopies(ctx context.Context, db *gorm.DB, imageID uint, source string) error {
	var files []string
	copies := db.Model(&StoredRendition{}).Where("image_id = ? AND source = ?", imageID, source).Session(&gorm.Session{})
	err := copies.Pluck("file", &files).Error
	if err != nil || len(files) == 0 || s.storage == nil {
		return err
	}
	for _, file := range files {
		if strings.HasPrefix(file, renditionsDir+"/") {
			if err := s.storage.Delete(ctx, file); err != nil {
				return err
			}
		}
	}
	return copies.UpdateColumn("is_empty", true).Error
}

// made leaves out copies without a file, unless this program has no files at all.
func (s *Store) made(db *gorm.DB) *gorm.DB {
	if s.storage == nil {
		return db
	}
	return db.Where("NOT gotail_renditions.is_empty")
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

// Shown is an image as a text or a block shows it. Without a filter, as in a text, nobody has asked for a size, and the photo of a
// phone would be several megabytes. A GIF may move, which its copy does not.
func (s *Store) Shown(ctx context.Context, id uint, filter string) (Rendition, error) {
	p, err := s.Rendition(ctx, id, filter)
	if err != nil || filter != "" || max(p.Width, p.Height) <= widest {
		return p, err
	}
	if ext, err := s.imageType(ctx, id); err != nil || ext == ".gif" {
		return p, err
	}
	highest := widest
	if p.Height > p.Width { // a long screenshot would become a narrow strip
		highest = maxWebPSide
	}
	return s.Rendition(ctx, id, fmt.Sprintf("max-%dx%d|format-webp", widest, highest))
}

const widest = 1600 // in pixels, twice as wide as most texts are; also in internal/admin

// copyOf finds or makes the copy of img that filter describes.
func (s *Store) copyOf(ctx context.Context, img *Image, filter string) (*StoredRendition, error) {
	if img.isSVG() {
		return img.drawn(filter)
	}
	others := func() []uint { return together.Listed(s.db, ImageTable(), img.ID) }
	rd, ok, err := together.Find(s.db, ImageTable(), img.ID, others, (StoredRendition{}).TableName(), filter, func(ids []uint) (map[uint]*StoredRendition, error) {
		return s.storedRenditions(ctx, ids, filter)
	})
	if ok && err == nil && rd.FilterSpec == img.copyFor(filter) && rd.Source == img.File { // or either has just been changed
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
	if n < 1 || s.storage == nil {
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
	err := whereCopyFor(s.made(s.db.WithContext(ctx)).Where("gotail_renditions.image_id IN ?", imageIDs), spec).Find(&rows).Error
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
