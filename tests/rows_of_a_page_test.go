package tests

import (
	"fmt"
	"testing"

	"gorm.io/gorm"

	"gotail.org"
	"gotail.org/core/page"
	"gotail.org/internal/testutil"
)

// harbour has rows of every kind that GORM knows, and no tag that helps GoTail.
type harbour struct {
	page.BasePage
	Metres  int          `json:"metres" gorm:"index;check:metres >= 0"`
	PilotID *uint        `json:"pilot_id"`
	Pilot   *pilot       `json:"-"`
	TwinID  *uint        `json:"twin_id"`
	Twin    *harbour     `json:"-" gorm:"foreignKey:TwinID"`
	Berths  []mooring    `json:"-"`
	Light   *lighthouse  `json:"-"`
	Ferries []ferryBoat  `json:"-" gorm:"many2many:harbour_ferries"`
	Tides   []tideTable  `json:"-" gorm:"constraint:OnDelete:CASCADE"`
	Notices []noticeBack `json:"-"`
	Alarms  []alarmBell  `json:"-"`
	Decks   []deck       `json:"decks"` // a list of choices, which are no rows
}

func (harbour) ContentType() string  { return "tests.Harbour" }
func (harbour) TemplatePath() string { return "templates/harbour.html" }

// cove has alarm bells as well, in the same table.
type cove struct {
	page.BasePage
	Alarms []alarmBell `json:"-"`
}

func (cove) ContentType() string  { return "tests.Cove" }
func (cove) TemplatePath() string { return "templates/harbour.html" }

type (
	pilot struct {
		ID       uint
		Name     string
		Harbours []harbour
	}
	mooring struct {
		ID        uint
		Number    int
		HarbourID uint
	}
	lighthouse struct {
		ID        uint
		Height    int
		HarbourID uint
	}
	ferryBoat struct {
		ID   uint
		Name string
	}
	tideTable struct {
		ID        uint
		Level     int
		HarbourID uint
	}
	noticeBack struct {
		ID        uint
		Text      string
		HarbourID uint
		Harbour   *harbour
	}
	// alarmBell says itself what becomes of it, and not the lists of its harbour and its cove.
	alarmBell struct {
		ID        uint
		HarbourID *uint
		Harbour   *harbour `gorm:"constraint:OnDelete:CASCADE"`
		CoveID    *uint
		Cove      *cove `gorm:"constraint:OnDelete:CASCADE"`
	}
	// rumour refers to a harbour that knows nothing of it.
	rumour struct {
		ID        uint
		Text      string
		HarbourID uint
		Harbour   harbour `gorm:"constraint:OnDelete:CASCADE"`
	}
)

func harbours(t *testing.T) (db *gorm.DB, columns func() string) {
	t.Helper()
	t.Chdir(t.TempDir())
	db = testutil.NewTestDB(t)
	testutil.KeepForeignKeys(t, db)
	ok(t, db.AutoMigrate(&pilot{}))
	db = startProject(t, gotail.Config{DB: db, SecretKey: testutil.SecretKey}, map[string]string{"harbour.html": "{{.Title}}"}, &harbour{}, &cove{}).DB()
	columns = func() string {
		t.Helper()
		found, err := db.Migrator().ColumnTypes("gotail_pages")
		if err != nil {
			t.Fatal(err)
		}
		indexes, err := db.Migrator().GetIndexes("gotail_pages")
		if err != nil {
			t.Fatal(err)
		}
		return fmt.Sprint(len(found), " columns, ", len(indexes), " indexes")
	}
	before := columns()
	ok(t, db.AutoMigrate(&mooring{}, &lighthouse{}, &ferryBoat{}, &tideTable{}, &noticeBack{}, &alarmBell{}, &rumour{}))
	ok(t, db.AutoMigrate(&pilot{}, &harbour{})) // makes the table between harbours and ferries
	if after := columns(); after != before {
		t.Errorf("the table of all pages had %s, and has %s", before, after)
	}
	return db, columns
}

