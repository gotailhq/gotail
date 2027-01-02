package formfield_test

import (
	"fmt"
	"math"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"gotail.org/core/media"
	"gotail.org/core/richtext"
	"gotail.org/core/streamfield"
	"gotail.org/internal/formfield"
)

type anyBlock struct{}

func (anyBlock) Blocks() []streamfield.Block { return nil }

type ownList struct{ streamfield.Schema[anyBlock] }

// walk says which blocks it allows, but it is no Schema and holds more than blocks.
type walk struct {
	Title string
	Items []streamfield.TypedBlock
}

func (walk) AllowedBlocks() []streamfield.Block { return nil }

func TestOfTakesOnlyListsOfBlocks(t *testing.T) {
	var names []string
	for _, f := range formfield.Of(reflect.TypeFor[struct {
		Body  streamfield.Schema[anyBlock]
		Aside *streamfield.Schema[anyBlock]
		Own   ownList
		Tour  struct {
			Title string
			Items []string
		}
		Walk  walk
		Place struct{ Name string }
	}]()) {
		names = append(names, f.Name)
	}
	if want := []string{"Body", "Aside", "Own"}; !slices.Equal(names, want) {
		t.Errorf("a form has %v, want %v", names, want)
	}
}

type (
	port  struct{ ID uint }
	route struct {
		PortID *uint
		Port   *port
	}
	Crew struct {
		HomeID *uint
		Home   *port
	}
	// voyage has a number that is called like the key in one of its structs.
	voyage struct {
		ID     uint
		PortID uint
		Crew
		Back route `gorm:"embedded;embeddedPrefix:back_"`
	}
)

func TestOnlyTheKeyOfARelationIsHidden(t *testing.T) {
	of := reflect.TypeFor[voyage]()
	formfield.HideKeys(of)
	if fields := formfield.Of(of); len(fields) != 1 || fields[0].Name != "PortID" {
		t.Errorf("a form has %v, want PortID", fields)
	}
	if keys := formfield.HiddenKeys(of); len(keys) != 1 || keys[0].Name != "HomeID" {
		t.Errorf("hidden are %v, want HomeID", keys)
	}
}

type label string

func TestConvert(t *testing.T) {
	n := 5
	for _, c := range []struct {
		target, val, want any // a nil want means refused
	}{
		{0, 5, 5},
		{&n, 5, 5},
		{uint(0), 5, uint(5)},
		{int8(0), 127, int8(127)},
		{int8(0), 128, nil},
		{uint8(0), -1, nil},
		{uint64(0), -1, nil},
		{int64(0), uint64(math.MaxUint64), nil},
		{0.0, 5, 5.0},
		{float32(0), 0.1, float32(0.1)},
		{0, 1.5, nil},
		{0, 2.0, 2},
		{label(""), "x", label("x")},
		{"", 5, nil},
		{false, true, true},
		{0, nil, nil},
	} {
		got, ok := formfield.Convert(reflect.TypeOf(c.target), c.val)
		if ok != (c.want != nil) {
			t.Errorf("Convert(%T, %v) ok = %v", c.target, c.val, ok)
		} else if ok && got.Interface() != c.want {
			t.Errorf("Convert(%T, %v) = %v, want %v", c.target, c.val, got, c.want)
		}
	}
}

func TestATagBesideAnEmbeddedStruct(t *testing.T) {
	type Card struct{ Label string }
	defer func() {
		if said := fmt.Sprint(recover()); !strings.Contains(said, `embeds Card with the tag gotail:"was=card_", which does nothing there`) {
			t.Errorf("it says %q", said)
		}
	}()
	formfield.CheckEmbedded(reflect.TypeOf(struct {
		Card `gorm:"embeddedPrefix:box_" gotail:"was=card_"`
	}{}))
}

