package media_test

import (
	"context"
	"encoding/binary"
	"fmt"
	"strings"
	"testing"
	"unicode/utf16"

	"gorm.io/gorm"

	"gotail.org/core/media"
	"gotail.org/internal/testutil"
)

// drawing is an SVG with these attributes in its first tag.
func drawing(attributes, inside string) string {
	return `<svg xmlns="http://www.w3.org/2000/svg" ` + attributes + `>` + inside + `<path d="M0 0h9v9"/></svg>`
}

func inUTF16(s string) string {
	out := []byte{0xFF, 0xFE}
	for _, letter := range utf16.Encode([]rune(s)) {
		out = binary.LittleEndian.AppendUint16(out, letter)
	}
	return string(out)
}

func TestTheSizeOfAnSVG(t *testing.T) {
	store, _ := newURLStore(t)
	for attributes, want := range map[string]string{
		`width="120" height="80"`:                                      "120x80",
		`width="120px" height="80.4px" viewBox="0 0 12 8"`:             "120x80",
		`viewBox="0 0 24 24"`:                                          "24x24",
		`viewBox="209.19,155.5, 840.54,986.53"`:                        "841x987",
		`width="100%" height="100%" viewBox="0 0 30 20"`:               "30x20",
		`width="60" viewBox="0 0 30 20"`:                               "60x40",
		`height="4em" width="1.5e2" viewBox="0 0 30 20"`:               "150x100",
		`width="210mm" height="297mm" viewBox="0 0 210 297"`:           "794x1123",
		`width="1in" height="72pt"`:                                    "96x96",
		`height="40"`:                                                  "300x40", // as in a browser
		``:                                                             "300x150",
		`width="-5" height="0" viewBox="0 0 0 0"`:                      "300x150",
		`viewBox="0 0 841000 594000"`:                                  "16384x11572",
		`width="1e300" height="1e-300" viewBox="0 0 1e999 9"`:          "300x150",
		`viewBox="0 0 0.2 0.1"`:                                        "200x100", // very small ones keep their proportions
		`viewBox="0 0 1.5 1"`:                                          "150x100",
		`viewBox="0 0 7.4 12"`:                                         "104x168",
		`viewBox="0 0 16 16"`:                                          "16x16",
		`xmlns:x="urn:x" width="12" x:width="7" height="8"`:            "12x8",
		`style="width:9px" width="12" height="8" viewBox="1 2 3"`:      "12x8",
		`width=' 12 ' height='8' preserveAspectRatio="xMidYMid slice"`: "12x8",
	} {
		img, err := store.UploadImage(context.Background(), media.Image{Title: "Plan"}, strings.NewReader(drawing(attributes, "")))
		if err != nil {
			t.Errorf("%s: %v", attributes, err)
		} else if got := fmt.Sprintf("%dx%d", img.Width, img.Height); got != want {
			t.Errorf("%s is %s, want %s", attributes, got, want)
		}
	}
}

