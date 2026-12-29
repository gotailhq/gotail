package admin

import (
	"maps"
	"reflect"
	"strconv"
	"strings"

	"gotail.org/core/page"
	"gotail.org/core/streamfield"
	"gotail.org/internal/formfield"
)

// The tabs of the page editor.
const (
	contentTab = "Content"
	promoteTab = "Promote"
)

// pageFormFields builds the edit form. Panels declared for a tab (page.Editable and
// page.Promotable) lay it out completely. A tab without panels keeps its default fields,
// minus those the other tab's panels took.
func pageFormFields(p page.PageInterface) []FieldView {
	contentPanels, promotePanels := page.EditPanels(p)
	base := p.GetBasePage()

	fields := modelFields(p)
	byName := map[string]FieldView{}
	for _, f := range fields {
		byName[f.Name] = f.FieldView
		byName[f.GoName] = f.FieldView
	}

	// Both tabs are read first: a default tab leaves out what the other one placed.
	placed := map[string]bool{}
	for _, panels := range [][]page.FieldGroup{contentPanels, promotePanels} {
		for _, g := range panels {
			for _, name := range g.Fields {
				canonical, _ := page.FieldName(p, name)
				placed[canonical] = true
			}
		}
	}
	renderPanels := func(tab string, panels []page.FieldGroup) []FieldView {
		var out []FieldView
		for _, g := range panels {
			for _, name := range g.Fields {
				canonical, _ := page.FieldName(p, name)
				fv, ok := byName[name]
				if !ok {
					fv, ok = frameworkField(canonical, base)
				}
				if ok {
					fv.Tab, fv.Group = tab, g.Title
					out = append(out, fv)
				}
			}
		}
		return out
	}

	content := renderPanels(contentTab, contentPanels)
	if !placed["title"] {
		title, _ := frameworkField("title", base)
		title.Tab = contentTab
		content = append([]FieldView{title}, content...)
	}
	if len(contentPanels) == 0 { // every field that is not on the other tab
		for _, f := range fields {
			if !placed[f.Name] {
				f.Tab = contentTab
				content = append(content, f.FieldView)
			}
		}
	}

	promote := renderPanels(promoteTab, promotePanels)
	if len(promotePanels) == 0 { // the same the other way round
		for _, fv := range defaultPromoteFields(base) {
			if !placed[fv.Name] {
				fv.Tab = promoteTab
				promote = append(promote, fv)
			}
		}
	}
	return append(content, promote...)
}

// bindDraft is setFields for a page, whose blocks may be unfinished: publishing asks for the rest. It
// asks at once for a field that this has taken out of the form, because publishing looks only there.
func bindDraft(p page.PageInterface, vals map[string]string) error {
	if err := setFields(p, vals, nil, toDraft); err != nil {
		return err
	}
	hidden := maps.Clone(vals)
	for _, f := range pageFormFields(p) {
		delete(hidden, f.Name)
	}
	return setFields(p, hidden, nil, toPublish)
}

// dropUnfinished takes the blocks out of p that are not finished, for a preview. Fields that are not
// in the form are filled by the project's own code, and stay as visitors get them.
func dropUnfinished(p page.PageInterface) {
	v, inForm := reflect.ValueOf(p).Elem(), map[string]bool{}
	for _, f := range pageFormFields(p) {
		inForm[f.Name] = true
	}
	for _, f := range formfield.Of(v.Type()) {
		field := reflect.Indirect(v.FieldByIndex(f.Index))
		if !inForm[formfield.Name(f)] || !field.IsValid() {
			continue
		}
		if s, ok := field.Addr().Interface().(streamfield.Unfinished); ok {
			s.KeepValid()
		}
	}
}

// defaultPromoteFields is the Promote tab of a type that declares no panels for it.
func defaultPromoteFields(base *page.BasePage) []FieldView {
	var out []FieldView
	for _, name := range []string{
		"slug", "meta_title", "meta_description", "og_title", "og_description",
		"og_image_id", "canonical_url", "no_index",
	} {
		if fv, ok := frameworkField(name, base); ok {
			out = append(out, fv)
		}
	}
	return out
}

// frameworkField builds a field that every page has, or returns false for another name.
func frameworkField(name string, base *page.BasePage) (FieldView, bool) {
	switch name {
	case "title":
		return FieldView{Name: "title", Label: "Title", Kind: "text", Value: base.Title, Required: true}, true
	case "slug":
		return FieldView{Name: "slug", Label: "Slug", Kind: "text", Value: base.Slug, HelpText: "Lowercase letters, digits, hyphens and underscores.", Required: true}, true
	case "meta_title":
		return FieldView{Name: "meta_title", Label: "SEO title", Kind: "text", Value: base.MetaTitle, HelpText: "Shown in search results. Empty uses the page title."}, true
	case "meta_description":
		return FieldView{Name: "meta_description", Label: "SEO description", Kind: "textarea", Value: base.MetaDescription, HelpText: "The line under the title in search results."}, true
	case "og_title":
		return FieldView{Name: "og_title", Label: "Social title", Kind: "text", Value: base.OGTitle, HelpText: "Shown when the page is shared. Empty uses the SEO title."}, true
	case "og_description":
		return FieldView{Name: "og_description", Label: "Social description", Kind: "textarea", Value: base.OGDescription, HelpText: "Shown when the page is shared. Empty uses the SEO description."}, true
	case "og_image_id":
		return FieldView{Name: "og_image_id", Label: "Social image", Kind: "image", Value: idValue(base.OGImageID),
			HelpText: "Shown when the page is shared.", Formats: formfield.Photos}, true
	case "canonical_url":
		return FieldView{Name: "canonical_url", Label: "Canonical URL", Kind: "text", Value: base.CanonicalURL, HelpText: "The address search engines should credit. Empty uses this page's own URL."}, true
	case "no_index":
		return FieldView{Name: "no_index", Label: "Hide from search engines", Kind: "checkbox", Value: strconv.FormatBool(base.NoIndex), Checked: base.NoIndex, HelpText: "Keeps the page out of search results and out of sitemap.xml."}, true
	}
	return FieldView{}, false
}

// applyBaseFields writes the title, URL and SEO fields from submitted values. A missing
// key is left alone, so that a partial form or an old revision cannot empty a field. A
// field added to frameworkField has to be added here too, or it silently does not save.
func applyBaseFields(b *page.BasePage, vals map[string]string) {
	if v, ok := vals["title"]; ok {
		b.Title = strings.TrimSpace(v)
	}
	if v, ok := vals["slug"]; ok {
		b.Slug = strings.TrimSpace(v)
	}
	if v, ok := vals["meta_title"]; ok {
		b.MetaTitle = v
	}
	if v, ok := vals["meta_description"]; ok {
		b.MetaDescription = v
	}
	if v, ok := vals["og_title"]; ok {
		b.OGTitle = v
	}
	if v, ok := vals["og_description"]; ok {
		b.OGDescription = v
	}
	if v, ok := vals["canonical_url"]; ok {
		b.CanonicalURL = strings.TrimSpace(v)
	}
	if v, ok := vals["no_index"]; ok {
		b.NoIndex = ticked(v)
	}
	if v, ok := vals["og_image_id"]; ok {
		b.OGImageID = optionalID(v)
	}
}