func TestCheckFields(t *testing.T) {
	refusal := func(model any) (said string) {
		defer func() {
			if r := recover(); r != nil {
				said = fmt.Sprint(r)
			}
		}()
		formfield.CheckFields(reflect.TypeOf(model), "title")
		return ""
	}
	type inner struct {
		Summary string `json:"summary"`
	}
	type Inner inner
	for _, c := range []struct {
		model any
		want  string // "" is accepted
	}{
		{struct {
			Day   time.Time         `gotail:"date"`
			Stars *int              `gotail:"min=-1, max=5,step=0.5"`
			Text  richtext.RichText `gotail:"features=bold|link"`
			Note  string            `json:"-"`
			Aside string            `json:"-"`
			Until time.Time         `gotail:"date,was=end"`
			Logo  *media.ImageRef   `gotail:"formats=svg|png,was=sign"`
		}{}, ""},
		{struct {
			Summary string `json:"Teaser,omitempty"`
			Teaser  string
		}{}, `the fields Summary and Teaser are both called "Teaser"`},
		{struct {
			Inner
			Teaser string `json:"summary"`
		}{}, `the fields Summary and Teaser are both called "summary"`},
		{struct {
			Teaser string `json:"title"`
		}{}, `there is a field "title" already: give Teaser another json tag`},
		{struct {
			Stars int `gotail:"min=0 max=5"`
		}{}, `Stars has the tag gotail:"min=0 max=5", and GoTail does not know "min=0 max=5"`},
		{struct {
			Until time.Time `gotail:"dat"`
		}{}, `does not know "dat"`},
		{struct {
			Until time.Time `gotail:"date,min=1"`
		}{}, `does not know "min=1"`},
		{struct {
			Menu media.DocumentRef `gotail:"formats=pdf|*.txt"`
		}{}, `does not know "formats=pdf|*.txt"`},
		{struct {
			Logo media.ImageRef `gotail:"formats=image/png"`
		}{}, `does not know "formats=image/png"`},
		{struct {
			Backup media.DocumentRef `gotail:"formats=tar.gz"`
		}{}, `does not know "formats=tar.gz"`},
		{struct {
			Notes string `gotail:"nosearch=yes"`
		}{}, `does not know "nosearch=yes"`},
		{struct {
			Teaser string `gotail:"was="`
		}{}, `does not know "was="`},
		{struct {
			Teaser string `gotail:"was=summary|lead"`
		}{}, `does not know "was=summary|lead"`},
		{struct {
			Text string `gotail:"features=bold,link"`
		}{}, `does not know "link"`},
		{struct {
			Logo uint `gotail:"formats=svg,png"`
		}{}, `does not know "png"`},
		{struct {
			Logo uint `gotail:"formats="`
		}{}, `does not know "formats="`},
		{struct {
			Teaser *string `gotail:"max=80"`
		}{}, `Teaser has the tag gotail:"max=80", but max is for a number or a list: a text has gorm:"size:80"`},
		{struct {
			Cover media.ImageRef `gotail:"max=3"`
		}{}, `max is for a number or a list`},
		{struct {
			Teaser string `gotail:"was=lead, date"`
		}{}, `date is for a time.Time`},
		{struct {
			Teaser string `gotail:"without=link"`
		}{}, `without is for a richtext.RichText`},
		{struct {
			Until time.Time `gotail:"step=5"`
		}{}, `step is for a number`},
		{struct {
			Teaser string `gotail:"formats=svg"`
		}{}, `formats is for an image or a document`},
		{struct {
			Stars int `gotail:"min=5,max=1"`
		}{}, `min is more than max`},
		{struct {
			Lead string `gotail:"was=teaser,was=summary"`
		}{}, `only the first was= would count`},
	} {
		if got := refusal(c.model); !strings.Contains(got, c.want) || c.want == "" && got != "" {
			t.Errorf("%T: %q, want %q", c.model, got, c.want)
		}
	}
}

// grade is "good" in JSON and 2 in the menu.
type grade int

func (grade) Choices() []grade                   { return []grade{1, 2} }
func (grade) MarshalText() ([]byte, error)       { return []byte("good"), nil }
func (*grade) UnmarshalText([]byte) (none error) { return fmt.Errorf("it is only good") }

func TestAListIsReadAsItIsWritten(t *testing.T) {
	for _, list := range []any{[]grade{2, 1}, []media.ImageRef{7, 12}} {
		text, read := formfield.ListText(reflect.ValueOf(list)), reflect.New(reflect.TypeOf(list)).Elem()
		if err := formfield.SetList(read, text); err != nil || !reflect.DeepEqual(read.Interface(), list) {
			t.Errorf("%v is written as %s, and read as %v, %v", list, text, read, err)
		}
	}
}