func TestAnSVGIsOneFileInEverySize(t *testing.T) {
	folder := t.TempDir()
	storage, db := media.NewLocalBackend(folder), testutil.NewTestDB(t, &media.Image{}, &media.StoredRendition{}, &media.FormerFile{})
	store := media.NewStore(db, storage)
	media.UseDefaultStore(store)
	defer media.UseDefaultStore(nil)
	ctx := context.Background()
	file := "\ufeff" + `<?xml version="1.0" encoding="UTF-8"?>` + drawing(`viewBox="0 0 200 100"`, `<circle r="5"><animate attributeName="r" values="5;9;5" dur="1s"/></circle><style>path{animation:turn 2s}</style>`)
	img, err := store.UploadImage(ctx, media.Image{Title: "Harbour logo.svg", AltText: "An anchor", OriginalFilename: "logo-final.svg"}, strings.NewReader(file))
	if err != nil {
		t.Fatal(err)
	}
	if img.File != "images/original/harbour-logo.svg" || img.MimeType != "image/svg+xml" || img.FileSize != int64(len(file)) {
		t.Errorf("stored as %+v", img)
	}
	if got := readStored(t, storage, img.File); got != file {
		t.Errorf("the stored file is another one: %s", got)
	}

	filters := map[string]string{
		"width-400":                     "400x200",
		"height-300|format-webp":        "600x300",
		"max-100x100":                   "100x50",
		"max-900x900|quality-60":        "200x100",
		"fill-100x100":                  "100x50", // whole, and not cropped
		"fill-1200x630|format-jpeg":     "1200x600",
		"fill-50x400":                   "50x25",
		"fill-400x50|width-50":          "50x25",
		"format-png":                    "200x100",
		"width-3":                       "3x2",
		"max-400x400|format-webp":       "200x100", // as the lists of the admin ask for it
		"width-400|fill-90x90|width-10": "10x5",
	}
	specs := make([]string, 0, len(filters))
	for spec := range filters {
		specs = append(specs, spec)
	}
	asked := 0
	if err := db.Callback().Query().Before("gorm:query").Register("count", func(*gorm.DB) { asked++ }); err != nil {
		t.Fatal(err)
	}
	sizes, err := img.Renditions(ctx, specs...)
	if err != nil || len(sizes) != len(specs) || asked != 0 {
		t.Fatalf("%d sizes with %d queries, %v", len(sizes), asked, err)
	}
	for n, spec := range specs {
		asked = 0
		one, err := store.Rendition(ctx, img.ID, spec)
		if err != nil || one != sizes[n] || asked != 1 { // for the image itself
			t.Errorf("%s: %+v for a page with %d queries, %+v for code, %v", spec, one, asked, sizes[n], err)
		}
		if got := fmt.Sprintf("%dx%d", one.Width, one.Height); one.URL != img.URL() || one.Alt != "An anchor" || got != filters[spec] {
			t.Errorf("%s: %+v, want %s of %s", spec, one, filters[spec], img.URL())
		}
		stored, err := store.MakeRendition(ctx, img.ID, spec)
		if err != nil || stored.File != img.File || stored.Width != one.Width {
			t.Errorf("%s: MakeRendition gives %+v, %v", spec, stored, err)
		}
	}
	if _, err := img.Renditions(ctx, "width-0"); err == nil {
		t.Error("a filter that is none was taken")
	}
	if one, err := store.Rendition(ctx, img.ID, "width-0"); err != nil || one.Width != 200 { // as for a photo
		t.Errorf("a filter that is none gives a page %+v, %v", one, err)
	}
	if files := filesIn(t, folder); len(files) != 1 {
		t.Errorf("there are copies of an SVG: %v", files)
	}
	if thumbs, err := store.Thumbnails(ctx, []uint{img.ID}); err != nil || len(thumbs) > 0 {
		t.Errorf("the database has copies: %v, %v", thumbs, err)
	}

	if err := store.Delete(ctx, img.ID); err != nil {
		t.Fatal(err)
	}
	if files := filesIn(t, folder); len(files) > 0 {
		t.Errorf("left behind: %v", files)
	}
}

