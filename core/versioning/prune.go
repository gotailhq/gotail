package versioning

import (
	"context"
	"fmt"
	"slices"

	"gorm.io/gorm"
)

// PruneToMaxPerObject deletes all but the newest max revisions of each object, and the one
// that was published last. A max of zero or less deletes nothing.
func (s *Store) PruneToMaxPerObject(ctx context.Context, max int) (int64, error) {
	// Most have no more than max, and an index knows that. Reading every revision takes seconds on a large site.
	crowded := s.db.Model(&Revision{}).Select("content_type", "object_id").Group("content_type, object_id").Having("count(*) > ?", max)
	return s.prune(ctx, s.db.Model(&Revision{}).Where("(content_type, object_id) IN (?)", crowded), max)
}

// PruneObject is PruneToMaxPerObject for a single object.
func (s *Store) PruneObject(ctx context.Context, contentType string, objectID uint, max int) (int64, error) {
	return s.prune(ctx, s.of(ctx, contentType, objectID), max)
}

func (s *Store) prune(ctx context.Context, revisions *gorm.DB, max int) (int64, error) {
	if max <= 0 {
		return 0, nil
	}
	ranked := revisions.Select(`id, status,
		ROW_NUMBER() OVER (PARTITION BY content_type, object_id ORDER BY created_at DESC, id DESC) AS rn,
		ROW_NUMBER() OVER (PARTITION BY content_type, object_id, status ORDER BY created_at DESC, id DESC) AS of_status`)
	old := s.db.Table("(?) AS ranked", ranked).Select("id").Where("rn > ? AND NOT (status = ? AND of_status = 1)", max, "published")
	res := s.db.WithContext(ctx).Where("id IN (?)", old).Delete(&Revision{})
	if res.Error != nil {
		return 0, fmt.Errorf("versioning: trimming revisions: %w", res.Error)
	}
	return res.RowsAffected, nil
}

// Forget deletes every revision of these objects.
func (s *Store) Forget(ctx context.Context, contentType string, objectIDs ...uint) error {
	for ids := range slices.Chunk(objectIDs, 1000) { // a statement holds a limited number of values
		if err := s.db.WithContext(ctx).Where("content_type = ? AND object_id IN ?", contentType, ids).Delete(&Revision{}).Error; err != nil {
			return fmt.Errorf("versioning: deleting revisions: %w", err)
		}
	}
	return nil
}
