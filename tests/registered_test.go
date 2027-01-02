package tests

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"html/template"
	"image"
	"image/png"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"gotail.org"
	"gotail.org/core/hooks"
	"gotail.org/core/media"
	"gotail.org/core/page"
	"gotail.org/core/search"
	"gotail.org/core/setting"
	"gotail.org/core/snippet"
	"gotail.org/internal/testutil"
)

// ware is a snippet, and the project has its own code for it as well.
type ware struct {
	ID        uint
	Name      string   `json:"name"`
	Tags      []string `json:"tags" gorm:"serializer:json"`
	Stock     int      `json:"stock"`
	IsSold    bool     `json:"is_sold" gorm:"default:true"`
	Code      *string  `json:"code" gorm:"uniqueIndex"`
	ShelfID   *uint    `json:"shelf_id"`
	UpdatedAt time.Time
	DeletedAt gorm.DeletedAt
	Parts     []warePart `json:"-" gorm:"foreignKey:WareID"`
}

type warePart struct{ ID, WareID uint }

type wareShelf struct {
	ID    uint
	Name  string
	Wares []ware `gorm:"foreignKey:ShelfID"`
}

func (ware) TableName() string   { return "wares" }
func (ware) DisplayName() string { return "Wares" }

type openTimes struct {
	ID       uint
	Weekdays string `json:"weekdays"`
}

func (openTimes) TableName() string   { return "open_times" }
func (openTimes) DisplayName() string { return "Opening hours" }

func shop(t *testing.T, cfg gotail.Config) *project {
	t.Helper()
	return shopWith(t, cfg, func(*gorm.DB) {})
}

func shopWith(t *testing.T, cfg gotail.Config, prepare func(db *gorm.DB)) *project {
	t.Helper()
	snippet.ResetSnippets()
	setting.ResetSettings()
	t.Cleanup(func() { snippet.ResetSnippets(); setting.ResetSettings(); hooks.Reset() })
	snippet.RegisterSnippet(&ware{})
	setting.RegisterSetting(&openTimes{})
	t.Chdir(t.TempDir())
	cfg.DB, cfg.SecretKey = testutil.NewTestDB(t), testutil.SecretKey
	prepare(cfg.DB)
	p := startProject(t, cfg, map[string]string{"gallery.html": `{{.Title}}`}, &gallery{})
	if err := p.DB().AutoMigrate(&warePart{}, &note{}, &wareShelf{}); err != nil {
		t.Fatal(err)
	}
	return p
}