// Every one of these runs a script when somebody opens it by itself, or could load what does.
func TestAnSVGThatIsMoreThanAPictureIsRefused(t *testing.T) {
	const html, box = `xmlns="http://www.w3.org/1999/xhtml"`, `viewBox="0 0 9 9"`
	folder := t.TempDir()
	store := media.NewStore(testutil.NewTestDB(t, &media.Image{}, &media.Document{}, &media.FormerFile{}), media.NewLocalBackend(folder))
	inHTML := func(tag string) string {
		return drawing(box, `<foreignObject width="9" height="9">`+tag+`</foreignObject>`)
	}
	for file, why := range map[string]string{
		drawing(box, `<script>run()</script>`):                                                                                     "(<script>)",
		drawing(box, `<g><defs><script href="https://example.com/run.js"/></defs></g>`):                                            "(<script>)",
		drawing(box, `<h:script xmlns:h="http://www.w3.org/1999/xhtml">run()</h:script>`):                                          "(<script>)",
		`<x:svg xmlns:x="http://www.w3.org/2000/svg"><x:script>run()</x:script></x:svg>`:                                           "(<script>)",
		drawing(box, `<SCRIPT>run()</SCRIPT>`):                                                                                     "(<SCRIPT>)",
		drawing(box+` onload="run()"`, ""):                                                                                         "(onload)",
		drawing(box, `<rect width="9" height="9" onClick="run()"/>`):                                                               "(onClick)",
		drawing(box, `<animate attributeName="x" onbegin="run()"/>`):                                                               "(onbegin)",
		drawing(box, `<set attributeName=" onclick" to="run()"/>`):                                                                 "(onclick)",
		drawing(box, `<a href="javascript:run()"><path/></a>`):                                                                     "(javascript:)",
		drawing(box+` xmlns:l="http://www.w3.org/1999/xlink"`, `<a l:href=" Java&#10;Script&#9;:run()"/>`):                         "(javascript:)",
		drawing(box, `<a><set attributeName="href" to="javascript:run()"/></a>`):                                                   "(javascript:)",
		drawing(box, `<a><animate attributeName="href" values="#a; javascript:run()"/></a>`):                                       "(javascript:)",
		drawing(box, `<use href="data:image/svg+xml;base64,PHN2Zy8+#a"/>`):                                                         "(data:)",
		inHTML(`<iframe ` + html + ` srcdoc="&lt;script&gt;run()&lt;/script&gt;"/>`):                                               "(<iframe>)",
		inHTML(`<div ` + html + `><form action="/admin/api/login"><button>Sign in</button></form></div>`):                          "(<form>)",
		inHTML(`<img ` + html + ` src="x:" onerror="run()"/>`):                                                                     "(onerror)",
		inHTML(`<meta ` + html + ` http-equiv="refresh" content="0;url=https://example.com"/>`):                                    "(<meta>)",
		drawing(box, `<g xmlns="http://example.com/any"><iframe/></g>`):                                                            "(<iframe>)",
		`<?xml-stylesheet type="text/xsl" href="#x"?>` + drawing(box, ""):                                                          "(<?xml-stylesheet?>)",
		`<!DOCTYPE svg [<!ATTLIST svg onload CDATA "run()">]>` + drawing(box, ""):                                                  "(<!DOCTYPE>)",
		`<!DOCTYPE svg [<!ENTITY a "<script>run()</script>">]>` + drawing(box, "&a;"):                                              "(<!DOCTYPE>)",
		`<!DOCTYPE svg [<!ENTITY a "&#60;script&#62;">]>` + drawing(box, "&a;"):                                                    "(<!DOCTYPE>)",
		`<!DOCTYPE svg [<!ENTITY % a SYSTEM "https://example.com/a.dtd"> %a;]>` + drawing(box, ""):                                 "(<!DOCTYPE>)",
		`<!DOCTYPE svg [<!ENTITY a "http://www.w3.org/1999/xhtml"><!ENTITY a "urn:x">]>` + drawing(box, `<b:base xmlns:b="&a;"/>`): "(<base>)",

		`<?xml version="1.0" encoding="iso-2022-jp"?>` + drawing(box, ""): "Save it with that encoding",
		`<!DOCTYPE svg [<?a it's ?>]>` + drawing(box, `<script/>`):        "damaged",
		`<html><svg xmlns="http://www.w3.org/2000/svg"/></html>`:          "This is not a",
		`Not <svg xmlns="http://www.w3.org/2000/svg"`:                     "This is not a",
		`<svg viewBox="0 0 9 9"><path/></svg>`:                            `xmlns="http://www.w3.org/2000/svg" is missing`,
		drawing(box, `<use xlink:href="#a"/>`):                            "xmlns:xlink is missing",
		strings.TrimSuffix(drawing(box, ""), "</svg>"):                    "damaged",
		"\n<?xml version=\"1.0\"?>" + drawing(box, ""):                    "damaged", // and so in every browser
		drawing(box, "") + drawing(box, ""):                               "damaged",
		drawing(box, "") + ";":                                            "damaged",
		drawing(box+` id="a"class="b"`, ""):                               "damaged",
		drawing(box+` id="a" id="b"`, ""):                                 "damaged",
		drawing(box, "<title>T\xfcr</title>"):                             "Save it with that encoding",
		"Quay":                                                            "This is not a JPEG, PNG, GIF, WebP or SVG image.",
		drawing(box, "a&nbsp;b"):                                          "damaged",
	} {
		img, err := store.UploadImage(context.Background(), media.Image{Title: "Logo", OriginalFilename: "logo.svg"}, strings.NewReader(file))
		if err == nil || !strings.Contains(err.Error(), why) {
			t.Errorf("%s\nis taken as %+v, or refused because of %v, want %s", file, img, err, why)
		}
		if doc, err := store.UploadDocument(context.Background(), media.Document{DownloadFilename: "logo.SVG"}, strings.NewReader(file)); err == nil || !strings.Contains(err.Error(), "under Images") {
			t.Errorf("%s\nis a document: %+v, %v", file, doc, err)
		}
	}
	if files := filesIn(t, folder); len(files) > 0 {
		t.Errorf("refused, and still on the disk: %v", files)
	}
}

