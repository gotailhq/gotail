package page

import (
	"context"
	"reflect"
	"slices"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/schema"

	"gotail.org/core/hooks"
	"gotail.org/internal/sectionctx"
	"gotail.org/internal/trash"
)

// What follows does for many pages of one type at once what add, save and DeletePage do for each of them. Pages that need more than a
// few simple writes still go one by one.

const rowsAtOnce = 200 // in one statement, which holds a limited number of values

func basesOf(pages []PageInterface) []*BasePage {
	bases := make([]*BasePage, len(pages))
	for i, p := range pages {
		bases[i] = p.GetBasePage()
	}
	return bases
}

// addMany creates pages below the same page. It has done nothing yet when it is not done.
func (s *Store) addMany(ctx context.Context, pages []PageInterface) (isDone bool, err error) {
	if len(pages) < 2 || s.inRevision {
		return false, nil
	}
	first := pages[0].GetBasePage()
	for _, p := range pages {
		if base := p.GetBasePage(); base.ID != 0 || base.ParentID != first.ParentID || p.ContentType() != pages[0].ContentType() || base.Live && base.PublishedAt == nil {
			return false, nil
		}
	}
	parent, err := s.above(ctx, first.ParentID)
	if err != nil {
		return false, err
	}
	if !fits(pages[0], parent.ContentType) {
		return false, refusePlace(pages[0].ContentType(), parent)
	}
	if err := s.askAll(ctx, parent, pages); err != nil {
		return false, err
	}
	last, err := nextSortOrder(s.db, parent.Path)
	if err != nil {
		return false, err
	}

	now := time.Now()
	var bases []BasePage
	var plans []Schedule
	isAnyLive := false
	for i, p := range pages {
		base := p.GetBasePage()
		base.ParentID, base.Depth, base.ContentType, base.SortOrder = parent.ID, parent.Depth+1, p.ContentType(), last+i
		base.NumChild, base.LatestRevisionID, base.HasUnpublishedChanges = 0, nil, false
		base.Live, base.FirstPublishedAt, base.LastPublishedAt = false, nil, nil
		if at := base.PublishedAt; at != nil {
			base.PublishedAt = new(at.Local()) // see plan
			if base.Live = !isToCome(*at, now); base.Live {
				base.FirstPublishedAt, base.LastPublishedAt, isAnyLive = base.PublishedAt, &now, true
			} else {
				base.PublishedAt = new(at.Truncate(time.Second).Local())
			}
		}
		bases = append(bases, *base)
	}
	if err := s.db.CreateInBatches(&bases, rowsAtOnce).Error; err != nil {
		return false, err
	}
	for i, p := range pages {
		base := p.GetBasePage()
		base.ID, base.CreatedAt, base.UpdatedAt = bases[i].ID, bases[i].CreatedAt, bases[i].UpdatedAt
		if base.PublishedAt != nil && !base.Live {
			plan, err := newSchedule(base.ID, *base.PublishedAt, 0)
			if err != nil {
				return false, err
			}
			plans = append(plans, *plan)
		}
	}
	if m, ok := lookupExtras(pages[0].ContentType()); ok {
		rows := m.rowsOf(pages, true)
		if err := s.db.Table(m.table).Omit(clause.Associations).CreateInBatches(rows.Interface(), rowsAtOnce).Error; err != nil {
			return false, err
		}
		for i, p := range pages {
			m.copyTo(p, rows.Elem().Index(i).Addr().Interface()) // with the defaults of the columns
		}
	}
	if len(plans) > 0 {
		if err := s.db.CreateInBatches(&plans, rowsAtOnce).Error; err != nil {
			return false, err
		}
	}
	if err := countChild(s.db, parent.Path, len(pages)); err != nil {
		return false, err
	}
	if isAnyLive {
		if err := visitorsSee(s.db, nil); err != nil {
			return false, err
		}
	}
	s.tell(ctx, pages, hooks.HookAfterPublish)
	return true, nil
}