// Whoever saves a snippet or a setting, the signals come, and the search knows it.
func TestSnippetsAndSettingsWithGORM(t *testing.T) {
	p := shop(t, gotail.Config{})
	db := p.DB()
	var heard []string
	hooks.BeforeSave(func(_ context.Context, w *ware) error {
		if w.Name == "" {
			return errors.New("a ware needs a name")
		}
		w.Name = strings.TrimSpace(w.Name)
		if w.Stock < 0 {
			w.Stock, w.Tags = 0, []string{"gone"}
		}
		return nil
	})
	hooks.AfterSave(func(_ context.Context, w *ware) error {
		heard = append(heard, fmt.Sprintf("saved %s %d %s", w.Name, w.Stock, strings.Join(w.Tags, ",")))
		return nil
	})
	hooks.AfterDelete(func(_ context.Context, w *ware) error {
		if heard = append(heard, "deleted "+w.Name); time.Since(w.DeletedAt.Time) > time.Minute {
			t.Errorf("%s was deleted at %v", w.Name, w.DeletedAt)
		}
		return nil
	})
	hooks.AfterSave(func(_ context.Context, o *openTimes) error { heard = append(heard, "open "+o.Weekdays); return nil })
	finds := func(word string) (n int) {
		t.Helper()
		found, err := searchOf(p).Search(t.Context(), word, search.SearchOptions{})
		if err != nil {
			t.Fatal(err)
		}
		return len(found)
	}
	check := func(what string, err error, want ...string) {
		t.Helper()
		if err != nil {
			t.Errorf("%s: %v", what, err)
		}
		if !slices.Equal(heard, want) {
			t.Errorf("%s: the signals said %q, want %q", what, heard, want)
		}
		heard = nil
	}
	stored := func(id uint) (w ware) {
		t.Helper()
		if err := db.Unscoped().First(&w, id).Error; err != nil {
			t.Fatal(err)
		}
		return w
	}

	rope := ware{Name: " Rope ", Stock: 3}
	check("Create", db.Create(&rope).Error, "saved Rope 3 ")
	if rope.Name != "Rope" || stored(rope.ID).Name != "Rope" || finds("rope") != 1 {
		t.Errorf("in hand %q, stored %q, and the search finds %d", rope.Name, stored(rope.ID).Name, finds("rope"))
	}
	list := []*ware{{Name: "Anchor", Stock: 1}, {Name: "Buoy", Stock: -1}}
	check("Create with a list", db.Create(list).Error, "saved Anchor 1 ", "saved Buoy 0 gone")
	anchor, buoy := list[0].ID, list[1].ID
	check("Create with a map", db.Model(&ware{}).Create(map[string]any{"Name": " Chart", "stock": -5}).Error, "saved Chart 0 gone")
	if finds("chart") != 1 {
		t.Errorf("the search finds %d charts", finds("chart"))
	}
	var refused *hooks.Refusal
	if err := db.Create(&ware{}).Error; err == nil || !errors.As(err, &refused) || err.Error() != "a ware needs a name" {
		t.Errorf("a ware without a name: %v", err)
	}
	check("refused", nil)

	rope.Name, rope.Stock = "Long rope", -2
	check("Save", db.Save(&rope).Error, "saved Long rope 0 gone")
	if finds("long") != 1 {
		t.Errorf("the search finds %d", finds("long"))
	}
	check("Update", db.Model(&rope).Update("name", " Short rope ").Error, "saved Short rope 0 gone")
	if rope.Name != "Short rope" || stored(rope.ID).Name != "Short rope" || finds("long") != 0 || finds("short") != 1 {
		t.Errorf("in hand %q, stored %q", rope.Name, stored(rope.ID).Name)
	}
	check("Updates", db.Model(&ware{ID: anchor}).Updates(ware{Stock: 7}).Error, "saved Anchor 7 ")
	check("what the database calculates", db.Model(&ware{}).Where("stock > ?", 5).Update("stock", gorm.Expr("stock - ?", 2)).Error, "saved Anchor 5 ")
	done := db.Model(&ware{}).Where("id IN ?", []uint{anchor, buoy}).Updates(map[string]any{"name": " Thing", "stock": -1})
	check("Updates with a condition", done.Error, "saved Thing 0 gone", "saved Thing 0 gone")
	if got := stored(buoy); done.RowsAffected != 2 || got.Name != "Thing" || got.Stock != 0 || finds("thing") != 2 || finds("anchor") != 0 {
		t.Errorf("%d rows, stored is %+v, and the search finds %d things", done.RowsAffected, got, finds("thing"))
	}
	if err := db.Model(&ware{}).Where("id = ?", buoy).Update("name", "").Error; err == nil || stored(buoy).Name != "Thing" {
		t.Errorf("a name was taken away: %v, %q", err, stored(buoy).Name)
	}
	check("refused", nil)
	check("nothing to change", db.Model(&ware{}).Where("stock > 1000").Update("name", "None").Error)
	check("Save with an ID that is not there", db.Save(&ware{ID: 70, Name: "Oar"}).Error, "saved Oar 0 ")
	check("without signals", errors.Join(db.Model(&ware{ID: 70}).UpdateColumn("name", "Oars").Error,
		db.Session(&gorm.Session{SkipHooks: true}).Create(&ware{Name: "Net"}).Error))
	if finds("oars") != 1 || finds("net") != 1 {
		t.Errorf("the search finds %d oars and %d nets", finds("oars"), finds("net"))
	}
	var back []ware
	err := db.Model(&back).Clauses(clause.Returning{}).Where("id = ?", 70).Update("stock", 9).Error
	check("RETURNING", err, "saved Oars 9 ")
	if len(back) != 1 || back[0].Name != "Oars" {
		t.Errorf("it returns %+v", back)
	}
	type view struct {
		ID   uint
		Name string
	}
	check("another struct", db.Table("wares").Model(&view{}).Create(&view{Name: " Hook"}).Error, "saved Hook 0 ")

	check("without signals, and with a condition", db.Model(&ware{}).Where("name = ?", "Hook").UpdateColumn("name", "Crook").Error)
	check("without a model", errors.Join(db.Create(&ware{Name: "Lamp", Stock: 1}).Error,
		db.Table("wares").Where("name = ?", "Lamp").Updates(map[string]any{"name": " Lantern"}).Error), "saved Lamp 1 ", "saved Lantern 1 ")
	if finds("crook") != 1 || finds("hook") != 0 || finds("lantern") != 1 || finds("lamp") != 0 {
		t.Errorf("the search finds %d crooks, %d hooks, %d lanterns and %d lamps", finds("crook"), finds("hook"), finds("lantern"), finds("lamp"))
	}

	check("Delete", db.Delete(&rope).Error, "deleted Short rope")
	check("Delete with a condition", db.Where("name = ?", "Thing").Delete(&ware{}).Error, "deleted Thing", "deleted Thing")
	if finds("short") != 0 || finds("thing") != 0 {
		t.Errorf("the search still finds %d ropes and %d things", finds("short"), finds("thing"))
	}
	check("back again", db.Unscoped().Model(&rope).Update("deleted_at", nil).Error, "saved Short rope 0 gone")
	if finds("short") != 1 {
		t.Error("the search does not find what has come back")
	}
	check("a setting", db.Save(&openTimes{ID: 1, Weekdays: "Nine to five"}).Error, "open Nine to five")
	if finds("nine") != 1 {
		t.Error("the search does not find the setting")
	}

	fails := errors.New("changed my mind")
	err = db.Transaction(func(tx *gorm.DB) error {
		return errors.Join(tx.Create(&ware{Name: "Never"}).Error, tx.Model(&rope).Update("name", "Never").Error, tx.Delete(&ware{}, 70).Error, fails)
	})
	if err == nil || finds("never") != 0 || finds("oars") != 1 {
		t.Errorf("%v, and the search finds %d of what was never stored", err, finds("never"))
	}
	check("rolled back", nil)
	rope = stored(rope.ID)
	check("in a transaction", db.Transaction(func(tx *gorm.DB) error {
		err := errors.Join(tx.Create(&ware{Name: "Map"}).Error, tx.Model(&rope).Update("name", "Cord").Error, tx.Delete(&ware{}, 70).Error)
		if len(heard) > 0 {
			t.Errorf("before the transaction is over, the signals said %q", heard)
		}
		rope.Name = "Changed in hand"
		return err
	}), "saved Map 0 ", "saved Cord 0 gone", "deleted Oars")
	if finds("map") != 1 || finds("cord") != 1 || finds("oars") != 0 {
		t.Errorf("the search finds %d maps, %d cords and %d oars", finds("map"), finds("cord"), finds("oars"))
	}
}

