package blocks_test

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"html/template"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"gotail.org/core/media"
	"gotail.org/core/page"
	"gotail.org/core/richtext"
	"gotail.org/core/snippet"
	"gotail.org/core/streamfield"
	"gotail.org/core/streamfield/blocks"
	"gotail.org/internal/testutil"
)

// boxed makes a block of the structs in here that need no name.
type boxed struct{}

func (boxed) Type() string { return "boxed" }

type side string

func (side) Choices() []side { return []side{"left", "right"} }

type level int

func (level) Choices() []level { return []level{1, 2, 3} }
func (l level) String() string { return fmt.Sprint("Level ", int(l)) }

type writer struct {
	ID   uint
	Name string
}

func (writer) TableName() string   { return "writers" }
func (writer) DisplayName() string { return "Writers" }

type asides struct{}

func (asides) Blocks() []streamfield.Block {
	return []streamfield.Block{blocks.CharBlock{}, blocks.URLBlock{}}
}

// teaser has a field of every kind.
type teaser struct {
	Title    string `help:"In a few words." gorm:"size:20"`
	Lead     string `json:"intro" label:"What it is about" gorm:"type:text"`
	Text     *richtext.RichText
	Count    int      `gotail:"min=1,max=9"`
	Places   uint8    // 0 is a number like any other
	Price    *float64 `gotail:"step=0.5"`
	IsLoud   bool
	Day      time.Time  `gotail:"date"`
	Doors    *time.Time `gotail:"time"`
	Ends     *time.Time
	Side     side
	Level    *level
	Topics   []side
	Levels   []level
	Album    []media.ImageRef `gotail:"min=2"`
	Crew     []snippet.Ref[writer]
	Photo    media.ImageRef
	Paper    *media.DocumentRef `gotail:"formats=pdf"`
	By       *snippet.Ref[writer]
	Next     *page.Ref[page.Any]
	Video    *blocks.EmbedBlock
	Link     blocks.URLBlock
	Aside    streamfield.Schema[asides]
	Extra    map[string]int // no form can show it
	hidden   int
	Client   any `json:"-"`
	internal     // its fields are those of the block
}

type internal struct{ Note *string }

func (teaser) Type() string { return "teaser" }

var evening = time.Date(2026, 10, 30, 19, 30, 0, 0, time.Local)

func fullTeaser() teaser {
	return teaser{
		Title: "The Marie", Lead: "One\nTwo", Text: new(richtext.RichText("<p>Hi</p>")), Count: 3, Places: 0, Price: new(2.5), IsLoud: true,
		Day: time.Date(2026, 10, 30, 0, 0, 0, 0, time.UTC), Doors: new(time.Date(2000, 1, 1, 9, 5, 0, 0, time.UTC)), Ends: &evening,
		Side: "left", Level: new(level(2)), Topics: []side{"right"}, Levels: []level{3, 1}, Album: []media.ImageRef{9, 2}, Crew: []snippet.Ref[writer]{4}, Photo: 5, Paper: new(media.DocumentRef(6)),
		By: new(snippet.Ref[writer](7)), Next: new(page.Ref[page.Any](8)), Video: &blocks.EmbedBlock{URL: "https://vimeo.com/1"}, Link: blocks.URLBlock{Value: "/news"},
		Aside: testutil.Blocks[asides](streamfield.TypedBlock{Type: "char", Value: json.RawMessage(`"Hi"`)}),
		Extra: map[string]int{"a": 1}, internal: internal{Note: new("psst")},
	}
}

const storedTeaser = `{"album":[9,2],"aside":{"items":[{"type":"char","value":"Hi"}]},"by":7,"count":3,"crew":[4],"day":"2026-10-30","doors":"09:05",` +
	`"ends":"2026-10-30T19:30:00","extra":{"a":1},"intro":"One\nTwo","is_loud":true,"level":2,"levels":[3,1],"link":"/news","next":8,"note":"psst","paper":6,"photo":5,` +
	`"places":0,"price":2.5,"side":"left","text":"\u003cp\u003eHi\u003c/p\u003e","title":"The Marie","topics":["right"],"video":"https://vimeo.com/1"}`