// askAll is ask for new pages below parent, and looks whether their addresses are free.
func (s *Store) askAll(ctx context.Context, parent *BasePage, pages []PageInterface) error {
	paths, slugs := make([]string, len(pages)), make([]string, len(pages))
	names := map[string]int{}
	for i, p := range pages {
		if err := s.ask(ctx, p); err != nil {
			return err
		}
		base := p.GetBasePage()
		base.Path = parent.Path.ChildPath(base.Slug)
		paths[i], slugs[i] = string(base.Path), base.Slug
		names[base.Slug]++
	}
	var taken []string // or maybe not: checkPathFree knows
	for i := 0; i < len(paths); i += rowsAtOnce {
		some := func(all []string) []string { return all[i:min(len(all), i+rowsAtOnce)] }
		var there, waiting []string
		if err := s.db.Model(&BasePage{}).Where("path IN ?", some(paths)).Pluck("path", &there).Error; err != nil {
			return err
		}
		if err := s.db.Model(&pageDraft{}).Where("slug IN ?", some(slugs)).Pluck("slug", &waiting).Error; err != nil {
			return err
		}
		for _, path := range there {
			taken = append(taken, Path(path).Slug())
		}
		taken = append(taken, waiting...)
	}
	for _, slug := range append(taken, ownNames...) {
		if names[slug] == 0 {
			continue
		}
		if err := checkPathFree(s.db, parent.Path.ChildPath(slug), 0); err != nil {
			return err
		}
	}
	for slug, n := range names {
		if n > 1 {
			return slugTaken(slug)
		}
	}
	return nil
}

// rowsOf is a pointer to a list with the rows of the pages in the table of their type.
func (m *extrasModel) rowsOf(pages []PageInterface, isNew bool) reflect.Value {
	rows := reflect.New(reflect.SliceOf(m.proto))
	for _, p := range pages {
		rows.Elem().Set(reflect.Append(rows.Elem(), reflect.ValueOf(m.newRow(p, isNew)).Elem()))
	}
	return rows
}

// saveList is save for pages that somebody has in hand, of which some may be new.
func (s *Store) saveList(ctx context.Context, pages []PageInterface) error {
	if s.inRevision {
		for _, p := range pages {
			do := s.save
			if p.GetBasePage().ID == 0 {
				do = s.add
			}
			if err := do(ctx, p); err != nil {
				return err
			}
		}
		return nil
	}
	stored := map[uint]PageInterface{}
	for some := range slices.Chunk(pages, 1000) {
		var ids []uint
		for _, p := range some {
			if p.ContentType() == pages[0].ContentType() && p.GetBasePage().ID != 0 {
				ids = append(ids, p.GetBasePage().ID)
			}
		}
		list := reflect.New(reflect.SliceOf(reflect.TypeOf(pages[0])))
		if err := s.db.Where("id IN ?", ids).Find(list.Interface()).Error; err != nil {
			return err
		}
		for i := range list.Elem().Len() {
			p := list.Elem().Index(i).Interface().(PageInterface)
			stored[p.GetBasePage().ID] = p
		}
	}
	var there, before []PageInterface
	for _, p := range pages {
		var err error
		if base := p.GetBasePage(); base.ID == 0 {
			err = s.add(ctx, p)
		} else if was := stored[base.ID]; was != nil {
			there, before = append(there, p), append(before, was)
		} else {
			err = s.save(ctx, p) // which says that it is gone
		}
		if err != nil {
			return err
		}
	}
	return s.saveChanged(ctx, there, before)
}

// saveMany changes pages that were just read, and saves them.
func (s *Store) saveMany(ctx context.Context, pages []PageInterface, change func(p PageInterface) error) error {
	if s.inRevision {
		for _, p := range pages {
			draft, err := s.GetDraft(ctx, p.GetBasePage().ID)
			if err == nil {
				err = change(draft)
			}
			if err == nil {
				err = s.SavePage(ctx, draft)
			}
			if err != nil {
				return err
			}
		}
		return nil
	}
	before := make([]PageInterface, len(pages))
	for i, p := range pages {
		was := reflect.New(reflect.TypeOf(p).Elem())
		was.Elem().Set(reflect.ValueOf(p).Elem())
		before[i] = was.Interface().(PageInterface)
		if err := change(p); err != nil {
			return err
		}
	}
	return s.saveChanged(ctx, pages, before)
}