// What other programs write into a drawing does no harm, and has to stay possible.
func TestSVGsOfOtherProgramsAreTaken(t *testing.T) {
	store, _ := newURLStore(t)
	for program, file := range map[string]string{
		"Illustrator": `<?xml version="1.0" encoding="iso-8859-1"?>
<!-- Generator: Adobe Illustrator 13.0.0, SVG Export Plug-In -->
<!DOCTYPE svg PUBLIC "-//W3C//DTD SVG 1.1//EN" "http://www.w3.org/Graphics/SVG/1.1/DTD/svg11.dtd" [
	<!ENTITY ns_ai "http://ns.adobe.com/AdobeIllustrator/10.0/">
	<!ENTITY ns_svg 'http://www.w3.org/2000/svg'>
]>
<svg xmlns="&ns_svg;" xmlns:i="&ns_ai;" viewBox="0 0 9 9"><switch><foreignObject requiredExtensions="&ns_ai;"><i:pgfRef/></foreignObject><g i:extraneous="self"/></switch></svg>`,
		"Inkscape": drawing(`viewBox="0 0 9 9" xmlns:inkscape="http://www.inkscape.org/namespaces/inkscape" xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#"`,
			`<inkscape:grid id="data:1"/><metadata><rdf:RDF><rdf:li>a</rdf:li></rdf:RDF></metadata><g inkscape:label="Data: 1; more"/><flowRoot/>`),
		"draw.io": drawing(`content="&lt;mxfile host=&quot;app.diagrams.net&quot;/&gt;" viewBox="0 0 9 9" xmlns:xlink="http://www.w3.org/1999/xlink"`,
			`<foreignObject><div xmlns="http://www.w3.org/1999/xhtml" style="color: red; width: 9px"><b>Quay</b><br/><font color="#fff">1</font></div></foreignObject><a xlink:href="https://www.diagrams.net/doc" target="_blank"/>`),
		"Mermaid": drawing(`viewBox="0 0 9 9" aria-roledescription="flowchart"`, `<style>@import url("https://example.com/a.css");</style><foreignObject><div xmlns="http://www.w3.org/1999/xhtml"><span class="label"><p>Quay</p></span></div></foreignObject>`),
		"Figma":   drawing(`viewBox="0 0 9 9" xmlns:xlink="http://www.w3.org/1999/xlink"`, `<image xlink:href="data:image/png;base64,iVBORw0KGgo="/><use xlink:href="#a"/>`),
		"Graphviz": `<?xml version="1.0" encoding="UTF-8" standalone="no"?>
<!DOCTYPE svg PUBLIC "-//W3C//DTD SVG 1.1//EN"
 "http://www.w3.org/Graphics/SVG/1.1/DTD/svg11.dtd">
` + drawing(`width="62pt" height="116pt"`, `<title>data: a</title><a href="mailto:quay@example.com" title="Data: a; javascript"/>`),
		"Illustrator with its styles": `<!DOCTYPE svg [<!ENTITY st0 "fill:#0160E0;"><!ENTITY st1 'font-family:"Arial, Bold";'>]>` + drawing(`viewBox="0 0 9 9"`, `<text style="&st0;&st1;">a</text>`),
		"draw.io with a formula":      drawing(`viewBox="0 0 9 9"`, `<foreignObject><div xmlns="http://www.w3.org/1999/xhtml"><mjx-container class="MathJax" jax="SVG"/></div></foreignObject>`),
		"CorelDRAW in UTF-16":         inUTF16(`<?xml version="1.0" encoding="UTF-16"?>` + drawing(`viewBox="0 0 9 9"`, "<title>Tür</title>")),
		"frames of an animation":      drawing(`viewBox="0 0 9 9"`, `<image><animate attributeName="href" values="data:image/png;base64,iVBORw0K;data:image/png;base64,iVBORw0L" dur="1s"/></image>`),
		"an old one in ISO 8859-1":    `<?xml version="1.0" encoding="ISO-8859-1" standalone="no"?>` + drawing(`viewBox="0 0 9 9"`, ""),
		"StringWriter of .NET":        `<?xml version="1.0" encoding="utf-16"?>` + drawing(`viewBox="0 0 9 9"`, "<title>Tür</title>"),
		"XML 1.1":                     `<?xml version="1.1"?>` + drawing(`viewBox="0 0 9 9"`, ""),
		"Python":                      `<ns0:svg xmlns:ns0="http://www.w3.org/2000/svg" viewBox="0 0 9 9"><ns0:path/></ns0:svg>`,
	} {
		if _, err := store.UploadImage(context.Background(), media.Image{Title: program}, strings.NewReader(file)); err != nil {
			t.Errorf("%s: %v", program, err)
		}
	}
}