func TestAStructIsABlock(t *testing.T) {
	setup(t)
	full := fullTeaser()
	stored, err := streamfield.Encode(full)
	if err != nil || string(stored) != storedTeaser {
		t.Fatalf("it is stored as\n%s, %v, want\n%s", stored, err, storedTeaser)
	}
	read, err := streamfield.Decode(teaser{Title: "for a new one", Client: "shared"}, stored)
	if err != nil {
		t.Fatal(err)
	}
	full.Client = "shared"
	if got := *read.(*teaser); !reflect.DeepEqual(got, full) {
		t.Errorf("it is read as\n%+v, want\n%+v", got, full)
	}
	if err := streamfield.ValidatePayload(teaser{}, stored); err != nil {
		t.Errorf("it is refused: %v", err)
	}
	if again := streamfield.FlatPayload(teaser{}, stored); string(again) != storedTeaser {
		t.Errorf("it is stored again as %s", again)
	}

	// What the admin sends for a block that nobody has filled in, and for menus with numbers.
	untouched := `{"title":"","intro":"","text":"","count":null,"places":null,"price":null,"is_loud":false,"day":"","doors":"","ends":"","side":"","level":"","topics":[],"levels":[],` +
		`"photo":0,"paper":0,"by":0,"next":0,"video":"","link":"","aside":{"items":[]},"note":""}`
	empty, err := streamfield.Decode(teaser{Title: "for a new one", IsLoud: true, Link: blocks.URLBlock{Value: "/new"}}, json.RawMessage(untouched))
	if want := (teaser{Topics: []side{}, Levels: []level{}, Aside: testutil.Blocks[asides]([]streamfield.TypedBlock{}...)}); err != nil || !reflect.DeepEqual(*empty.(*teaser), want) {
		t.Errorf("an empty one is read as %+v, %v", empty, err)
	}
	chosen := json.RawMessage(`{"level":"3","levels":["1","2"]}`)
	if got := streamfield.FlatPayload(teaser{}, chosen); string(got) != `{"level":3,"levels":[1,2]}` {
		t.Errorf("chosen numbers are stored as %s", got)
	}
	if one, err := streamfield.Decode(teaser{}, chosen); err != nil || *one.(*teaser).Level != 3 || len(one.(*teaser).Levels) != 2 {
		t.Errorf("chosen numbers are read as %+v, %v", one, err)
	}

	var names []string
	streamfield.ItemReferences([]streamfield.Block{teaser{}}, []streamfield.TypedBlock{{Type: "teaser", Value: stored}}, func(kind string, id uint) { names = append(names, fmt.Sprint(kind, id)) })
	if got := strings.Join(names, " "); got != "image9 image2 writers4 image5 document6 writers7 page8" {
		t.Errorf("it refers to %s", got)
	}
}

// stamp has a pointer in its methods.
type stamp struct{ Photo media.ImageRef }

func (*stamp) Type() string { return "stamp" }

func TestABlockInAStructCanHavePointersInItsMethods(t *testing.T) {
	setup(t)
	type letter struct {
		boxed
		Front stamp
		Back  *stamp
	}
	stored, err := streamfield.Encode(letter{Front: stamp{3}, Back: &stamp{4}})
	if want := `{"back":{"photo":4},"front":{"photo":3}}`; err != nil || string(stored) != want {
		t.Fatalf("it is stored as %s, %v, want %s", stored, err, want)
	}
	if read, err := streamfield.Decode(letter{}, stored); err != nil || read.(*letter).Front.Photo != 3 || read.(*letter).Back.Photo != 4 {
		t.Errorf("it is read as %+v, %v", read, err)
	}
	var names []string
	streamfield.ItemReferences([]streamfield.Block{letter{}}, []streamfield.TypedBlock{{Type: "boxed", Value: stored}, {Type: "boxed", Value: json.RawMessage(`{"front":{"photo":5}}`)}}, func(kind string, id uint) {
		names = append(names, fmt.Sprint(kind, id))
	})
	if got := strings.Join(names, " "); got != "image3 image4 image5" {
		t.Errorf("it refers to %s", got)
	}
}

func TestTheFormOfAStruct(t *testing.T) {
	setup(t)
	v := streamfield.DescribeBlock(teaser{Title: "Hello", IsLoud: true, Topics: []side{"left"}})
	var got []string
	for _, f := range v.Fields {
		in, _ := json.Marshal(map[string]any{"min": f.Block.Min, "max": f.Block.Max, "step": f.Block.Step, "size": f.Block.MaxLength})
		star, start := "", ""
		if f.Required {
			star = "*"
		}
		if f.Default != nil {
			said, _ := json.Marshal(f.Default)
			start = " starts with " + string(said)
		}
		got = append(got, fmt.Sprintf("%s%s: %s %s%s %s", f.Name, star, f.Label, f.Block.Kind, start, strings.NewReplacer(`"max":null`, "", `"min":null`, "", `"size":0`, "", `"step":null`, "", ",", "").Replace(string(in))))
	}
	want := []string{
		`title*: Title text starts with "Hello" {"size":20}`, `intro*: What it is about textarea {}`, `text: Text rich_text {}`,
		`count*: Count number {"max":9"min":1"step":1}`, `places*: Places number starts with 0 {"max":255"min":0"step":1}`, `price: Price number {"step":0.5}`,
		`is_loud: Is Loud checkbox starts with true {}`, `day*: Day date {}`, `doors: Doors time {}`, `ends: Ends datetime {}`, `side*: Side choice {}`, `level: Level choice {}`,
		`topics: Topics multi_choice starts with ["left"] {}`, `levels: Levels multi_choice {}`, `album*: Album list {"min":2}`, `crew: Crew list {}`, `photo*: Photo image_chooser {}`, `paper: Paper document_chooser {}`,
		`by: By snippet_chooser {}`, `next: Next page_chooser {}`, `video: Video embed {}`, `link*: Link url {}`, `aside: Aside stream {}`, `note: Note text {}`,
	}
	if a, b := strings.Join(got, "\n"), strings.Join(want, "\n"); a != b {
		t.Errorf("the form has\n%s\nwant\n%s", a, b)
	}
	if v.Label != "Teaser" || v.Kind != "struct" || v.Fields[0].Help != "In a few words." || v.Fields[11].Block.Options[1] != (streamfield.BlockOption{Value: "2", Label: "Level 2"}) || v.Fields[17].Block.DocumentTypes[0] != "pdf" {
		t.Errorf("the block is %+v", v)
	}

	type photo struct {
		boxed
		Image   media.ImageRef
		AltText string
	}
	type two struct {
		boxed
		Left, Right streamfield.Schema[asides]
	}
	type link struct {
		boxed
		Text string
		To   blocks.URLBlock
	}
	type chart struct {
		boxed
		Points []int
	}
	for _, tt := range []struct {
		block            streamfield.Block
		icon, says, kind string
	}{
		{photo{}, "image", "Image, alt text", "struct"},
		{two{}, "columns", "Left, right", "struct"},
		{link{}, "button", "Text, to", "struct"},
		{boxed{}, "panel", "", "struct"},
		{chart{}, "", "", "raw_json"},
		{countdown{}, "clock", "The days until something happens", "struct"},
	} {
		if v := streamfield.DescribeBlock(tt.block); v.Icon != tt.icon || v.Description != tt.says || v.Kind != tt.kind {
			t.Errorf("%T says %q, %q and %q, want %q, %q and %q", tt.block, v.Icon, v.Description, v.Kind, tt.icon, tt.says, tt.kind)
		}
	}
}