// BeforeSave comes before the statement needs a connection, so a signal can save something itself.
func TestTheSignalOfASnippetSavesSomething(t *testing.T) {
	p := shop(t, gotail.Config{})
	db := p.DB()
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	pool.SetMaxOpenConns(1)
	hooks.BeforeSave(func(_ context.Context, w *ware) error { return db.Create(&note{Text: "before " + w.Name}).Error })
	hooks.AfterSave(func(_ context.Context, w *ware) error {
		return errors.Join(db.Create(&note{Text: "after " + w.Name}).Error, db.Model(w).Update("stock", w.Stock+1).Error)
	})
	rope := ware{Name: "Rope"}
	start := time.Now()
	if err := errors.Join(db.Create(&rope).Error, db.Model(&ware{}).Where("id = ?", rope.ID).Update("name", "Cord").Error); err != nil {
		t.Fatal(err)
	}
	if took := time.Since(start); took > 4*time.Second {
		t.Errorf("something has waited: %s", took)
	}
	var said []string
	if err := errors.Join(db.Model(&note{}).Order("id").Pluck("text", &said).Error, db.First(&rope, rope.ID).Error); err != nil {
		t.Fatal(err)
	}
	// What the signal saves itself is asked as well, and its own AfterSave does not come again.
	if want := []string{"before Rope", "after Rope", "before Rope", "before Cord", "after Cord", "before Cord"}; !slices.Equal(said, want) || rope.Stock != 2 {
		t.Errorf("the signals said %q, want %q, and the stock is %d", said, want, rope.Stock)
	}
}