// saveChanged is save for pages of which before has the stored state. Those whose own fields or titles have changed are written
// together. Any other has an address, a date, a place or a draft to look after.
func (s *Store) saveChanged(ctx context.Context, pages, before []PageInterface) error {
	var together, was []PageInterface
	for i, p := range pages {
		if err := s.ask(ctx, p); err != nil {
			return err
		}
		base, stored := p.GetBasePage(), before[i].GetBasePage()
		if err := base.checkLive(stored); err != nil {
			return err
		}
		isMoved := base.ParentID != 0 && base.ParentID != stored.ParentID
		if len(pages) == 1 || base.Slug != stored.Slug || isMoved || base.wantsOther(stored) || stored.HasUnpublishedChanges || !hasPlainColumns(s.db, p) {
			if err := s.store(ctx, p); err != nil {
				return err
			}
			continue
		}
		base.takePlace(stored)
		together, was = append(together, p), append(was, before[i])
	}
	return s.writeMany(ctx, together, was)
}

// hasPlainColumns reports whether no own field of p has a default in the database, which an INSERT would write instead of an empty value.
func hasPlainColumns(db *gorm.DB, p PageInterface) bool {
	_, _, fields, err := extrasFields(db, p)
	return err == nil && !slices.ContainsFunc(fields, func(f *schema.Field) bool { return f.HasDefaultValue })
}

func (s *Store) writeMany(ctx context.Context, pages, before []PageInterface) error {
	if len(pages) == 0 {
		return nil
	}
	now := time.Now()
	var own []PageInterface
	var bases []BasePage
	var all, live []uint
	for i, p := range pages {
		was, err := contentOf(ctx, s.db, before[i])
		if err != nil {
			return err
		}
		is, err := contentOf(ctx, s.db, p)
		if err != nil {
			return err
		}
		base := p.GetBasePage()
		all, base.UpdatedAt = append(all, base.ID), now
		if base.Live {
			live, base.LastPublishedAt = append(live, base.ID), &now
		}
		if is.Title != was.Title || !reflect.DeepEqual(is.SEO, was.SEO) {
			bases = append(bases, *base)
		}
		is.Title, is.SEO = was.Title, was.SEO
		if !is.equal(was) {
			own = append(own, p)
		}
	}
	if m, ok := lookupExtras(pages[0].ContentType()); ok && len(own) > 0 {
		rows := m.rowsOf(own, false)
		if err := s.upsert(s.db.Table(m.table), rows.Interface(), "base_id", m.columns(s.db)); err != nil {
			return err
		}
	}
	if len(bases) > 0 {
		columns := []string{"title"}
		for column := range seoColumns(bases[0].SEOFields) {
			columns = append(columns, column)
		}
		if err := s.upsert(s.db, &bases, "id", columns); err != nil {
			return err
		}
	}
	for some := range slices.Chunk(all, 1000) {
		if err := s.db.Model(&BasePage{}).Where("id IN ?", some).UpdateColumn("updated_at", now).Error; err != nil {
			return err
		}
	}
	for some := range slices.Chunk(live, 1000) {
		if err := s.db.Model(&BasePage{}).Where("id IN ?", some).UpdateColumn("last_published_at", now).Error; err != nil {
			return err
		}
	}
	if len(live) > 0 {
		if err := visitorsSee(s.db, nil); err != nil {
			return err
		}
	}
	s.tell(ctx, pages, hooks.HookAfterUpdate)
	return nil
}

// upsert writes some columns of rows that are there.
func (s *Store) upsert(db *gorm.DB, rows any, key string, columns []string) error {
	write := clause.OnConflict{Columns: []clause.Column{{Name: key}}, DoUpdates: clause.AssignmentColumns(columns)}
	return db.Clauses(write).Omit(clause.Associations).CreateInBatches(rows, rowsAtOnce).Error
}