type productPage struct{ page.BasePage }

func (productPage) ContentType() string          { return "shop.ProductPage" }
func (productPage) AllowedParentTypes() []string { return nil }
func (productPage) AllowedChildTypes() []string  { return nil }
func (productPage) TemplatePath() string         { return "" }

func TestWhatAChooserInAStructOffers(t *testing.T) {
	setup(t)
	type choosers struct {
		boxed
		Any     page.Ref[page.Any]
		Product page.Ref[productPage]
		By      snippet.Ref[writer]
		Photo   media.ImageRef
		Logo    media.ImageRef    `gotail:"formats=SVG|jpg"`
		Prices  media.DocumentRef `gotail:"formats=PDF"`
		Paper   media.DocumentRef
		Aside   streamfield.Schema[asides]
	}
	var got []string
	for _, f := range streamfield.DescribeBlock(choosers{}).Fields {
		b := f.Block
		offers := slices.Concat(b.PageTypes, b.ImageTypes, b.DocumentTypes)
		if b.SnippetTable != "" {
			offers = append(offers, b.SnippetTable)
		}
		for _, inside := range b.Allowed {
			offers = append(offers, inside.Type)
		}
		got = append(got, fmt.Sprintln(f.Label, offers))
	}
	// An SVG has to be asked for.
	want := `Any []
Product [shop.ProductPage]
By [writers]
Photo [png jpeg gif webp]
Logo [svg jpeg]
Prices [pdf]
Paper []
Aside [char url]
`
	if got := strings.Join(got, ""); got != want {
		t.Errorf("the choosers offer\n%swant\n%s", got, want)
	}
}

// countdown has a rule of its own, and what it can say for itself.
type countdown struct {
	Event string
	Day   time.Time `label:"On which day" gotail:"date"`
}

func (countdown) Type() string { return "countdown" }
func (countdown) Meta() streamfield.BlockMeta {
	return streamfield.BlockMeta{Icon: "clock", Description: "The days until something happens"}
}

func (c countdown) Validate() error {
	if c.Day.Year() < 2026 {
		return fmt.Errorf("%s is over", c.Event)
	}
	return nil
}

func TestWhatIsWrongInAStruct(t *testing.T) {
	setup(t)
	for payload, want := range map[string]string{
		`{"title":""}`:                        "Title: it is required",
		`{"title":"A text that is too long"}`: "Title: the text has 23 characters, and the maximum is 20",
		`{"count":0}`:                         "Count: it is required",
		`{"count":10}`:                        "Count: the maximum is 9",
		`{"places":256}`:                      "Places: the maximum is 255",
		`{"places":-1}`:                       "Places: the minimum is 0",
		`{"places":null}`:                     "Places: it is required",
		`{"side":""}`:                         "Side: it is required",
		`{"side":"top"}`:                      "", // from before the code lost it
		`{"levels":["1","9"]}`:                "",
		`{"photo":0}`:                         "Photo: it is required",
		`{"album":[]}`:                        "Album: it is required",
		`{"album":[3]}`:                       "Album: at least 2 have to be chosen",
		`{"crew":["Ada"]}`:                    "Crew: the value is not a whole number!",
		`{"crew":[]}`:                         "",
		`{"day":""}`:                          "Day: it is required",
		`{"link":""}`:                         "Link: it is required",
		`{"link":"news"}`:                     "Link: “news” is not a URL such as https://example.com or a path such as /news",
		`{"video":"soon"}`:                    "Video: “soon” is not a URL such as https://example.com or a path such as /news",
		`{"video":"","next":0,"price":null}`:  "",
		`{"by":"Ada"}`:                        "By: the value is not a whole number!",
		`{"aside":{"items":[{"type":"url","value":"news"}]}}`: "Aside: block 1 (Web address): “news” is not a URL such as https://example.com or a path such as /news",
		// These cannot be finished later.
		`{"count":"three"}`:    `Count: "three" is not a whole number!`,
		`{"title":[5]}`:        "Title: the value is of the wrong kind!",
		`{"side":{}}`:          "Side: the value is of the wrong kind!",
		`{"day":"unfinished"}`: "Day: the date is not complete!",
		`{"extra":"x"}`:        "Extra: the value is of the wrong kind!",
		`{"aside":{"items":[{"type":"gone","value":1}]}}`: "Aside: block 1: the type “gone” cannot be used here!",
	} {
		var change, values map[string]json.RawMessage
		_, _ = json.Unmarshal([]byte(storedTeaser), &values), json.Unmarshal([]byte(payload), &change)
		for name, value := range change {
			values[name] = value
		}
		all, _ := json.Marshal(values)
		err, got := streamfield.ValidatePayload(teaser{}, all), ""
		if err != nil {
			got = err.Error()
		}
		if streamfield.Unusable(err) {
			got += "!"
		}
		if got != want {
			t.Errorf("%s: %s, want %s", payload, got, want)
		}
	}
	if err := streamfield.ValidatePayload(teaser{}, json.RawMessage(`[1]`)); err == nil || streamfield.Unusable(err) {
		t.Errorf("a list in place of a struct, which a draft may have: %v", err)
	}
	for payload, want := range map[string]string{
		`{"event":"The parade","day":"2026-10-30"}`: "",
		`{"event":"The parade","day":"2020-10-30"}`: "The parade is over",
		`{"day":"2020-10-30"}`:                      "Event: it is required", // before any rule of its own
	} {
		if err := streamfield.ValidatePayload(countdown{}, json.RawMessage(payload)); want == "" && err != nil || want != "" && (err == nil || err.Error() != want) {
			t.Errorf("%s: %v, want %s", payload, err, want)
		}
	}
}