// BeforeSave makes the code of a ware from its name, and another one has that already.
func TestAnUpdateThatTheDatabaseRefusesStoresNothing(t *testing.T) {
	db := shop(t, gotail.Config{}).DB()
	hooks.BeforeSave(func(_ context.Context, w *ware) error { w.Code = new(strings.ToLower(w.Name)); return nil })
	testutil.Stored(t, db, ware{Name: "Tea"})
	rum := testutil.Stored(t, db, ware{Name: "Rum"})
	if err := db.Model(&ware{}).Where("id = ?", rum.ID).Update("name", "Tea").Error; err == nil {
		t.Error("two wares have the same code")
	}
	var stored ware
	if ok(t, db.First(&stored, rum.ID).Error); stored.Name != "Rum" || *stored.Code != "rum" {
		t.Errorf("stored is %s with the code %s", stored.Name, *stored.Code)
	}
}

// The library does what has to do with files, and GORM the rest. Each change calls its signals once.
func TestSignalsOfFilesThatCodeChanges(t *testing.T) {
	p := shop(t, gotail.Config{})
	db := p.DB()
	var heard []string
	hooks.BeforeSave(func(_ context.Context, d *media.Document) error {
		d.Title = strings.TrimSpace(d.Title)
		heard = append(heard, "asked "+d.Title)
		return nil
	})
	hooks.AfterSave(func(_ context.Context, d *media.Document) error { heard = append(heard, "saved "+d.Title); return nil })
	hooks.AfterDelete(func(_ context.Context, d *media.Document) error {
		heard = append(heard, "deleted "+d.Title)
		return nil
	})
	check := func(what string, err error, word string, want ...string) {
		t.Helper()
		found, failed := searchOf(p).Search(t.Context(), word, search.SearchOptions{})
		if err = errors.Join(err, failed); err != nil || !slices.Equal(heard, want) || (len(found) == 1) != (len(want) > 0 && !strings.HasPrefix(want[0], "deleted")) {
			t.Errorf("%s: the signals said %q, want %q, and the search finds %d, %v", what, heard, want, len(found), err)
		}
		heard = nil
	}
	menu := media.Document{Title: " Menu", DownloadFilename: "menu.txt", Upload: strings.NewReader("Fish")}
	check("Create", db.Create(&menu).Error, "menu", "asked Menu", "saved Menu")
	check("Update", db.Model(&menu).Update("title", " Card").Error, "card", "asked Card", "saved Card")
	menu.Title = "List"
	check("Save", db.Save(&menu).Error, "list", "asked List", "saved List")
	menu.Title, menu.Upload = "Soups", strings.NewReader("Soup")
	check("another file", db.Save(&menu).Error, "soups", "asked Soups", "saved Soups")
	check("in a transaction", db.Transaction(func(tx *gorm.DB) error {
		return tx.Model(&media.Document{}).Where("title = ?", "Soups").Update("title", "Stews").Error
	}), "stews", "asked Stews", "saved Stews")
	check("Delete", db.Delete(&menu).Error, "stews", "deleted Stews")
	check("back again", db.Unscoped().Model(&menu).Update("deleted_at", nil).Error, "stews", "saved Stews")
}