func (m *extrasModel) columns(db *gorm.DB) (names []string) {
	stmt := &gorm.Statement{DB: db}
	if stmt.Parse(reflect.New(m.proto).Interface()) == nil {
		for _, f := range stmt.Schema.Fields {
			if f.DBName != "" && !f.PrimaryKey {
				names = append(names, f.DBName)
			}
		}
	}
	return names
}

// tell runs the signals of pages that were changed together: online for those that visitors see, and AfterSave for the others.
func (s *Store) tell(ctx context.Context, pages []PageInterface, online hooks.HookType) {
	s.siteChanged(ctx)
	ctx = sectionctx.With(s.hookContext(ctx), basesOf(pages))
	for _, p := range pages {
		s.stampURL(ctx, p.GetBasePage())
	}
	for _, p := range pages {
		event := online
		if !p.GetBasePage().Live && online != hooks.HookAfterDelete {
			event = hooks.HookAfterSave
		}
		s.fire(ctx, event, p)
	}
}

// deleteMany puts pages into the trash bin that have none below them. It has done nothing yet when it is not done.
func (s *Store) deleteMany(ctx context.Context, pages []PageInterface) (isDone bool, err error) {
	if len(pages) < 2 || !s.hasTrash {
		return false, nil
	}
	ids := make([]uint, len(pages))
	above := map[Path]int{}
	for i, base := range basesOf(pages) {
		if base.NumChild > 0 || IsRoot(base) {
			return false, nil
		}
		ids[i] = base.ID
		above[parentPathOf(base.Path)]++
	}
	var sites int64
	for some := range slices.Chunk(ids, rowsAtOnce) {
		var n int64
		if err := s.db.Model(&Site{}).Where("root_page_id IN ?", some).Count(&n).Error; err != nil {
			return false, err
		}
		sites += n
	}
	if sites > 0 {
		return false, nil // DeletePage says which one
	}
	parents := map[Path]uint{}
	for path := range above {
		parent, err := s.GetPageByPath(ctx, path)
		if err != nil {
			return false, err
		}
		parents[path] = parent.ID
	}

	entries := make(map[uint]*trash.Entry, len(pages))
	list := make([]*trash.Entry, len(pages))
	for i, base := range basesOf(pages) {
		list[i] = &trash.Entry{Kind: trash.Page, ObjectID: base.ID, Title: base.Title, Type: base.ContentType, ParentID: parents[parentPathOf(base.Path)], Live: base.Live}
		entries[base.ID] = list[i]
	}
	type source struct {
		table, column string
		isKept        bool
	}
	sources := []source{{BasePage{}.TableName(), "id", true}}
	if table := ExtrasTableName(pages[0].ContentType()); table != "" {
		sources = append(sources, source{table, "base_id", true})
	}
	for _, t := range pageTables {
		sources = append(sources, source{t.table, t.page, t.isKept})
	}
	for some := range slices.Chunk(ids, rowsAtOnce) {
		for _, from := range sources {
			if !from.isKept {
				continue
			}
			rows, err := trash.Read(s.db.Table(from.table).Where(from.column+" IN ?", some).Order(from.column))
			if err != nil {
				return false, err
			}
			if isAlone, err := trash.IsAlone(s.db, rows); err != nil || !isAlone {
				return false, err // DeletePage takes along what the project has about each page
			}
			rows.Split(from.column, func(id uint, own trash.Table) { entries[id].Data = append(entries[id].Data, own) })
		}
	}
	if err := trash.PutAll(ctx, s.db, list); err != nil {
		return false, err
	}
	slices.Reverse(sources) // the pages last
	for some := range slices.Chunk(ids, 1000) {
		for _, from := range sources {
			if err := s.db.Table(from.table).Where(from.column+" IN ?", some).Delete(nil).Error; err != nil {
				return false, err
			}
		}
	}
	for path, n := range above {
		if err := countChild(s.db, path, -n); err != nil {
			return false, err
		}
	}
	if err := visitorsSee(s.db, nil); err != nil {
		return false, err
	}
	s.tell(ctx, pages, hooks.HookAfterDelete)
	return true, nil
}
