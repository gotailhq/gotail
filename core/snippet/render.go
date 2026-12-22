package snippet

import (
	"html"
	"html/template"
	"reflect"
	"strings"
)

// RenderHTML renders a snippet's non-empty string fields as escaped inline HTML, the
// first one in <strong>.
func RenderHTML(inst any) template.HTML {
	v := reflect.ValueOf(inst)
	if v.Kind() == reflect.Pointer {
		v = v.Elem()
	}
	var parts []string
	for i := 0; i < v.NumField(); i++ {
		f := v.Type().Field(i)
		if !f.IsExported() || f.Anonymous || f.Name == "ID" {
			continue
		}
		fv := v.Field(i)
		if fv.Kind() != reflect.String {
			continue
		}
		s := html.EscapeString(fv.String())
		if s == "" {
			continue
		}
		if len(parts) == 0 {
			parts = append(parts, "<strong>"+s+"</strong>")
		} else {
			parts = append(parts, s)
		}
	}
	if len(parts) == 0 {
		return ""
	}
	return template.HTML(`<span class="snippet">` + strings.Join(parts, " · ") + `</span>`)
}
