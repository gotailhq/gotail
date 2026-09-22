package versioning

import (
	"context"
	"fmt"
)

// Revision history grows with every save, so it is capped: each object keeps its
// newest N revisions (gotail.Config.RevisionMaxPerObject, applied by
// PruneToMaxPerObject at startup and by PruneObject as each revision is
// recorded). Nothing ages out on its own — a count is the limit, because that is
// what bounds the table whatever the site's traffic.

// PruneToMaxPerObject keeps each object's newest max revisions and deletes the
// rest, returning how many went. A max of zero or less does nothing.
//
// The ranking is a window function, which both SQLite (3.25+) and PostgreSQL
// have, so one statement covers both backends.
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

// PruneObject trims one object's history to its newest max revisions. The caller
// uses it right after recording a revision, so the cap holds as history is
// written rather than only after a startup pass. A max of zero or less does
// nothing.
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
