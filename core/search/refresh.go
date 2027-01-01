package search

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"

	"gorm.io/gorm"

	"gotail.org/core/page"
)

// Refresh puts right what the index has missed: the program or the database went away right after a change, or of two
// changes at the same moment the older one was indexed last. It only reads the texts of what differs, and of types that do
// not say when a row was changed, because they have no UpdatedAt. A backend of the project cannot say what it has, so for
// that Refresh does nothing. App.StartJobs calls it at the start and every hour.
func (x *Indexer) Refresh(ctx context.Context) error {
	backend := x.builtIn()
	if backend == nil {
		return nil
	}
	var entries []ContentIndex
	// This comes before the content is read, or what is added in between would look as if it were gone.
	err := backend.conn(ctx).Select("content_type", "object_id", "page", "live", "state").Find(&entries).Error
	if err != nil {
		return fmt.Errorf("search: reading the index: %w", err)
	}
	return x.catchUp(ctx, entries)
}

// catchUp brings the index in step with what is stored. entries is all that it has. What comes up in the content is taken out of left, so
// in the end left has what is gone.
func (x *Indexer) catchUp(ctx context.Context, entries []ContentIndex) error {
	type object struct {
		contentType string
		id          uint
	}
	left := make(map[object]ContentIndex, len(entries)) // those whose object has not come up yet
	for _, e := range entries {
		left[object{e.ContentType, e.ObjectID}] = e
	}
	changed := func(stored []ContentIndex) (ids []uint) {
		for _, now := range stored {
			at := object{now.ContentType, now.ObjectID}
			if e, ok := left[at]; !ok || e.State != now.State+x.rules()[now.ContentType] || e.Live != now.Live {
				ids = append(ids, now.ObjectID)
			}
			delete(left, at)
		}
		return ids
	}

	pages, err := storedPages(x.db.WithContext(ctx))
	if err != nil {
		return err
	}
	ids, gone := changed(pages), map[string][]uint{}
	var trashed []uint // which keep their entries
	isLeft := func(e ContentIndex) bool { return e.Page }
	if x.isBeside && slices.ContainsFunc(slices.Collect(maps.Values(left)), isLeft) {
		if err := x.db.WithContext(ctx).Unscoped().Model(&page.BasePage{}).Where("deleted_at IS NOT NULL").Order("id").Pluck("id", &trashed).Error; err != nil {
			return fmt.Errorf("search: listing the trash bin: %w", err)
		}
	}
	for at, e := range left {
		if _, isTrashed := slices.BinarySearch(trashed, at.id); isLeft(e) && !isTrashed {
			gone[at.contentType] = append(gone[at.contentType], at.id)
		}
	}
	failed := []error{x.removeAll(ctx, gone), x.indexStored(ctx, ids)}
	for _, t := range tables() {
		rows, err := t.stored(x.db.WithContext(ctx))
		failed = append(failed, err)
		if errors.As(err, new(unread)) {
			continue
		}
		ids := changed(rows)
		for at := range left {
			if at.contentType == t.key {
				ids = append(ids, at.id)
			}
		}
		failed = append(failed, x.indexRows(ctx, t, ids...))
	}
	return errors.Join(failed...)
}

// storedPages lists pages as the index has them if it is right, but without their texts.
func storedPages(which *gorm.DB) (pages []ContentIndex, err error) {
	err = which.Model(&page.BasePage{}).Where("depth > 0").Order("path").
		Select("content_type", "id AS object_id", "live", "updated_at").Find(&pages).Error
	if err != nil {
		return nil, fmt.Errorf("search: listing pages: %w", err)
	}
	for i, p := range pages {
		pages[i].State = p.UpdatedAt.UnixMicro()
	}
	return pages, nil
}

// removeAll removes the objects with these IDs, by type.
func (x *Indexer) removeAll(ctx context.Context, gone map[string][]uint) error {
	var failed []error
	for contentType, ids := range gone {
		for some := range slices.Chunk(ids, 1000) { // a statement holds a limited number of values
			failed = append(failed, x.Remove(ctx, contentType, some...))
		}
	}
	return errors.Join(failed...)
}