// A finished page is kept for up to a minute, but not when something that it may show has changed.
func TestVisitorsSeeWhatCodeHasSaved(t *testing.T) {
	var db *gorm.DB
	names := func() (names []string, err error) {
		return names, db.Model(&ware{}).Order("id").Pluck("name", &names).Error
	}
	p := shop(t, gotail.Config{TemplateFuncs: template.FuncMap{"wares": names}})
	db = p.DB()
	if err := os.WriteFile("templates/gallery.html", []byte("{{range wares}}{{.}} {{end}}"), 0o644); err != nil {
		t.Fatal(err)
	}
	testutil.Stored(t, db, gallery{BasePage: page.BasePage{Title: "Shop", PublishedAt: new(time.Now())}})
	rope := testutil.Stored(t, db, ware{Name: "Rope"})
	see := func(want string) {
		t.Helper()
		for range 2 {
			if _, body := p.visit("/shop"); strings.TrimSpace(body) != want {
				t.Errorf("visitors see %q, want %q", body, want)
			}
		}
	}
	see("Rope")
	if err := db.Model(&rope).Update("name", "Cord").Error; err != nil {
		t.Fatal(err)
	}
	see("Cord")
	if err := db.Transaction(func(tx *gorm.DB) error {
		return errors.Join(tx.Create(&ware{Name: "Net"}).Error, tx.Where("name = ?", "Cord").Delete(&ware{}).Error)
	}); err != nil {
		t.Fatal(err)
	}
	see("Net")
}

// An import, a shop and GORM itself have many more ways to write. The signals get what is stored, and GORM does what it does without them.
func TestSignalsForEveryWayToWrite(t *testing.T) {
	for name, skips := range map[string]bool{"as usual": false, "without transactions of GORM": true} {
		t.Run(name, func(t *testing.T) {
			everyWayToWrite(t, shopWith(t, gotail.Config{}, func(db *gorm.DB) { db.SkipDefaultTransaction = skips }).DB())
		})
	}
}

func everyWayToWrite(t *testing.T, db *gorm.DB) {
	var asked, heard []string
	hooks.BeforeSave(func(_ context.Context, w *ware) error {
		if asked = append(asked, w.Name); w.Name == "" {
			return errors.New("a ware needs a name")
		}
		w.Name = strings.TrimSpace(w.Name)
		return nil
	})
	hooks.AfterSave(func(_ context.Context, w *ware) error {
		heard = append(heard, fmt.Sprint(w.Name, " ", w.Stock))
		return nil
	})
	hooks.AfterDelete(func(_ context.Context, w *ware) error { heard = append(heard, "deleted "+w.Name); return nil })
	check := func(what string, err error, before, after string) {
		t.Helper()
		if err != nil || strings.Join(asked, "|") != before || strings.Join(heard, "|") != after {
			t.Errorf("%s: %v, asked about %q, want %q, heard of %q, want %q", what, err, strings.Join(asked, "|"), before, strings.Join(heard, "|"), after)
		}
		asked, heard = nil, nil
	}
	a, b, c := "a", "b", "c"
	check("new", db.Create(&[]ware{{Name: "Anchor", Stock: 5, Code: &a}, {Name: "Buoy", Stock: 2, Code: &b}}).Error, "Anchor|Buoy", "Anchor 5|Buoy 2")

	nothing := db.Clauses(clause.OnConflict{DoNothing: true})
	check("an import that runs twice", nothing.Create(&[]ware{{ID: 1, Name: "Again"}, {ID: 11, Name: " Chart "}}).Error, " Chart ", "Chart 0")
	prices := clause.OnConflict{Columns: []clause.Column{{Name: "code"}}, DoUpdates: clause.AssignmentColumns([]string{"stock"})}
	check("new numbers for some", db.Clauses(prices).Create(&[]ware{{Name: "?", Code: &a, Stock: 40}, {Name: "Cord", Code: &c, Stock: 3}}).Error, "Anchor|Cord", "Anchor 40|Cord 3")
	check("some columns", db.Select("Name").Create(&ware{Name: "Drum", Stock: 9}).Error, "Drum", "Drum 0")
	shelf := wareShelf{Name: "Top"}
	check("on a shelf", errors.Join(db.Create(&shelf).Error, db.Model(&shelf).Association("Wares").Append(&ware{ID: 2})), "Buoy", "Buoy 2")
	check("a save without its parts", db.Omit(clause.Associations).Save(&ware{ID: 70, Name: " Ear "}).Error, " Ear ", "Ear 0")
	check("an import without signals", db.Session(&gorm.Session{SkipHooks: true}).Save(&ware{ID: 71, Name: "Fin"}).Error, "", "")

	names := db.Model(&wareShelf{}).Select("name").Where("ware_shelves.id = wares.shelf_id")
	check("from another table", db.Model(&ware{}).Where("shelf_id IS NOT NULL").Update("name", names).Error, "Buoy", "Top 2")
	check("UPDATE FROM", db.Model(&ware{}).Clauses(clause.From{Tables: []clause.Table{{Name: "ware_shelves"}}}).
		Where("ware_shelves.id = wares.shelf_id").Update("stock", gorm.Expr("ware_shelves.id + 6")).Error, "Top", "Top 7")
	type numbers struct {
		ID    uint
		Stock int
	}
	check("another struct", db.Table("wares").Where("code = ?", "c").Updates(numbers{Stock: 8}).Error, "Cord", "Cord 8")
	pointer := &ware{}
	check("a pointer too many", errors.Join(db.First(pointer, 1).Error, db.Save(&pointer).Error), "Anchor", "Anchor 40")
	check("into the trash bin", db.Delete(&ware{}, 1).Error, "", "deleted Anchor")
	check("and out of it for good", db.Unscoped().Delete(&ware{}, 1).Error, "", "")
}

