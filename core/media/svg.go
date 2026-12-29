package media

import (
	"bytes"
	"cmp"
	"encoding/binary"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"

	"gotail.org/internal/refusal"
)

const (
	svgFormat = "svg+xml" // as in image/svg+xml
	svgSpace  = "http://www.w3.org/2000/svg"
	htmlSpace = "http://www.w3.org/1999/xhtml"
)

// isSVG reports whether i is an SVG. Such a picture is sharp in every size and is always shown whole, so there are no copies of it.
func (i *Image) isSVG() bool { return i.MimeType == "image/"+svgFormat }

// drawn takes the place of a copy of an SVG: its own file, in the size that spec asks for.
func (i *Image) drawn(spec string) (*StoredRendition, error) {
	filters, err := ParseFilter(spec)
	if err != nil {
		return nil, err
	}
	if i.Width <= 0 || i.Height <= 0 { // stored by code
		filters = nil
	}
	fr := frameOf(i.Width, i.Height, nil, nil)
	for _, f := range filters {
		if f.Op == "fill" { // as large as there is room for all of it
			f.Op = "width"
			if float64(f.Height)/fr.h < float64(f.Width)/fr.w {
				f.Op = "height"
			}
		}
		fr, _, _ = fr.through(f)
	}
	return &StoredRendition{ImageID: i.ID, FilterSpec: spec, File: i.File, Width: int(fr.w), Height: int(fr.h)}, nil
}

// svgSize reads the size of an SVG, which is 0 for a file that is something else. It refuses an SVG that browsers do not show, and
// one that is more than a picture. Nothing runs in an <img>, but it would for somebody who opens the file by itself, if another
// server than GoTail sends it.
func svgSize(data []byte) (w, h int, err error) {
	text := fromUTF16(data)
	text = bytes.TrimPrefix(text, []byte("\ufeff"))
	d := xml.NewDecoder(bytes.NewReader(version11.ReplaceAll(text, []byte("${1}1.0"))))
	d.Entity = map[string]string{}
	d.CharsetReader = func(encoding string, file io.Reader) (io.Reader, error) {
		if encoding = strings.ToLower(encoding); !sameTags.MatchString(encoding) && encoding != "utf-16" { // some say so of a text that is in UTF-8
			return nil, errEncoding // a browser would read other tags than we do
		}
		return file, nil
	}
	damaged := func(err error) (int, int, error) {
		if errors.Is(err, errEncoding) || !utf8.Valid(text) {
			return 0, 0, refusal.New("This SVG is not in UTF-8. Save it with that encoding, and upload it again.")
		}
		return 0, 0, fmt.Errorf("%w (svg: %w)", refusal.New("The image is damaged and cannot be read."), err)
	}
	spaces := map[string]bool{"": true, "xmlns": true, "http://www.w3.org/XML/1998/namespace": true}
	extra, depth := "", 0 // what does not belong in a picture, and how many tags are open
	for {
		start := d.InputOffset()
		token, err := d.Token()
		switch {
		case err != nil && w == 0 && !bytes.Contains(text, []byte("<svg")):
			return 0, 0, nil
		case err == io.EOF && w > 0:
			return w, h, nil
		case err != nil:
			return damaged(err)
		}
		switch token := token.(type) {
		case xml.ProcInst:
			if token.Target == "xml" && start > 0 {
				return damaged(errors.New("the first line is not <?xml ...?>"))
			}
			if token.Target != "xml" && strings.HasPrefix(strings.ToLower(token.Target), "xml") {
				extra = "<?" + token.Target + "?>"
			}
		case xml.CharData:
			if depth == 0 && len(bytes.TrimSpace(token)) > 0 {
				if w == 0 {
					return 0, 0, nil
				}
				return damaged(errors.New("there is text after the drawing"))
			}
		case xml.EndElement:
			depth--
		case xml.Directive:
			if !svgDoctype.Match(token) {
				extra = "<!DOCTYPE>"
			}
			for _, e := range svgEntity.FindAllSubmatch(token, -1) {
				if name := string(e[1]); d.Entity[name] == "" { // the first one counts
					d.Entity[name] = string(e[2][1 : len(e[2])-1])
				}
			}
		case xml.StartElement:
			if w == 0 {
				if token.Name.Local != "svg" {
					return 0, 0, nil
				}
				if token.Name.Space != svgSpace {
					return 0, 0, lacks(`xmlns="` + svgSpace + `"`)
				}
				w, h = sizeOfTag(token)
			} else if depth == 0 {
				return damaged(errors.New("there is another drawing after the first"))
			}
			depth++
			if !isSpaced(text[start:d.InputOffset()]) {
				return damaged(fmt.Errorf("a space is missing between the attributes of <%s>", token.Name.Local))
			}
			names := []xml.Name{token.Name}
			for _, a := range token.Attr {
				if a.Name.Space == "xmlns" || a.Name.Local == "xmlns" {
					spaces[a.Value] = true
				}
				if slices.Contains(names[1:], a.Name) {
					return damaged(fmt.Errorf("%s is there twice in <%s>", a.Name.Local, token.Name.Local))
				}
				names = append(names, a.Name)
			}
			for _, name := range names {
				if !spaces[name.Space] { // it is still the prefix
					return 0, 0, lacks("xmlns:" + name.Space)
				}
			}
			extra = cmp.Or(extra, extraIn(token))
		}
		if extra != "" && w > 0 {
			return 0, 0, refusal.New("This SVG has something inside that does not belong in a picture (%s). Save it without that, or upload a PNG.", extra)
		}
	}
}

