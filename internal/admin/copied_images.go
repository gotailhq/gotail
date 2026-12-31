package admin

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"golang.org/x/net/html"

	"gotail.org/core/media"
	"gotail.org/core/page"
	"gotail.org/core/richtext"
	"gotail.org/core/streamfield"
	"gotail.org/internal/formfield"
	"gotail.org/internal/trash"
)

// Somebody copies a passage from the site into another text, and its pictures come along with the addresses of their files. Those of
// the copies go when the picture is deleted, and a storage with addresses of its own does not have them back with it.

// referToImages lets the texts that are new in vals refer to the images whose addresses they have, as if they had been chosen.
func (s *Server) referToImages(r *http.Request, model any, vals map[string]string) {
	v := reflect.Indirect(reflect.ValueOf(model))
	for _, f := range formfield.Of(v.Type()) {
		name := formfield.Name(f)
		text, old := vals[name], valueText(f, v.FieldByIndex(f.Index))
		if text == old || !strings.Contains(text, "img") {
			continue
		}
		switch controlOf(f) {
		case kindRichText:
			vals[name] = s.withReferences(r, text)
		case kindStream:
			stream := reflect.New(baseType(f.Type)).Interface()
			blocks, ok := stream.(interface {
				Rewrite(streamfield.CanonicaliseFunc)
			})
			if !ok || json.Unmarshal([]byte(text), stream) != nil {
				continue
			}
			blocks.Rewrite(changeTexts(old, func(text string, _ streamfield.Features) string { return s.withReferences(r, text) }))
			if changed, err := json.Marshal(stream); err == nil {
				vals[name] = string(changed)
			}
		}
	}
}

func (s *Server) withReferences(r *http.Request, text string) string {
	var out strings.Builder
	isChanged := false
	tokens := html.NewTokenizer(strings.NewReader(text))
	for tokens.Next() != html.ErrorToken {
		raw := string(tokens.Raw())
		if tag := tokens.Token(); tag.Data == "img" && s.referToImage(r, &tag) {
			raw, isChanged = tag.String(), true
		}
		out.WriteString(raw)
	}
	out.Write(tokens.Raw())
	if !isChanged {
		return text
	}
	// The rich text editor of a project may know no references, and would lose the picture.
	isKnown := false
	image := func(context.Context, uint, string) (streamfield.Rendition, error) {
		isKnown = true
		return streamfield.Rendition{}, nil
	}
	if _, err := richtext.HTML(streamfield.WithResolvers(r.Context(), streamfield.Resolvers{Media: image}), out.String()); err != nil || !isKnown {
		return text
	}
	return out.String()
}

const widestInText = 1600 // as in internal/site

// referToImage changes an <img> with the address of an image of the library, or of one of its copies.
func (s *Server) referToImage(r *http.Request, tag *html.Token) bool {
	has := map[string]string{}
	for _, a := range tag.Attr {
		has[a.Key] = a.Val
	}
	img, file := s.imageAt(r, has["src"])
	if img == nil {
		return false
	}
	// The site writes the same alt text by itself, and another size: that of the file in this text. What was smaller stays as narrow as it was.
	bySite := map[string]string{"alt": img.AltText}
	if has["width"] == strconv.Itoa(file.Width) && has["height"] == strconv.Itoa(file.Height) {
		bySite["height"] = has["height"]
		if file.Width >= min(img.Width, widestInText) {
			bySite["width"] = has["width"]
		}
	}
	tag.Attr = slices.DeleteFunc(tag.Attr, func(a html.Attribute) bool { value, known := bySite[a.Key]; return known && value == a.Val })
	for i, a := range tag.Attr {
		if a.Key == "src" {
			tag.Attr[i].Val = fmt.Sprint("image:", img.ID)
		}
	}
	return true
}

// imageAt finds the image of the library that has a file at this address, or a copy, and the size of that file. It is nil without one.
func (s *Server) imageAt(r *http.Request, address string) (*media.Image, media.StoredRendition) {
	var file media.StoredRendition
	u, err := url.Parse(address)
	if err != nil {
		return nil, file
	}
	u.RawQuery, u.Fragment = "", ""
	folder := strings.TrimSuffix(s.Media.FileURL("image"), "image")
	path, isOurs := strings.CutPrefix(u.String(), folder)
	if !isOurs && s.isOurHost(r, u) {
		path, isOurs = strings.CutPrefix(u.EscapedPath(), folder)
	}
	if !isOurs {
		return nil, file
	}
	db := s.DB.WithContext(r.Context())
	err = db.Model(media.NewImage()).Select("id AS image_id", "width", "height").Where("file = ?", path).Limit(1).Scan(&file).Error
	if err == nil && file.ImageID == 0 {
		err = db.Where("file = ?", path).Limit(1).Find(&file).Error
	}
	if err == nil && file.ImageID == 0 { // or it had that file before
		err = db.Model(&media.FormerFile{}).Select("object_id AS image_id", "width", "height").Where("file = ? AND kind = ?", path, trash.Image).
			Order("id DESC").Limit(1).Scan(&file).Error
	}
	if err != nil || file.ImageID == 0 {
		return nil, file
	}
	img, err := s.Media.GetImage(r.Context(), file.ImageID)
	if err != nil {
		return nil, file
	}
	return img, file
}

func (s *Server) isOurHost(r *http.Request, u *url.URL) bool {
	if base, err := url.Parse(s.Pages.BaseURL()); u.Host == r.Host || err == nil && u.Host == base.Host {
		return true
	}
	sites, err := s.Pages.ListSites(r.Context())
	return err == nil && slices.ContainsFunc(sites, func(site page.Site) bool { return strings.EqualFold(site.Hostname, u.Hostname()) })
}
