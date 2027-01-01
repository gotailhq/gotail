package page

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"gotail.org/core/hooks"
	"gotail.org/core/versioning"
	"gotail.org/internal/refusal"
	"gotail.org/internal/sectionctx"
	"gotail.org/internal/trash"
)

// A page in the trash bin stays in its tables, with everything about it and with the pages that went with it. All of them have a
// DeletedAt, so GORM leaves them out, and a path that no address leads to: ~12, and ~12.prices below that. ParentID says where the page
// was. The entry in gotail_trash is what the admin lists.

func asidePath(id uint) Path { return Path(fmt.Sprint("~", id)) }

// pageTables are the tables with something about a page, besides the own fields of the types.
var pageTables = []string{"gotail_page_drafts", "gotail_page_reviews", "gotail_page_schedules", "gotail_page_previews", "gotail_redirects"}

// notDeleted leaves out what is about pages in the trash bin.
func notDeleted(q *gorm.DB) *gorm.DB {
	trashed := q.Session(&gorm.Session{NewDB: true}).Unscoped().Model(&BasePage{}).Select("id").Where("deleted_at IS NOT NULL")
	return q.Where("page_id NOT IN (?)", trashed)
}

// relocate moves a page and everything below it into the trash bin or back. deletedAt is nil for pages that are not there any more.
func relocate(tx *gorm.DB, from, to Path, deletedAt any) error {
	return subtreeWhere(rowsOfPages(tx).Unscoped(), from, true).UpdateColumns(map[string]any{
		"path":       gorm.Expr("? || substr(path, ?)", to, len(from)+1),
		"depth":      gorm.Expr("depth + ?", to.Depth()-from.Depth()),
		"deleted_at": deletedAt,
	}).Error
}

// deleteForGood deletes pages with everything about them. The pages below them have to be among them.
func deleteForGood(ctx context.Context, tx *gorm.DB, pages []BasePage) error {
	remove := func(table, column string, ids []uint) error {
		if err := tx.Table(table).Where(column+" IN ?", ids).Delete(nil).Error; err != nil {
			return fmt.Errorf("page: deleting from %s: %w", table, err)
		}
		return nil
	}
	for some := range slices.Chunk(pages, 1000) { // a statement holds a limited number of values
		var ids []uint
		ofType := map[string][]uint{}
		for _, p := range some {
			ids, ofType[p.ContentType] = append(ids, p.ID), append(ofType[p.ContentType], p.ID)
		}
		for contentType, ids := range ofType {
			if err := versioning.NewStore(tx).Forget(ctx, contentType, ids...); err != nil {
				return err
			}
			if err := tx.Table("gotail_content_index").Where("content_type = ? AND object_id IN ?", contentType, ids).Delete(nil).Error; err != nil {
				return fmt.Errorf("page: deleting from the search index: %w", err)
			}
			if own := ExtrasTableName(contentType); own != "" {
				if err := remove(own, "base_id", ids); err != nil {
					return err
				}
			}
		}
		for _, table := range pageTables {
			if err := remove(table, "page_id", ids); err != nil {
				return err
			}
		}
		if err := remove(BasePage{}.TableName(), "id", ids); err != nil {
			return err
		}
	}
	return nil
}

// sectionOf returns the IDs and the types of the page at path and of everything below it, the page first.
func sectionOf(tx *gorm.DB, path Path) (pages []BasePage, err error) {
	return pages, subtreeWhere(tx.Unscoped().Select("id", "content_type"), path, true).Order("path").Find(&pages).Error
}

// sectionsOf is sectionOf for some entries of the trash bin. Most pages have none below them, and are read together.
func sectionsOf(tx *gorm.DB, entries []trash.Entry) (pages []BasePage, err error) {
	var alone []Path
	for _, e := range entries {
		if e.Below == 0 {
			alone = append(alone, asidePath(e.ObjectID))
			continue
		}
		section, err := sectionOf(tx, asidePath(e.ObjectID))
		if err != nil {
			return nil, err
		}
		pages = append(pages, section...)
	}
	var single []BasePage
	err = tx.Unscoped().Select("id", "content_type").Where("path IN ?", alone).Find(&single).Error
	return append(pages, single...), err
}

// DeleteTrashed deletes the pages of some entries of the trash bin for good, with everything that went with them. It returns how many of the
// entries were still there. GoTail calls it, applications never do.
func (s *Store) DeleteTrashed(ctx context.Context, trashed []uint) (n int64, err error) {
	var taken []trash.Entry
	err = s.change(ctx, func(tx *gorm.DB) (err error) {
		if taken, err = trash.Take(tx, trashed...); err != nil {
			return err
		}
		pages, err := sectionsOf(tx, taken)
		if err != nil {
			return err
		}
		return deleteForGood(ctx, tx, pages)
	})
	if err != nil {
		return 0, err
	}
	return int64(len(taken)), nil
}

