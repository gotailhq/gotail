package page

// RootPageContentType is the content type of the abstract tree root.
const RootPageContentType = "root.RootPage"

// RootPage is the abstract tree root: an invisible container that anchors all
// page paths. It has no template and is never served or shown in the admin;
// its children are the top-level pages, each of which can be a Site's root
// page (serving / for that site).
type RootPage struct {
	BasePage `gorm:"embedded"`
}

func (RootPage) ContentType() string            { return RootPageContentType }
func (p RootPage) AllowedParentTypes() []string { return nil }
func (p RootPage) AllowedChildTypes() []string  { return nil } // any type may be a top-level page
func (p *RootPage) GetBasePage() *BasePage      { return &p.BasePage }
func (RootPage) TemplatePath() string           { return "" }