// isSpaced reports whether there is a space between the attributes of a tag. Go can read it without, and browsers cannot.
func isSpaced(tag []byte) bool {
	quote := byte(0)
	for i, c := range tag[:len(tag)-1] {
		if quote == 0 && (c == '"' || c == '\'') {
			quote = c
		} else if quote != 0 && c == quote {
			quote = 0
			if !bytes.ContainsRune([]byte(" \t\r\n/>"), rune(tag[i+1])) {
				return false
			}
		}
	}
	return true
}

// fromUTF16 is a file in UTF-8 if it was in UTF-16, which some drawing programs offer. That has a mark at the beginning.
func fromUTF16(data []byte) []byte {
	var order binary.ByteOrder = binary.LittleEndian
	if bytes.HasPrefix(data, []byte{0xFE, 0xFF}) {
		order = binary.BigEndian
	} else if !bytes.HasPrefix(data, []byte{0xFF, 0xFE}) {
		return data
	}
	letters := make([]uint16, len(data)/2)
	for i := range letters {
		letters[i] = order.Uint16(data[2*i:])
	}
	return []byte(string(utf16.Decode(letters)))
}

func lacks(what string) error {
	return refusal.New("Browsers do not show this SVG, because %s is missing in its first tag.", what)
}

var (
	// svgDoctype is what programs write above a drawing, at most with names for a few texts, as Adobe Illustrator does. There could
	// also be tags and attributes in it that nobody sees in the rest of the file.
	svgDoctype = regexp.MustCompile(`^DOCTYPE\s+[\w:.-]+(\s+(PUBLIC|SYSTEM)(\s+("[^"<>]*"|'[^'<>]*')){1,2})?\s*(\[(\s*<!ENTITY\s+[\w.-]+\s+("[^"<&%]*"|'[^'<&%]*')\s*>)*\s*\])?\s*$`)
	svgEntity  = regexp.MustCompile(`<!ENTITY\s+(\S+)\s+("[^"]*"|'[^']*')`)
	version11  = regexp.MustCompile(`^(\s*<\?xml\s+version\s*=\s*["'])1\.1`) // Go does not take it, browsers read it as 1.0
	// sameTags are encodings in which every byte of a tag is the same as in UTF-8.
	sameTags    = regexp.MustCompile(`^(utf-?8|(us-)?ascii|iso-8859-\d+|latin\d|(windows-|cp)125\d|koi8-[ru]|macintosh|gbk?(2312|18030)?|big5|euc-(jp|kr)|shift_jis)$`)
	errEncoding = errors.New("not in UTF-8")
	// htmlInSVG are the tags of HTML that a drawing can have: draw.io, Mermaid and Figma write labels and effects with them.
	htmlInSVG = setOf(`a abbr article aside b bdi bdo big blockquote body br caption center cite code col colgroup dd del dfn div dl dt em
		figcaption figure font footer h1 h2 h3 h4 h5 h6 head header hr html i img ins kbd label li main mark nav ol p pre q s samp section
		small span strike strong style sub sup table tbody td tfoot th thead time title tr tt u ul var wbr`)
	// programs are tags that run something, or bring another page into this one.
	programs = setOf("script iframe object embed")
	// addresses are attributes that say where something is. An animation can change them, with the last four.
	addresses = setOf("href src base from to by values")
	// harmless is what an address with data: can hold, also where it is not shown as a picture: a photo, a font, a color profile.
	harmless = regexp.MustCompile(`^\s*(image/(png|jpe?g|gif|webp|avif|bmp)|font/|application/((x-)?font|vnd\.ms-fontobject|vnd\.iccprofile))`)
)

