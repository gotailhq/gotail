package main

import (
	"embed"
	"strconv"
	"time"

	"gotail.org"
	"gotail.org/core/media"
	"gotail.org/core/page"
	"gotail.org/core/search"
	"gotail.org/core/snippet"
	"gotail.org/core/streamfield"
	"gotail.org/core/streamfield/blocks"
)

// The newspaper of the tutorial, with sections, a search page, and a menu on every page.
//
//go:embed templates
var files embed.FS

type HomePage struct {
	page.BasePage `gorm:"embedded"`
}

func (HomePage) ContentType() string          { return "models.HomePage" }
func (HomePage) TemplatePath() string         { return "templates/home_page.html" }
func (HomePage) AllowedParentTypes() []string { return nil }
func (HomePage) AllowedChildTypes() []string  { return nil }

func (p HomePage) GetContext(request *gotail.Request) (any, error) {
	context := struct {
		HomePage
		Latest []Story
	}{HomePage: p}
	return context, request.DB().Where("live").Order("featured DESC, date DESC").Limit(6).Find(&context.Latest).Error
}

type Section struct {
	page.BasePage `gorm:"embedded"`

	Intro string `json:"intro"`
}

func (Section) ContentType() string          { return "models.Section" }
func (Section) TemplatePath() string         { return "templates/section.html" }
func (Section) AllowedParentTypes() []string { return nil }
func (Section) AllowedChildTypes() []string  { return nil }

const cards = 24

// GetContext is the list with page numbers of guides/request.md, for one section.
func (s Section) GetContext(request *gotail.Request) (any, error) {
	number, _ := strconv.Atoi(request.HTTP().FormValue("page"))
	number = max(number, 1)
	context := struct {
		Section
		Stories []Story
		Older   int
	}{Section: s}
	err := request.DB().Where("live AND path LIKE ?", string(s.Path)+".%").Order("date DESC, id DESC").
		Offset((number - 1) * cards).Limit(cards + 1).Find(&context.Stories).Error
	if len(context.Stories) > cards {
		context.Stories, context.Older = context.Stories[:cards], number+1
	}
	return context, err
}

type SearchPage struct {
	page.BasePage `gorm:"embedded"`
}

func (SearchPage) ContentType() string          { return "models.SearchPage" }
func (SearchPage) TemplatePath() string         { return "templates/search.html" }
func (SearchPage) AllowedParentTypes() []string { return nil }
func (SearchPage) AllowedChildTypes() []string  { return page.NoTypes }

// GetContext is the one of guides/code.md.
func (s SearchPage) GetContext(request *gotail.Request) (any, error) {
	visit := request.HTTP()
	context := struct {
		SearchPage
		Words string
		Found []search.SearchResult
	}{SearchPage: s, Words: visit.FormValue("q")}
	var err error
	context.Found, err = gotail.GetApp().Search().Search(visit.Context(), context.Words, search.SearchOptions{ContentTypes: []string{"models.Story"}, Live: true, Limit: 20})
	return context, err
}

type Author struct {
	ID       uint            `gorm:"primarykey"`
	Name     string          `json:"name"`
	Bio      *string         `json:"bio"`
	Portrait *media.ImageRef `json:"portrait"`
}

func (Author) TableName() string   { return "authors" }
func (Author) DisplayName() string { return "Authors" }

type Story struct {
	page.BasePage `gorm:"embedded"`

	Summary  string                        `json:"summary"`
	Author   snippet.Ref[Author]           `json:"author"`
	Cover    media.ImageRef                `json:"cover"`
	Date     time.Time                     `json:"date" gotail:"date"`
	Featured bool                          `json:"featured"`
	Body     streamfield.Schema[StoryBody] `json:"body"`
}

func (Story) ContentType() string          { return "models.Story" }
func (Story) TemplatePath() string         { return "templates/story.html" }
func (Story) AllowedParentTypes() []string { return nil }
func (Story) AllowedChildTypes() []string  { return nil }

type StoryBody struct{}

func (StoryBody) Blocks() []streamfield.Block {
	return []streamfield.Block{blocks.RichTextBlock{}, blocks.ImageChooserBlock{}, blocks.BlockQuoteBlock{}, factBox}
}

var factBox = blocks.RegisterStructBlock("fact_box",
	blocks.StructField{Name: "title", Block: blocks.CharBlock{}},
	blocks.StructField{Name: "text", Block: blocks.TextBlock{}},
	blocks.StructField{Name: "important", Block: blocks.BooleanBlock{}},
)