// Somebody still writes it: the preview shows what there is. The rule of the block itself decides whether it can be shown at all.
func TestHowManyChoicesInAStruct(t *testing.T) {
	setup(t)
	type some struct {
		boxed
		Sides []side `gotail:"min=1,max=1"`
		Free  []side
		Two   []level `gotail:"min=2"`
	}
	v := streamfield.DescribeBlock(some{})
	if !v.Fields[0].Required || v.Fields[1].Required || !v.Fields[2].Required || *v.Fields[0].Block.Max != 1 || v.Fields[1].Block.Max != nil {
		t.Errorf("the form has %+v", v.Fields)
	}
	for payload, want := range map[string]string{
		`{"sides":[],"two":[1,2]}`:               "Sides: it is required",
		`{"two":[1,2]}`:                          "Sides: it is required",
		`{"sides":["left","right"],"two":[1,2]}`: "Sides: at most 1 can be chosen",
		`{"sides":["left"],"two":[1]}`:           "Two: at least 2 have to be chosen",
		`{"sides":["left"],"two":[1,2]}`:         "",
	} {
		if err := streamfield.ValidatePayload(some{}, json.RawMessage(payload)); want == "" && err != nil || want != "" && (err == nil || err.Error() != want || streamfield.Unusable(err)) {
			t.Errorf("%s: %v, want %s", payload, err, want)
		}
	}
}

// card is for the inside of other blocks.
type card struct {
	Head   string
	Topics []side
	Aside  streamfield.Schema[asides]
}

func (card) Type() string { return "card" }

// What has to be filled in in an optional card is asked for only when there is one.
func TestAnOptionalBlockInAStruct(t *testing.T) {
	setup(t)
	type fixture struct {
		boxed
		Link  blocks.URLBlock
		Card  *card
		Video *blocks.EmbedBlock
		Seats *int
	}
	start := fixture{Link: blocks.URLBlock{Value: "/contact"}, Card: &card{Head: "Read more"}, Video: &blocks.EmbedBlock{URL: "https://vimeo.com/1"}}
	for payload, want := range map[string]string{
		`{"link":"/contact","card":{"head":"","topics":[],"aside":{"items":[]}}}`:          "<nil>, no card, no video, no seats",
		`{"link":"/contact","card":{"head":"Read more","topics":[],"aside":{"items":[]}}}`: "<nil>, no card, no video, no seats", // as it starts
		`{"link":"/contact","card":{"head":"Read this","topics":[]}}`:                      "<nil>, Read this, no video, no seats",
		`{"link":"/contact","card":{"head":"","topics":["left"]}}`:                         "Card: Head: it is required, a card without a head, no video, no seats",
		`{"link":"/contact","video":"https://vimeo.com/1","seats":0}`:                      "<nil>, no card, https://vimeo.com/1, 0",
		`{"link":"","video":"","seats":null}`:                                              "Link: it is required, no card, no video, no seats",
	} {
		b, err := streamfield.Decode(start, json.RawMessage(payload))
		if err != nil {
			t.Fatal(err)
		}
		read, has := b.(*fixture), []string{"no card", "no video", "no seats"}
		if read.Card != nil {
			has[0] = cmp.Or(read.Card.Head, "a card without a head")
		}
		if read.Video != nil {
			has[1] = read.Video.URL
		}
		if read.Seats != nil {
			has[2] = fmt.Sprint(*read.Seats)
		}
		if got := fmt.Sprint(streamfield.ValidatePayload(start, json.RawMessage(payload)), ", ", strings.Join(has, ", ")); got != want {
			t.Errorf("%s: %s, want %s", payload, got, want)
		}

		// The admin stores it, and one day a new block starts with another card.
		stored, _ := streamfield.Inside(start, json.RawMessage(payload), streamfield.FlatPayload)
		later := start
		later.Card = &card{Head: "Learn more"}
		if b, err = streamfield.Decode(later, stored); err != nil || (b.(*fixture).Card != nil) != (read.Card != nil) {
			t.Errorf("%s is stored as %s, which is %+v with another start, %v", payload, stored, b.(*fixture).Card, err)
		}
	}
	for _, f := range streamfield.DescribeBlock(start).Fields {
		if want := f.Name == "card" || f.Name == "video"; f.Optional != want {
			t.Errorf("%s may be missing: %v", f.Name, f.Optional)
		}
	}
}