// leaveTrash takes a page off the list of the trash bin. One that went there with its section leaves that.
func leaveTrash(tx *gorm.DB, p *BasePage) error {
	top, _, isBelow := strings.Cut(string(p.Path), ".")
	id, err := strconv.ParseUint(strings.TrimPrefix(top, "~"), 10, 64)
	if err != nil {
		return fmt.Errorf("page: the page %d is in the trash bin at %s: %w", p.ID, p.Path, err)
	}
	entries := tx.Model(&trash.Entry{}).Where("kind = ? AND object_id = ?", trash.Page, id)
	if !isBelow {
		return entries.Delete(&trash.Entry{}).Error
	}
	section, err := sectionOf(tx, p.Path)
	if err != nil {
		return err
	}
	return errors.Join(entries.UpdateColumn("below", gorm.Expr("below - ?", len(section))).Error, countChild(tx.Unscoped(), parentPathOf(p.Path), -1))
}

// Restored is what has become of a page that came back from the trash bin.
type Restored struct {
	Page *BasePage
	// IsRenamed is set when its slug is another one, because the old address is taken.
	IsRenamed bool
	// DraftSlug is set when its draft was going to give it a slug that is taken by now, and has this one instead.
	DraftSlug string
	// Drafts are the pages that were online and are not any more.
	Drafts []uint
	// Missed are the schedules whose time came in the trash bin. They are gone.
	Missed []Schedule
}

var errPlaceGone = refusal.On("parent", "The page above it was deleted as well. Restore its section first if that is still in the trash bin, or choose a new place.")

// RestorePage brings a page and everything that went with it back from the trash bin.
// trashed is the ID of the entry there. The page goes to where it was, or below another page
// when under is not nil. What was online is online again, or a draft if goesLive is false.
func (s *Store) RestorePage(ctx context.Context, trashed uint, under *BasePage, goesLive bool) (back *Restored, err error) {
	var ids []uint
	err = s.change(ctx, func(tx *gorm.DB) error {
		e, err := trash.Find(tx, trashed)
		if err != nil {
			return err
		}
		if e.Kind != trash.Page {
			return gorm.ErrRecordNotFound
		}
		back, ids, err = s.restore(ctx, tx, e.ObjectID, under, goesLive)
		return err
	})
	if err != nil {
		return nil, err
	}
	s.siteChanged(ctx)
	if back.Page, err = s.GetPage(ctx, ids[0]); err != nil {
		return nil, err
	}
	return back, s.reportRestored(ctx, ids)
}

// restore is RestorePage inside the transaction, for the page id. ids are all that came back, the page itself first.
func (s *Store) restore(ctx context.Context, tx *gorm.DB, id uint, under *BasePage, goesLive bool) (back *Restored, ids []uint, err error) {
	back = &Restored{}
	var top BasePage
	if err := tx.Unscoped().Where("id = ? AND deleted_at IS NOT NULL", id).Take(&top).Error; err != nil {
		return nil, nil, err
	}
	above, err := restoreBelow(tx, &top, under)
	if err != nil {
		return nil, nil, err
	}
	path, err := freePath(tx, above.Path, top.Slug, id)
	if err != nil {
		return nil, nil, err
	}
	if err := errors.Join(leaveTrash(tx, &top), relocate(tx, top.Path, path, nil), countChild(tx, above.Path, 1)); err != nil {
		return nil, nil, err
	}
	changes := map[string]any{}
	if above.ID != top.ParentID {
		if changes["sort_order"], err = nextSortOrder(tx, above.Path); err != nil {
			return nil, nil, err
		}
		changes["parent_id"] = above.ID
	}
	if back.IsRenamed = path.Slug() != top.Slug; back.IsRenamed {
		changes["slug"] = path.Slug()
	}
	if len(changes) > 0 {
		if err := rowsOfPages(tx).Where("id = ?", id).UpdateColumns(changes).Error; err != nil {
			return nil, nil, err
		}
	}
	restored := func() *gorm.DB { return subtreeWhere(rowsOfPages(tx), path, true) }
	if err := restored().Order("path").Pluck("id", &ids).Error; err != nil {
		return nil, nil, err
	}
	// What was planned for a time that is over would go online at once.
	over := tx.Clauses(clause.Returning{}).Where("page_id IN (?) AND at <= ?", restored().Select("id"), time.Now().UTC())
	if err := over.Delete(&back.Missed).Error; err != nil {
		return nil, nil, err
	}
	back.Missed = slices.DeleteFunc(back.Missed, func(missed Schedule) bool { return missed.Failure != "" })
	if back.DraftSlug, err = freeDraftSlug(tx, id, above.Path, top.Slug, path.Slug()); err != nil {
		return nil, nil, err
	}
	if !goesLive {
		if err := restored().Where("live = ?", true).Pluck("id", &back.Drafts).Error; err != nil {
			return nil, nil, err
		}
		var changed []BasePage
		if err := restored().Where("live = ? AND has_unpublished_changes = ?", true, true).Find(&changed).Error; err != nil {
			return nil, nil, err
		}
		for i := range changed {
			if err := s.takeOffline(ctx, tx, &changed[i]); err != nil {
				return nil, nil, err
			}
		}
		if err := restored().UpdateColumns(map[string]any{"live": false, "has_unpublished_changes": false}).Error; err != nil {
			return nil, nil, err
		}
	}
	if err := fillDates(tx, restored); err != nil {
		return nil, nil, err
	}
	return back, ids, visitorsSee(tx, s.callAlso(ctx, tx, back.Drafts...))
}

