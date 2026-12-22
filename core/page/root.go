package page

// RootPageContentType is the content type of the abstract tree root.
const RootPageContentType = "root.RootPage"

// RootPage is the abstract page at the top of the tree. It is never served.
type RootPage struct {
	BasePage `gorm:"embedded"`
}

func (RootPage) ContentType() string            { return RootPageContentType }
func (p RootPage) AllowedParentTypes() []string { return nil }
func (p RootPage) AllowedChildTypes() []string  { return nil } // any type may be a top-level page
func (RootPage) TemplatePath() string           { return "" }