// sailing is a block with JSON of its own, which knows no empty one.
type sailing struct{ Day time.Time }

func (sailing) Type() string { return "sailing" }
func (s *sailing) UnmarshalJSON(data []byte) (err error) {
	s.Day, err = time.Parse(`"2 January 2006"`, string(data))
	return err
}

// The link is a new field, and blocks from before have none.
func TestAStartIsOnlyForNewBlocks(t *testing.T) {
	setup(t)
	type fixture struct {
		boxed
		Text string
		Link blocks.URLBlock
		Note blocks.CharBlock
		Year blocks.IntegerBlock
		Card card
		Next sailing
	}
	start := fixture{Text: "More", Link: blocks.URLBlock{Value: "/contact"}, Note: blocks.CharBlock{Value: "New", MaxLength: 5}, Year: blocks.IntegerBlock{Value: new(int64(2026))}, Card: card{Head: "Read more"}}
	for _, payload := range []string{`{"text":"One"}`, `{"text":"One","link":null,"note":"","year":null,"card":null,"next":null}`} {
		b, err := streamfield.Decode(start, json.RawMessage(payload))
		if want := (fixture{Text: "One", Note: blocks.CharBlock{MaxLength: 5}}); err != nil || !reflect.DeepEqual(*b.(*fixture), want) {
			t.Errorf("%s is read as %+v, %v", payload, b, err)
		}
	}
}

// season is this year or the next one, and the program runs for a long time.
type season int

var seasons = []season{2026, 2027}

func (season) Choices() []season { return seasons }

func TestChoicesThatChangeWhileTheProgramRuns(t *testing.T) {
	setup(t)
	type fixture struct {
		boxed
		Season season
	}
	offered := func() string { return fmt.Sprint(streamfield.DescribeBlock(fixture{}).Fields[0].Block.Options) }
	before := offered()
	defer func() { seasons = []season{2026, 2027} }()
	seasons = []season{2027, 2028}
	if before != "[{2026 2026} {2027 2027}]" || offered() != "[{2027 2027} {2028 2028}]" {
		t.Errorf("a block offers %s, and later %s", before, offered())
	}
}

type mark uint8

func (mark) Choices() []mark { return []mark{1, 2, 3} }

func TestAListOfSmallNumbersInAStruct(t *testing.T) {
	setup(t)
	type school struct {
		boxed
		Best  mark
		Marks []mark
	}
	stored, err := streamfield.Encode(school{Best: 1, Marks: []mark{1, 3}})
	if err != nil || string(stored) != `{"best":1,"marks":[1,3]}` {
		t.Errorf("it is stored as %s, %v", stored, err)
	}
	if err := streamfield.ValidatePayload(school{}, stored); err != nil {
		t.Errorf("the editor cannot save it: %v", err)
	}
	if b, err := streamfield.Decode(school{}, stored); err != nil || fmt.Sprint(b.(*school).Marks) != "[1 3]" {
		t.Errorf("it is read as %+v, %v", b, err)
	}
}

type deck uint8

func (deck) Choices() []deck { return []deck{0, 1, 2} }

// Code may add a block without choosing anything. In the admin nothing is chosen then, and not 0, unless that is one of the choices.
func TestAMenuOfNumbersInWhichNothingIsChosen(t *testing.T) {
	setup(t)
	type cabin struct {
		boxed
		Mark  mark
		Level *level
		Side  side
		Deck  deck
	}
	stored, err := streamfield.Encode(cabin{})
	if want := `{"deck":0,"mark":"","side":""}`; err != nil || string(stored) != want {
		t.Errorf("it is stored as %s, %v, want %s", stored, err, want)
	}
	if b, err := streamfield.Decode(cabin{}, stored); err != nil || *b.(*cabin) != (cabin{}) {
		t.Errorf("it is read as %+v, %v", b, err)
	}
}

// grade has a text of its own in JSON, as the generators of such types write it.
type grade int

func (grade) Choices() []grade               { return []grade{1, 2} }
func (g grade) MarshalText() ([]byte, error) { return []byte([]string{"none", "poor", "good"}[g]), nil }
func (g *grade) UnmarshalText(text []byte) error {
	*g = grade(slices.Index([]string{"none", "poor", "good"}, string(text)))
	if *g < 0 {
		return fmt.Errorf("%s is no grade", text)
	}
	return nil
}

func TestAMenuInAStructWhoseTypeHasAJSONOfItsOwn(t *testing.T) {
	setup(t)
	type school struct {
		boxed
		Best   grade
		Worst  *grade
		Grades []grade
	}
	stored, err := streamfield.Encode(school{Best: 2, Worst: new(grade(1)), Grades: []grade{1, 2}})
	if want := `{"best":2,"grades":[1,2],"worst":1}`; err != nil || string(stored) != want { // as the menu has them
		t.Errorf("it is stored as %s, %v, want %s", stored, err, want)
	}
	for _, payload := range []string{string(stored), `{"best":"2","grades":["1","2"],"worst":"1"}`, `{"best":"good","grades":["poor","good"],"worst":"poor"}`} {
		if err := streamfield.ValidatePayload(school{}, json.RawMessage(payload)); err != nil {
			t.Errorf("%s is refused: %v", payload, err)
		}
		if b, err := streamfield.Decode(school{}, json.RawMessage(payload)); err != nil || b.(*school).Best != 2 || *b.(*school).Worst != 1 || !slices.Equal(b.(*school).Grades, []grade{1, 2}) {
			t.Errorf("%s is read as %+v, %v", payload, b, err)
		}
	}
}

