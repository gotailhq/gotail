package main

import (
	"gotail/core/page"
)

// defaultPage is the built-in page type used by `gotail runserver` when an
// application has not registered any of its own. It stores a plain-text body.
type defaultPage struct {
	page.BasePage `gorm:"embedded"`
	Body          string `json:"body" gorm:"type:text"`
}

func (p defaultPage) ContentType() string          { return "gotail.DefaultPage" }
func (p defaultPage) AllowedParentTypes() []string { return nil }
func (p defaultPage) AllowedChildTypes() []string  { return nil }

// Pointer receiver: GetBasePage must return the real embedded BasePage so
// GORM's Create writes the ID onto it.
func (p *defaultPage) GetBasePage() *page.BasePage { return &p.BasePage }

// TemplatePath points at the starter template written by `gotail runserver`.
func (p defaultPage) TemplatePath() string { return "templates/default_page.html" }

// defaultPageTemplateHTML is the starter template for the built-in page type;
// it is executed with the page as data, so {{ }} actions like {{.Title}} work.
const defaultPageTemplateHTML = `<html>
<head><title>{{.Title}}</title></head>
<body>
<h1>{{.Title}}</h1>
<p>{{.Body}}</p>
</body>
</html>
`
