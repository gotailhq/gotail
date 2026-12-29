package page

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"gotail.org/core/hooks"
	"gotail.org/internal/refusal"
	"gotail.org/internal/sectionctx"
	"gotail.org/internal/stored"
	"gotail.org/internal/trash"
)

// pageTables are the tables with something about a page, besides the own fields of the types.
var pageTables = []struct {
	table, page string // page is the column with the ID of the page
	isKept      bool   // in the trash, or else it is gone with the page
}{
	{"gotail_page_drafts", "page_id", true},
	{"gotail_page_reviews", "page_id", true},
	{"gotail_page_schedules", "page_id", true},
	{"gotail_page_previews", "page_id", false},
	{"gotail_redirects", "page_id", true}, // those that lead there
}

// takeSection takes the rows of the page at path, and of everything below it, into e, and deletes all but the pages themselves.
// Those come first, and among them the one at path.
func takeSection(ctx context.Context, tx *gorm.DB, path Path, e *trash.Entry, hasTrash bool) error {
	pages, err := trash.Read(subtreeWhere(tx.Table(BasePage{}.TableName()), path, true).Order("path"))
	if err != nil {
		return err
	}
	e.Data = []trash.Table{pages}
	section := subtreeWhere(tx.Model(&BasePage{}).Select("id"), path, true)
	take := func(table, column string, isKept bool) error {
		about := tx.Table(table).Where(column+" IN (?)", section).Session(&gorm.Session{})
		var ids []uint
		if isKept && hasTrash {
			if err := about.Distinct(column).Order(column).Pluck(column, &ids).Error; err != nil {
				return err
			}
		}
		for some := range slices.Chunk(ids, trash.Portion) {
			rows, err := trash.Read(tx.Table(table).Where(column+" IN ?", some))
			if err == nil {
				err = e.Add(ctx, tx, rows)
			}
			if err != nil {
				return err
			}
		}
		if err := about.Delete(nil).Error; err != nil {
			return fmt.Errorf("page: deleting from %s: %w", table, err)
		}
		return nil
	}
	for contentType := range AllExtrasModels() {
		if err := take(ExtrasTableName(contentType), "base_id", true); err != nil {
			return err
		}
	}
	for _, t := range pageTables {
		if err := take(t.table, t.page, t.isKept); err != nil {
			return err
		}
	}
	return nil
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

// RestorePage brings a page and everything below it back from the trash bin, under the old IDs.
// trashed is the ID of the entry there. The page goes to where it was, or below another page
// when under is not nil. What was online is online again, or a draft if goesLive is false.
func (s *Store) RestorePage(ctx context.Context, trashed uint, under *BasePage, goesLive bool) (*Restored, error) {
	var ids []uint
	back := &Restored{}
	err := s.change(ctx, func(tx *gorm.DB) error {
		e, err := trash.Take(tx, trashed)
		if err != nil {
			return err
		}
		if e.Kind != trash.Page {
			return gorm.ErrRecordNotFound
		}
		above, err := restoreBelow(tx, e, under)
		if err != nil {
			return err
		}
		if goesLive {
			// A page that goes online for the first time has the same date twice, which tells a signal so. The last one is what visitors
			// may see, so it stays as it is but for the smallest step that a database knows.
			e.Data[0].Change(func(row map[string]stored.Value) {
				if last := row["last_published_at"]; last.Equal(row["first_published_at"]) {
					row["last_published_at"] = last.WithTime(func(t time.Time) time.Time { return t.Add(time.Microsecond) })
				}
			})
		}
		pages := e.Data[0]
		was := pages.Text(0, "path")
		path, err := freePath(tx, above.Path, Path(was).Slug(), e.ObjectID)
		if err != nil {
			return err
		}
		for i := range pages.Rows {
			ids = append(ids, pages.ID(i, "id"))
			at := path + Path(strings.TrimPrefix(pages.Text(i, "path"), was))
			if err := errors.Join(pages.Set(i, "path", string(at)), pages.Set(i, "depth", at.Depth())); err != nil {
				return err
			}
		}
		if above.ID != e.ParentID {
			last, err := nextSortOrder(tx, above.Path)
			if err := errors.Join(err, pages.Set(0, "sort_order", last)); err != nil {
				return err
			}
		}
		if err := writeSection(tx, e); err != nil {
			return err
		}
		// What was planned for a time that is over would go online at once.
		section := subtreeWhere(tx.Model(&BasePage{}).Select("id"), path, true)
		if err := tx.Clauses(clause.Returning{}).Where("page_id IN (?) AND at <= ?", section, time.Now().UTC()).Delete(&back.Missed).Error; err != nil {
			return err
		}
		back.Missed = slices.DeleteFunc(back.Missed, func(missed Schedule) bool { return missed.Failure != "" })
		if back.IsRenamed = path.Slug() != Path(was).Slug(); back.IsRenamed {
			if err := tx.Model(&BasePage{}).Where("id = ?", e.ObjectID).UpdateColumn("slug", path.Slug()).Error; err != nil {
				return err
			}
		}
		if back.DraftSlug, err = freeDraftSlug(tx, e.ObjectID, above.Path, Path(was).Slug(), path.Slug()); err != nil {
			return err
		}
		restored := func() *gorm.DB { return subtreeWhere(tx.Model(&BasePage{}), path, true) }
		if !goesLive {
			if err := restored().Where("live = ?", true).Pluck("id", &back.Drafts).Error; err != nil {
				return err
			}
			var changed []BasePage
			if err := restored().Where("live = ? AND has_unpublished_changes = ?", true, true).Find(&changed).Error; err != nil {
				return err
			}
			for i := range changed {
				if err := s.takeOffline(ctx, tx, &changed[i]); err != nil {
					return err
				}
			}
			if err := restored().UpdateColumns(map[string]any{"live": false, "has_unpublished_changes": false}).Error; err != nil {
				return err
			}
		}
		if err := countChild(tx, above.Path, 1); err != nil {
			return err
		}
		return s.callAlso(ctx, tx, back.Drafts...)
	})
	if err != nil {
		return nil, err
	}

	s.siteChanged(ctx)
	if back.Page, err = s.GetPage(ctx, ids[0]); err != nil {
		return nil, err
	}
	for some := range slices.Chunk(ids, trash.Portion) {
		if err := s.reportRestored(ctx, some); err != nil {
			return nil, err
		}
	}
	return back, nil
}

// reportRestored lets the signals know of some pages that came back.
func (s *Store) reportRestored(ctx context.Context, ids []uint) error {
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
	full, err := MaterializePages(ctx, s.db.WithContext(ctx), ordered)
	if err != nil {
		return err
	}
	ctx = sectionctx.With(s.hookContext(ctx), full)
	for _, p := range full {
		event := hooks.HookAfterSave
		if p.GetBasePage().Live {
			event = hooks.HookAfterPublish
		}
		hooks.Fire(ctx, event, p)
	}
	return nil
}

// restoreBelow returns the page that e goes below: the one from before, or under.
func restoreBelow(tx *gorm.DB, e *trash.Entry, under *BasePage) (*BasePage, error) {
	parent := e.ParentID
	if under != nil {
		parent = under.ID
	}
	above, err := readPage(tx, parent)
	if errors.Is(err, ErrNotFound) {
		var trashed []string
		if err := tx.Model(&trash.Entry{}).Where("kind = ? AND object_id = ?", trash.Page, parent).Limit(1).Pluck("title", &trashed).Error; err != nil {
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
	child, err := NewPageInstance(e.Type)
	if err != nil {
		child = &OrphanPage{BasePage{ContentType: e.Type}}
	}
	if !fits(child, above.ContentType) {
		return nil, refusePlace(e.Type, above)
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

func writeSection(tx *gorm.DB, e *trash.Entry) error {
	own := map[string]any{} // the models of the types, by table
	for contentType, model := range AllExtrasModels() {
		own[ExtrasTableName(contentType)] = model
	}
	var left []trash.Table // rows of the types, which the project may let refer to each other
	write := func(rows []trash.Table) error {
		for _, t := range rows {
			var err error
			if own[t.Name] != nil {
				if t.Try(tx, own[t.Name]) != nil {
					left = append(left, t)
				}
			} else if t.Name == "gotail_redirects" { // another one may have the address by now
				err = t.WriteFree(tx)
			} else {
				err = t.Write(tx, nil, "page")
			}
			if err != nil {
				return err
			}
		}
		return nil
	}
	if err := write(e.Data); err != nil {
		return err
	}
	if err := e.TakeRest(tx, write); err != nil {
		return err
	}
	for _, t := range left { // or a thousand pages that lack the same thing would be tried one by one
		if _, err := t.Prepare(tx, left...); err != nil {
			return err
		}
	}
	for _, t := range trash.WriteAll(tx, left, func(table string) any { return own[table] }) {
		err := t.Write(tx, own[t.Name], "page")
		var refused *trash.Refused
		if errors.As(err, &refused) && t.ID(refused.Row, "base_id") != e.ObjectID {
			return belowRefused(e.Data[0], t.ID(refused.Row, "base_id"), refused)
		}
		if err != nil {
			return err
		}
	}
	e.WriteBelongings(tx)
	return nil
}

// belowRefused names the page below the restored one that cannot come back, or an editor would have to try them all.
func belowRefused(pages trash.Table, id uint, refused *trash.Refused) error {
	for i := range pages.Rows {
		if pages.ID(i, "id") == id {
			return refusal.Taken("", "“%s” is in this section and cannot come back: %s", pages.Text(i, "title"), refused.Err)
		}
	}
	return refused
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