func TestAPreviewOfAnUnfinishedStruct(t *testing.T) {
	setup(t)
	for given, want := range map[string]string{
		`{"title":"One","link":"javascript:x","side":"top","photo":0,"unknown":1}`:        `{"photo":0,"side":"top","title":"One","unknown":1}`,
		`{"aside":{"items":[{"type":"url","value":"news"},{"type":"char","value":"a"}]}}`: `{"aside":{"items":[{"type":"char","value":"a"}]}}`,
	} {
		if part, ok := streamfield.ValidPart(teaser{}, json.RawMessage(given)); !ok || string(part) != want {
			t.Errorf("%s shows %s, %v", given, part, ok)
		}
	}
	if _, ok := streamfield.ValidPart(countdown{}, json.RawMessage(`{"event":"The parade"}`)); ok {
		t.Error("a countdown without a day is shown, though the block refuses it")
	}
	// The headline was the title before. It is too long, and does not become the new title.
	type reused struct {
		boxed
		Headline string `gorm:"size:5" gotail:"was=title"`
		Title    string
	}
	part, _ := streamfield.ValidPart(reused{}, json.RawMessage(`{"headline":"The Marie","title":"A ship"}`))
	if b, err := streamfield.Decode(reused{}, part); err != nil || *b.(*reused) != (reused{Title: "A ship"}) {
		t.Errorf("with a headline that is too long it shows %+v, %v", b, err)
	}
}

// An older version of the program may have stored it.
func TestAStructReadsWhatWasThereBefore(t *testing.T) {
	setup(t)
	type renamed struct {
		boxed
		Headline string `gotail:"was=title"`
		DaysLeft int
	}
	for stored, want := range map[string]string{
		`{"title":"One","days_left":2}`:                  `{"days_left":2,"headline":"One"}`,
		`{"title":"One","headline":"Two"}`:               `{"headline":"Two"}`,
		`{"headline":{"value":"One"},"days_left":2}`:     `{"days_left":2,"headline":"One"}`, // before a text was stored bare
		`{"headline":"One","days_left":2,"unknown":[1]}`: `{"headline":"One","days_left":2,"unknown":[1]}`,
		`{"Title":"One","DaysLeft":2}`:                   `{"days_left":2,"headline":"One"}`, // as Go names them, before v0.1.4
		`{"Headline":"One","daysLeft":2}`:                `{"days_left":2,"headline":"One"}`,
	} {
		if got := streamfield.FlatPayload(renamed{}, json.RawMessage(stored)); string(got) != want {
			t.Errorf("%s becomes %s, want %s", stored, got, want)
		}
	}
	type shorter struct {
		boxed
		Days int `gotail:"was=DaysLeft"`
	}
	if got := streamfield.FlatPayload(shorter{}, json.RawMessage(`{"days_left":2}`)); string(got) != `{"days":2}` {
		t.Errorf("a tag with the name in Go makes %s", got)
	}
	// Another field may have the old name by now.
	type reused struct {
		boxed
		Teaser  string `gotail:"was=summary"`
		Summary string
	}
	for stored, want := range map[string]string{
		`{"summary":"One"}`:                `{"teaser":"One"}`,
		`{"summary":"Two","teaser":"One"}`: `{"summary":"Two","teaser":"One"}`,
	} {
		if got := streamfield.FlatPayload(reused{}, json.RawMessage(stored)); string(got) != want {
			t.Errorf("%s becomes %s, want %s", stored, got, want)
		}
	}
	type chain struct {
		boxed
		Summary string  `gotail:"was=intro"`
		Teaser  *string `gotail:"was=summary"`
	}
	for range 50 { // the values of a map come in any order
		if got := streamfield.FlatPayload(chain{}, json.RawMessage(`{"intro":"Two","summary":"One"}`)); string(got) != `{"summary":"Two","teaser":"One"}` {
			t.Fatalf("two names that move on at once become %s", got)
		}
	}
	stored, _ := streamfield.Encode(chain{Summary: "Two"})
	if b, err := streamfield.Decode(chain{}, stored); err != nil || b.(*chain).Teaser != nil || b.(*chain).Summary != "Two" {
		t.Errorf("without a teaser, %s is read as %+v, %v", stored, b, err)
	}
	// The rest of a block is there when one of its fields cannot be read any more.
	if b, err := streamfield.Decode(renamed{}, json.RawMessage(`{"headline":"One","days_left":"two"}`)); err == nil || err.Error() != "Days Left: the value is not a whole number" || b.(*renamed).Headline != "One" {
		t.Errorf("with a field that cannot be read it is %+v, %v", b, err)
	}
	b, err := streamfield.Decode(renamed{}, json.RawMessage(`{"title":"One"}`))
	if err != nil || b.(*renamed).Headline != "One" {
		t.Errorf("it is read as %+v, %v", b, err)
	}
}