func TestAPageTypeHasRowsLikeAnyModel(t *testing.T) {
	db, _ := harbours(t)
	one := &harbour{
		BasePage: page.BasePage{Title: "One"}, Metres: 7, Pilot: &pilot{Name: "Ada"}, Berths: []mooring{{Number: 1}, {Number: 2}}, Light: &lighthouse{Height: 30},
		Ferries: []ferryBoat{{Name: "Marie"}}, Tides: []tideTable{{Level: 3}}, Notices: []noticeBack{{Text: "Closed"}},
		Twin: &harbour{BasePage: page.BasePage{Title: "Two"}, Metres: 8},
	}
	ok(t, db.Create(one).Error)
	read := func() (h harbour) {
		t.Helper()
		all := db.Preload("Pilot").Preload("Twin").Preload("Berths").Preload("Light").Preload("Ferries").Preload("Tides").Preload("Notices.Harbour")
		ok(t, all.First(&h, one.ID).Error)
		return h
	}
	h := read()
	if h.Metres != 7 || h.Pilot == nil || h.Pilot.Name != "Ada" || len(h.Berths) != 2 || h.Light == nil || h.Light.Height != 30 || len(h.Ferries) != 1 || h.Ferries[0].Name != "Marie" ||
		len(h.Tides) != 1 || len(h.Notices) != 1 || h.Notices[0].Harbour == nil || h.Notices[0].Harbour.Metres != 7 || h.Twin == nil || h.Twin.Metres != 8 {
		t.Fatalf("it is read as %+v", h)
	}
	h.Title, h.Berths = "Another", append(h.Berths, mooring{Number: 3})
	ok(t, db.Save(&h).Error)
	ok(t, db.Model(&h).Association("Ferries").Append(&ferryBoat{Name: "Anna"}))
	ok(t, db.Model(&harbour{}).Where("id = ?", h.ID).Update("metres", 9).Error)
	if h = read(); h.Title != "Another" || h.Metres != 9 || len(h.Berths) != 3 || len(h.Ferries) != 2 {
		t.Errorf("after a change it is %+v", h)
	}
	if err := db.Model(&h).Update("metres", -1).Error; err == nil {
		t.Error("its check is not in the database")
	}
	var ada pilot
	ok(t, db.Preload("Harbours").First(&ada).Error)
	if len(ada.Harbours) != 1 || ada.Harbours[0].ID != h.ID || ada.Harbours[0].Metres != 9 {
		t.Errorf("the harbours of its pilot are %+v", ada.Harbours)
	}
}

func TestWhatBecomesOfTheRowsOfAPage(t *testing.T) {
	db, _ := harbours(t)
	one := &harbour{BasePage: page.BasePage{Title: "One"}, Berths: []mooring{{Number: 1}}, Tides: []tideTable{{Level: 3}}, Alarms: []alarmBell{{}}}
	other := &cove{BasePage: page.BasePage{Title: "Other"}, Alarms: []alarmBell{{}}}
	ok(t, db.Create(one).Error)
	ok(t, db.Create(other).Error)
	ok(t, db.Create(&rumour{Text: "It is haunted", HarbourID: one.ID}).Error)
	left := func() string {
		t.Helper()
		var berths, tides, alarms, rumours int64
		ok(t, db.Model(&mooring{}).Count(&berths).Error)
		ok(t, db.Model(&tideTable{}).Count(&tides).Error)
		ok(t, db.Model(&alarmBell{}).Count(&alarms).Error)
		ok(t, db.Model(&rumour{}).Count(&rumours).Error)
		return fmt.Sprint(berths, tides, alarms, rumours)
	}
	ok(t, db.Delete(one).Error)
	if got := left(); got != "1 1 2 1" {
		t.Errorf("with the page in the trash bin there are %s", got)
	}
	ok(t, db.Unscoped().Delete(one).Error)
	if got := left(); got != "1 0 1 0" {
		t.Errorf("with the page gone for good there are %s", got)
	}
	ok(t, db.Unscoped().Delete(other).Error)
	if got := left(); got != "1 0 0 0" {
		t.Errorf("with the other one gone for good there are %s", got)
	}
}
