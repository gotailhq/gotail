package versioning

import (
	"context"
	"fmt"
)

// PruneToMaxPerObject deletes all but the newest max revisions of each object. A max of
// zero or less deletes nothing.
func (s *Store) PruneToMaxPerObject(ctx context.Context, max int) (int64, error) {
	if max <= 0 {
		return 0, nil
	}
	res := s.db.WithContext(ctx).Exec(`
		DELETE FROM revisions WHERE id IN (
			SELECT id FROM (
				SELECT id, ROW_NUMBER() OVER (
					PARTITION BY content_type, object_id
					ORDER BY created_at DESC, id DESC
				) AS rn
				FROM revisions
			) ranked WHERE ranked.rn > ?
		)`, max)
	if res.Error != nil {
		return 0, fmt.Errorf("versioning: trimming revisions: %w", res.Error)
	}
	return res.RowsAffected, nil
}

// PruneObject is PruneToMaxPerObject for a single object.
func (s *Store) PruneObject(ctx context.Context, contentType string, objectID uint, max int) (int64, error) {
	if max <= 0 {
		return 0, nil
	}
	res := s.db.WithContext(ctx).Exec(`
		DELETE FROM revisions
		WHERE content_type = ? AND object_id = ? AND id NOT IN (
			SELECT id FROM revisions
			WHERE content_type = ? AND object_id = ?
			ORDER BY created_at DESC, id DESC
			LIMIT ?
		)`, contentType, objectID, contentType, objectID, max)
	if res.Error != nil {
		return 0, fmt.Errorf("versioning: trimming revisions of %s:%d: %w", contentType, objectID, res.Error)
	}
	return res.RowsAffected, nil
}