// There was one author before, the price was a decimal, and the day had a time.
func TestAFieldOfAStructGetsAnotherType(t *testing.T) {
	setup(t)
	type now struct {
		boxed
		Crew   []snippet.Ref[writer] `gotail:"was=by"`
		Lead   *snippet.Ref[writer]
		Album  []media.ImageRef
		Photo  *media.ImageRef
		Topics []side
		Levels []level
		Level  *level
		Price  *float64
		Year   *string
		Day    *time.Time `gotail:"date"`
		Ends   *time.Time
		Aside  streamfield.Schema[asides]
	}
	for stored, want := range map[string]string{
		`{"aside":"One\nTwo"}`: `{"aside":{"items":[{"type":"char","value":"One\nTwo"}]}}`,
		`{"aside":""}`:         `{"aside":""}`,
		`{"by":7,"album":5,"topics":"left","levels":2}`: `{"album":[5],"crew":[7],"levels":[2],"topics":["left"]}`,
		`{"by":0,"album":0}`:                            `{"album":[],"crew":[]}`,
		`{"by":null,"album":[5,6],"topics":{"values":["left"]},"levels":["2"],"level":""}`:                    `{"album":[5,6],"crew":null,"level":"","levels":[2],"topics":["left"]}`,
		`{"lead":7,"price":"4.50","year":2026,"level":"3"}`:                                                   `{"lead":7,"level":3,"price":4.50,"year":"2026"}`,
		`{"day":"2026-10-30T19:30:00","ends":"2026-10-30"}`:                                                   `{"day":"2026-10-30","ends":"2026-10-30T00:00:00"}`,
		`{"lead":[7,8],"level":["3","1"]}`:                                                                    `{"lead":7,"level":3}`,
		`{"lead":{"snippet_type":"writers","snippet_id":7},"crew":{"snippet_type":"writers","snippet_id":7}}`: `{"crew":null,"lead":null}`, // from before v0.1.6
		`{"lead":[],"level":[]}`:                                                                              `{"lead":null,"level":null}`,
		`{"photo":{"image_id":5},"album":{"ids":[5,6]}}`:                                                      `{"album":[5,6],"photo":5}`, // the field was a block of GoTail, in JSON that the project wrote itself
		`{"photo":{"image_id":null},"album":{"ids":null}}`:                                                    `{"album":null,"photo":null}`,
	} {
		got := streamfield.FlatPayload(now{}, json.RawMessage(stored))
		if err := streamfield.ValidatePayload(now{}, got); string(got) != want || err != nil {
			t.Errorf("%s becomes\n%s, %v, want\n%s", stored, got, err, want)
		}
	}
	b, err := streamfield.Decode(now{}, json.RawMessage(`{"by":7,"topics":"left","price":"4.50"}`))
	if want := (now{Crew: []snippet.Ref[writer]{7}, Topics: []side{"left"}, Price: new(4.5)}); err != nil || !reflect.DeepEqual(*b.(*now), want) {
		t.Errorf("it is read as %+v, %v", b, err)
	}
	if b, err := streamfield.Decode(now{}, json.RawMessage(`{"lead":[{"snippet_type":"writers","snippet_id":7}],"photo":{"image_id":5}}`)); err != nil || b.(*now).Lead != nil || *b.(*now).Photo != 5 {
		t.Errorf("with objects in place of IDs it is read as %+v, %v", b, err)
	}
	for _, wrong := range []string{`{"crew":["Ada"]}`, `{"price":"cheap"}`, `{"price":"1,5"}`, `{"levels":["high"]}`, `{"ends":"soon"}`} {
		if _, err := streamfield.Decode(now{}, json.RawMessage(wrong)); err == nil {
			t.Errorf("%s is no error", wrong)
		}
	}
}

type (
	matryoshka struct {
		boxed
		Inner streamfield.Schema[dolls]
	}
	dolls    struct{}
	mirror   struct{ In *mirrored }
	mirrored struct{ Out *mirror }
)

func (dolls) Blocks() []streamfield.Block {
	return []streamfield.Block{blocks.CharBlock{}, matryoshka{}}
}
func (matryoshka) Type() string { return "matryoshka" }
func (mirror) Type() string     { return "mirror" }
func (mirrored) Type() string   { return "mirrored" }

type listOf struct{}

var listed []streamfield.Block

func (listOf) Blocks() []streamfield.Block { return listed }

type namesake struct{ Text string }

func (namesake) Type() string { return "countdown" }

type wrongMeta struct{ boxed }

func (wrongMeta) Meta() string { return "Nice" }

type longQuote struct {
	blocks.BlockQuoteBlock
	Colour side
}

func (longQuote) Type() string { return "long_quote" }

// The admin shows the JSON of ferryLines, and the form of ownForm is its own.
type (
	ferryLines struct{ Lines []ferryLine }
	ferryLine  struct {
		From, To string
		Captain  string `gotail:"nosearch"`
	}
	ownForm struct {
		Text string `gotail:"nosearch"`
	}
)

func (ferryLines) Type() string { return "ferry_lines" }
func (ownForm) Type() string    { return "own_form" }
func (ownForm) Describe() streamfield.BlockView {
	return streamfield.BlockView{Kind: "struct", Fields: []streamfield.BlockField{{Name: "text", Label: "Text", Kind: "text"}}}
}