type snapshot struct {
	media.Image
	Place string `json:"place"`
}

// A handler for *media.Image also hears of the images of a project, whoever changes them.
func TestSignalsOfAnImageOfTheProject(t *testing.T) {
	db := shop(t, gotail.Config{ImageModel: &snapshot{}}).DB()
	var heard []string
	hooks.BeforeSave(func(_ context.Context, i *media.Image) error { i.Title = strings.TrimSpace(i.Title); return nil })
	hooks.AfterSave(func(_ context.Context, i *media.Image) error { heard = append(heard, i.Title); return nil })
	var file bytes.Buffer
	if err := png.Encode(&file, image.NewGray(image.Rect(0, 0, 4, 3))); err != nil {
		t.Fatal(err)
	}
	photo := snapshot{Image: media.Image{Title: "Quay", OriginalFilename: "quay.png", Upload: &file}}
	err := errors.Join(db.Create(&photo).Error, db.Model(&snapshot{}).Where("id = ?", photo.ID).Update("title", " Pier ").Error, db.First(&photo, photo.ID).Error)
	if err != nil || photo.Title != "Pier" || !slices.Equal(heard, []string{"Quay", "Pier"}) {
		t.Errorf("%v, the title is %q, and the signals said %q", err, photo.Title, heard)
	}
}

// A script corrects the texts of all pictures and saves them together.
func TestAListOfPicturesIsSaved(t *testing.T) {
	db := shop(t, gotail.Config{}).DB()
	for i := range 3 {
		var file bytes.Buffer
		ok(t, png.Encode(&file, image.NewGray(image.Rect(0, 0, 4, 3+i))))
		ok(t, db.Create(&media.Image{Title: fmt.Sprint("Pic ", i), AltText: "old", Upload: &file}).Error)
	}
	asked, heard := 0, 0
	hooks.BeforeSave(func(context.Context, *media.Image) error { asked++; return nil })
	hooks.AfterSave(func(context.Context, *media.Image) error { heard++; return nil })
	var all []media.Image
	change := func(text string) *[]media.Image {
		ok(t, db.Order("id").Find(&all).Error)
		for i := range all {
			all[i].AltText = text
		}
		asked, heard = 0, 0
		return &all
	}
	upsert := clause.OnConflict{Columns: []clause.Column{{Name: "id"}}, DoUpdates: clause.AssignmentColumns([]string{"alt_text"})}
	for text, save := range map[string]func(all *[]media.Image) error{
		"lighthouse": func(all *[]media.Image) error { return db.Save(all).Error },
		"harbour":    func(all *[]media.Image) error { return db.Clauses(upsert).Create(all).Error },
	} {
		ok(t, save(change(text)))
		var found []media.Image
		ok(t, db.Scopes(search.For(text)).Find(&found).Error)
		if asked != 3 || heard != 3 || len(found) != 3 {
			t.Errorf("%s: BeforeSave came %d times, AfterSave %d times, and the search finds %d, want 3 of each", text, asked, heard, len(found))
		}
	}
}