func setOf(words string) map[string]bool {
	set := map[string]bool{}
	for _, word := range strings.Fields(words) {
		set[word] = true
	}
	return set
}

// extraIn is what a tag has that does not belong in a picture, or "".
func extraIn(tag xml.StartElement) string {
	name := strings.ToLower(tag.Name.Local)
	if programs[name] || tag.Name.Space == htmlSpace && !htmlInSVG[name] && !strings.Contains(name, "-") { // such a tag of a formula does nothing
		return "<" + tag.Name.Local + ">"
	}
	for _, a := range tag.Attr {
		attr, value := strings.ToLower(a.Name.Local), strings.ToLower(a.Value)
		if a.Name.Space == "" && strings.HasPrefix(attr, "on") {
			return a.Name.Local
		}
		if attr == "attributename" && strings.HasPrefix(strings.TrimSpace(value), "on") {
			return strings.TrimSpace(a.Value)
		}
		if !strings.Contains(value, ":") {
			continue
		}
		for _, part := range strings.Split(value, ";") { // an animation has several addresses
			scheme, content, isAddress := strings.Cut(part, ":")
			switch strings.Join(strings.FieldsFunc(scheme, isIgnored), "") {
			case "javascript", "vbscript":
				if isAddress {
					return "javascript:"
				}
			case "data":
				if isAddress && addresses[attr] && name != "image" && name != "feimage" && name != "img" && !harmless.MatchString(content) {
					return "data:"
				}
			}
		}
	}
	return ""
}

// isIgnored reports whether browsers leave r out of an address.
func isIgnored(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }

var (
	svgLength = regexp.MustCompile(`^\s*([\d.]+(?:e[-+]?\d+)?)([a-z]*)\s*$`)
	// svgUnits are in pixels. The size of an em or of a percent depends on the page.
	svgUnits = map[string]float64{"": 1, "px": 1, "pt": 96. / 72, "pc": 16, "mm": 96 / 25.4, "cm": 96 / 2.54, "in": 96}
)

// sizeOfTag is the size that the tag <svg> gives to a picture.
func sizeOfTag(svg xml.StartElement) (w, h int) {
	var width, height, across, down float64
	for _, a := range svg.Attr {
		switch a.Name.Space + a.Name.Local {
		case "width":
			width = pixels(a.Value)
		case "height":
			height = pixels(a.Value)
		case "viewBox":
			n := strings.FieldsFunc(a.Value, func(r rune) bool { return r == ',' || unicode.IsSpace(r) })
			if len(n) == 4 {
				across, down = pixels(n[2]), pixels(n[3])
			}
		}
	}
	switch {
	case across == 0 || down == 0:
		width, height = cmp.Or(width, 300), cmp.Or(height, 150) // as in a browser
	case width == 0 && height == 0:
		width, height = across, down
		if side := min(width, height); side < 10 { // whole pixels would change its proportions
			larger := math.Ceil(100 / side)
			width, height = width*larger, height*larger
		}
	case width == 0:
		width = height * across / down
	case height == 0:
		height = width * down / across
	}
	fr := frame{w: width, h: height}.within(MaxImageDimension)
	return int(fr.w), int(fr.h)
}

// pixels is 0 for a length that depends on the page, or that makes no sense.
func pixels(length string) float64 {
	m := svgLength.FindStringSubmatch(strings.ToLower(length))
	if m == nil {
		return 0
	}
	n, _ := strconv.ParseFloat(m[1], 64)
	if n *= svgUnits[m[2]]; n < 0.001 || n > 1e9 {
		return 0
	}
	return n
}