type stops struct{}

func (stops) Blocks() []streamfield.Block { return []streamfield.Block{stop{}} }

type holdsStop struct{ Stops streamfield.Schema[stops] }

func (holdsStop) Type() string { return "struct.holds_stop" }

func TestAStructThatCannotWork(t *testing.T) {
	type twice struct {
		boxed
		Text  string
		Other string `json:"text"`
	}
	type badTag struct {
		boxed
		Text string `gotail:"required"`
	}
	type badChoice struct {
		boxed
		Side side
	}
	type withPhoto struct {
		boxed
		Photo media.ImageRef
	}
	type withBlock struct {
		boxed
		Photo *blocks.ImageChooserBlock
	}
	type withAlbum struct {
		boxed
		Album []media.ImageRef
	}
	type badLink struct {
		boxed
		To page.Ref[string]
	}
	for want, list := range map[string][]streamfield.Block{
		`the fields Text and Other are both stored as "text"`:                                                         {twice{}},
		`GoTail does not know "required"`:                                                                             {badTag{}},
		`a new block cannot start with "top" in the field Side: “top” is not one of`:                                  {badChoice{Side: "top"}},
		`a new block cannot start with image 7 in the field Photo, which may not be`:                                  {withPhoto{Photo: 7}},
		`a new block cannot start with image 8 in the field Album, which may not be`:                                  {withAlbum{Album: []media.ImageRef{8, 9}}},
		`the field To cannot be a page.Ref[string]`:                                                                   {badLink{}},
		`matryoshka can be put inside of itself`:                                                                      {matryoshka{}},
		`mirror can be put inside of itself`:                                                                          {mirror{}},
		`have both the Type() "countdown"`:                                                                            {countdown{}, namesake{}},
		`the method Meta has to be func() streamfield.BlockMeta`:                                                      {wrongMeta{}},
		`the form of blocks_test.longQuote is that of "block_quote", which is an`:                                     {longQuote{}},
		`the field Photo is a blocks.ImageChooserBlock, which a template cannot show there: make it a media.ImageRef`: {withBlock{}},
		`the field Lines.Captain has the tag gotail:"nosearch", which does nothing`:                                   {ferryLines{}},
		`the field Text has the tag gotail:"nosearch", which does nothing`:                                            {ownForm{}},
		`has nil in it`: {nil},
	} {
		t.Run(want, func(t *testing.T) {
			setup(t)
			defer func() {
				if said := fmt.Sprint(recover()); !strings.Contains(said, want) {
					t.Errorf("registering it says %q", said)
				}
			}()
			listed = list
			streamfield.Schema[listOf]{}.RegisterBlocks()
		})
	}
	setup(t)
	listed = []streamfield.Block{withAlbum{Album: []media.ImageRef{}}}
	streamfield.Schema[listOf]{}.RegisterBlocks()
	setup(t)
	listed = []streamfield.Block{countdown{Event: "The parade"}, blocks.CharBlock{MaxLength: 5}, holdsStop{}}
	streamfield.RegisterBlock(countdown{}) // which is not needed any more
	streamfield.Schema[listOf]{}.RegisterBlocks()
	streamfield.Schema[listOf]{}.RegisterBlocks()
	streamfield.RegisterBlock(countdown{})
	if _, ok := streamfield.LookupBlock("struct.stop"); !ok {
		t.Error("a block inside of another is not registered")
	}
}

type album struct {
	First teaser
	More  *teaser
}

func (album) Type() string { return "album" }

func TestTheListsInsideKnowWhereTheyAre(t *testing.T) {
	setup(t)
	type place struct{}
	seen := ""
	ctx := streamfield.WithResolvers(context.WithValue(context.Background(), place{}, "here"), streamfield.Resolvers{Block: func(ctx context.Context, b streamfield.Block) (template.HTML, bool, error) {
		if own, ok := b.(*album); ok {
			return own.First.Aside.HTML() + own.More.Aside.HTML(), true, nil
		}
		seen += fmt.Sprint(ctx.Value(place{}), " ")
		return "", false, nil
	}})
	if out, err := streamfield.Render(ctx, album{First: fullTeaser(), More: new(fullTeaser())}); err != nil || out != "HiHi" || seen != "here here " {
		t.Errorf("it shows %q, %v, and the lists are %q", out, err, seen)
	}
}

func TestAStructOnThePage(t *testing.T) {
	setup(t)
	var got streamfield.Block
	ctx := streamfield.WithResolvers(context.Background(), streamfield.Resolvers{Block: func(ctx context.Context, b streamfield.Block) (template.HTML, bool, error) {
		if own, ok := b.(*teaser); ok {
			got = own
			return "<b>" + own.Aside.HTML() + "</b>", true, nil
		}
		return "", false, nil
	}})
	for _, b := range []streamfield.Block{fullTeaser(), new(fullTeaser())} {
		if out, err := streamfield.Render(ctx, b); err != nil || out != "<b>Hi</b>" || got == nil {
			t.Errorf("it shows %s, %v", out, err)
		}
	}
	if _, err := streamfield.Render(ctx, countdown{}); err == nil || !strings.Contains(err.Error(), "neither a method TemplatePath nor RenderPublic") {
		t.Errorf("a block that says nowhere how it looks: %v", err)
	}
}