// reportRestored lets the signals know of the pages that came back. A section may have thousands, and never are all of them in memory
// with everything that they have.
func (s *Store) reportRestored(ctx context.Context, all []uint) error {
	for ids := range slices.Chunk(all, 200) {
		bases, err := s.GetPages(ctx, ids)
		if err != nil {
			return err
		}
		ordered := make([]BasePage, 0, len(ids))
		for _, id := range ids {
			if p, ok := bases[id]; ok {
				ordered = append(ordered, p)
			}
		}
		isWhole := func(p PageInterface) bool { // or nobody listens to more than its title
			return hooks.Wants(hooks.HookAfterSave, p) || hooks.Wants(hooks.HookAfterPublish, p)
		}
		full, err := materialize(ctx, s.db.WithContext(ctx), ordered, isWhole)
		if err != nil {
			return err
		}
		heard := sectionctx.Back(sectionctx.With(s.hookContext(ctx), basesOf(full)))
		for _, p := range full {
			base, event := p.GetBasePage(), hooks.HookAfterSave
			if base.Live {
				event = hooks.HookAfterPublish
				// A page that goes online for the first time has the same date twice, which tells a signal so. This one has been there before.
				if last := base.LastPublishedAt; last != nil && base.FirstPublishedAt != nil && last.Equal(*base.FirstPublishedAt) {
					base.LastPublishedAt = new(last.Add(time.Microsecond))
				}
			}
			s.fire(heard, event, p)
		}
	}
	return nil
}

// restoreBelow returns the page that p goes below: the one from before, or under.
func restoreBelow(tx *gorm.DB, p, under *BasePage) (*BasePage, error) {
	parent := p.ParentID
	if under != nil {
		parent = under.ID
	}
	above, err := readPage(tx, parent)
	if errors.Is(err, ErrNotFound) {
		var trashed []string
		if err := tx.Unscoped().Model(&BasePage{}).Where("id = ?", parent).Pluck("title", &trashed).Error; err != nil {
			return nil, err
		}
		if len(trashed) > 0 {
			return nil, refusal.On("parent", "The page above it, “%s”, is in the trash bin as well. Restore that first, or choose a new place.", trashed[0])
		}
		return nil, errPlaceGone
	}
	if err != nil || under == nil {
		return above, err
	}
	child, err := NewPageInstance(p.ContentType)
	if err != nil {
		child = &OrphanPage{BasePage{ContentType: p.ContentType}}
	}
	if !fits(child, above.ContentType) {
		return nil, refusePlace(p.ContentType, above)
	}
	return above, nil
}

// freePath returns the path of slug below parent for the page id, or of "slug-2" and so on when
// that is taken.
func freePath(tx *gorm.DB, parent Path, slug string, id uint) (Path, error) {
	path := parent.ChildPath(slug)
	for n := 2; ; n++ {
		err := checkPathFree(tx, path, id)
		if !errors.Is(err, ErrSlugTaken) {
			return path, err
		}
		end := fmt.Sprint("-", n)
		path = parent.ChildPath(slug[:min(len(slug), maxSlugLength-len(end))] + end)
	}
}

// freeDraftSlug lets the draft of a restored page follow it from one slug to another. A draft
// with a slug of its own gets the next free one if another page has that by now, and only this
// one is returned.
func freeDraftSlug(tx *gorm.DB, id uint, parent Path, from, to string) (freed string, err error) {
	var draft pageDraft
	if err := tx.Where("page_id = ?", id).Limit(1).Find(&draft).Error; err != nil || draft.PageID == 0 || draft.Slug == to {
		return "", err
	}
	if draft.Slug != from {
		path, err := freePath(tx, parent, draft.Slug, id)
		if err != nil || path.Slug() == draft.Slug {
			return "", err
		}
		to, freed = path.Slug(), path.Slug()
	}
	var c pageContent
	if err := json.Unmarshal([]byte(draft.Data), &c); err != nil {
		return "", err
	}
	c.Slug = to
	data, err := json.Marshal(c)
	if err != nil {
		return "", err
	}
	return freed, tx.Model(&draft).UpdateColumns(map[string]any{"slug": to, "data": string(data)}).Error
}
