package blocks_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"gotail.org/core/page"
	"gotail.org/core/streamfield"
	"gotail.org/core/streamfield/blocks"
)

type productPage struct{ page.BasePage }

func (productPage) ContentType() string          { return "shop.ProductPage" }
func (productPage) AllowedParentTypes() []string { return nil }
func (productPage) AllowedChildTypes() []string  { return nil }
func (productPage) TemplatePath() string         { return "" }

type variantPage struct{ page.BasePage }

func (variantPage) ContentType() string          { return "shop.VariantPage" }
func (variantPage) AllowedParentTypes() []string { return nil }
func (variantPage) AllowedChildTypes() []string  { return nil }
func (variantPage) TemplatePath() string         { return "" }

// decode reads a stored chooser payload into a fresh registered instance.
func decode(t *testing.T, typeID, payload string) streamfield.Block {
	t.Helper()
	b, ok := streamfield.LookupBlock(typeID)
	if !ok {
		t.Fatalf("%s is not registered", typeID)
	}
	if err := json.Unmarshal(streamfield.ObjectPayload(b, []byte(payload)), b); err != nil {
		t.Fatalf("%s payload %s: %v", typeID, payload, err)
	}
	return b
}

func TestRegisterPageChooserCarriesItsTypes(t *testing.T) {
	setup(t)

	inst := blocks.RegisterPageChooser("page_chooser.product", &productPage{}, &variantPage{})
	v := streamfield.DescribeBlock(inst)
	if v.Kind != "page_chooser" {
		t.Errorf("kind = %q, want page_chooser", v.Kind)
	}
	if got := strings.Join(v.PageTypes, ","); got != "shop.ProductPage,shop.VariantPage" {
		t.Errorf("page types = %q", got)
	}
	if !v.LiveOnly {
		t.Error("a chooser with declared types is offered published pages only")
	}

	// A block read back from storage knows the same constraint.
	stored := decode(t, "page_chooser.product", "5")
	if got := streamfield.DescribeBlock(stored); len(got.PageTypes) != 2 || !got.LiveOnly {
		t.Errorf("stored constraints = %+v", got)
	}

	ctx := streamfield.WithResolvers(context.Background(), streamfield.Resolvers{
		Page:     productURL,
		PageInfo: func(context.Context, uint) (string, bool, error) { return "shop.ProductPage", true, nil },
	})
	out, err := streamfield.Render(ctx, stored)
	if err != nil || !strings.Contains(string(out), `href="/shop/product-5"`) {
		t.Errorf("render = %q, %v", out, err)
	}

	// Without prototypes it accepts any page, drafts included.
	anyInst := blocks.RegisterPageChooser("page_chooser.any")
	av := streamfield.DescribeBlock(anyInst)
	if len(av.PageTypes) != 0 || av.LiveOnly {
		t.Errorf("an unconstrained chooser described itself as %+v", av)
	}
}

func productURL(_ context.Context, id uint) (string, string, error) {
	return "/shop/product-" + itoa(id), "Product", nil
}

func TestPageChooserRefusesWhatItDoesNotAllow(t *testing.T) {
	setup(t)
	blocks.RegisterPageChooser("page_chooser.product", &productPage{})

	link := streamfield.WithResolvers(context.Background(), streamfield.Resolvers{Page: productURL})
	withInfo := func(contentType string, live bool) context.Context {
		return streamfield.WithResolvers(context.Background(), streamfield.Resolvers{
			Page:     productURL,
			PageInfo: func(context.Context, uint) (string, bool, error) { return contentType, live, nil },
		})
	}

	b := decode(t, "page_chooser.product", "5")

	out, err := streamfield.Render(withInfo("shop.ProductPage", true), b)
	if err != nil || !strings.Contains(string(out), `href="/shop/product-5"`) {
		t.Errorf("an allowed page rendered %q, %v", out, err)
	}

	out, err = streamfield.Render(withInfo("news.NewsPage", true), b)
	if err != nil || out != "" {
		t.Errorf("a page of another type rendered %q, %v (want nothing, no error)", out, err)
	}

	out, err = streamfield.Render(withInfo("shop.ProductPage", false), b)
	if err != nil || out != "" {
		t.Errorf("a draft rendered %q, %v (want nothing, no error)", out, err)
	}

	// Without a page-info resolver there is nothing to check against.
	out, err = streamfield.Render(link, b)
	if err != nil || !strings.Contains(string(out), `href="/shop/product-5"`) {
		t.Errorf("with no resolver installed the block rendered %q, %v", out, err)
	}

	if out, err := streamfield.Render(withInfo("news.NewsPage", true), decode(t, "page_chooser.product", "0")); err != nil || out != "" {
		t.Errorf("an empty chooser rendered %q, %v", out, err)
	}
}

func TestConstrainedDocumentAndImageChoosers(t *testing.T) {
	setup(t)

	docInst := blocks.RegisterDocumentChooser("document_chooser.brochure", "PDF")
	dv := streamfield.DescribeBlock(docInst)
	if len(dv.DocumentTypes) != 1 || dv.DocumentTypes[0] != "pdf" {
		t.Errorf("document types = %v, want one canonical pdf", dv.DocumentTypes)
	}

	docCtx := func(ext string) context.Context {
		return streamfield.WithResolvers(context.Background(), streamfield.Resolvers{
			Document:     func(context.Context, uint) (string, string, error) { return "/media/brochure.pdf", "The brochure", nil },
			DocumentType: func(context.Context, uint) (string, error) { return ext, nil },
		})
	}
	doc := decode(t, "document_chooser.brochure", "3")
	if out, err := streamfield.Render(docCtx(".pdf"), doc); err != nil || !strings.Contains(string(out), `href="/media/brochure.pdf"`) {
		t.Errorf("an allowed document rendered %q, %v", out, err)
	}
	if out, err := streamfield.Render(docCtx(".txt"), doc); err != nil || out != "" {
		t.Errorf("a document outside the list rendered %q, %v", out, err)
	}

	// "JPG" and "jpeg" are one format, and "image/png" is "png".
	imgInst := blocks.RegisterImageChooser("image_chooser.portrait", "JPG", "image/png")
	iv := streamfield.DescribeBlock(imgInst)
	if got := strings.Join(iv.ImageTypes, ","); got != "jpeg,png" {
		t.Errorf("image types = %q, want jpeg,png", got)
	}
	// An SVG has to be asked for.
	logo, any := blocks.RegisterImageChooser("logo", "image/svg+xml", "PNG"), blocks.RegisterImageChooser("photo")
	for want, b := range map[string]streamfield.Block{"svg,png": logo, "png,jpeg,gif,webp": any, "png,jpeg,gif,webp ": blocks.ImageChooserBlock{}} {
		if got := strings.Join(streamfield.DescribeBlock(b).ImageTypes, ","); got != strings.TrimSpace(want) {
			t.Errorf("%s takes %s, want %s", b.Type(), got, want)
		}
	}

	imgCtx := func(ext string, err error) context.Context {
		return streamfield.WithResolvers(context.Background(), streamfield.Resolvers{
			Media: func(context.Context, uint, string) (streamfield.Rendition, error) {
				return streamfield.Rendition{URL: "/media/portrait.jpg", Alt: "A portrait"}, nil
			},
			ImageType: func(context.Context, uint) (string, error) { return ext, err },
		})
	}
	img := decode(t, "image_chooser.portrait", "9")
	if out, err := streamfield.Render(imgCtx(".jpg", nil), img); err != nil || !strings.Contains(string(out), `src="/media/portrait.jpg"`) {
		t.Errorf("an allowed image rendered %q, %v", out, err)
	}
	if out, err := streamfield.Render(imgCtx(".gif", nil), img); err != nil || out != "" {
		t.Errorf("an image outside the list rendered %q, %v", out, err)
	}

	if _, err := streamfield.Render(imgCtx("", errors.New("no such image")), img); err == nil {
		t.Error("an unreadable reference should be reported")
	}
}

func TestAChooserHasTheNameThatItWasGiven(t *testing.T) {
	setup(t)
	for _, tt := range []struct {
		block       streamfield.Block
		label, says string
	}{
		{blocks.RegisterPageChooser("related_product", &productPage{}, &variantPage{}), "Related product", "A page of the type Product page or Variant page"},
		{blocks.RegisterPageChooser("next_page"), "Next page", "A page of this site"},
		{blocks.RegisterPageChooser("page_chooser.product", &productPage{}), "Link to a page (Product page)", "A page of the type Product page"},
		{blocks.RegisterPageChooser("page_chooser.any"), "Link to a page", "A page of this site"},
		{blocks.RegisterDocumentChooser("price_list", "pdf"), "Price list", "Only PDF"},
		{blocks.RegisterImageChooser("photo", "jpg", "webp", "png"), "Photo", "Only JPEG, WEBP or PNG"},
		{blocks.RegisterImageChooser("image_chooser.png", "png"), "Image (PNG)", "Only PNG"},
		{blocks.RegisterSnippetChooser("byline", authorTestSnippet{}), "Byline", "From “Authors”"},
	} {
		if v := streamfield.DescribeBlock(tt.block); v.Label != tt.label || v.Description != tt.says {
			t.Errorf("%s is %q and %q, want %q and %q", v.Type, v.Label, v.Description, tt.label, tt.says)
		}
	}
}

func TestRegisterChooserRefusesBadRegistration(t *testing.T) {
	setup(t)

	t.Run("duplicate name", func(t *testing.T) {
		blocks.RegisterPageChooser("page_chooser.twice", &productPage{})
		defer func() {
			if recover() == nil {
				t.Error("registering the same name twice should panic")
			}
		}()
		blocks.RegisterPageChooser("page_chooser.twice", &variantPage{})
	})

	t.Run("nil prototype", func(t *testing.T) {
		defer func() {
			if recover() == nil {
				t.Error("a nil page prototype should panic")
			}
		}()
		blocks.RegisterPageChooser("page_chooser.nil", nil)
	})

	// A file "a.tar.gz" is a gz, and a MIME type is no extension: such a chooser would stay empty.
	for _, wrong := range []string{"tar.gz", "text/plain", "*.pdf"} {
		t.Run(wrong, func(t *testing.T) {
			defer func() {
				if recover() == nil {
					t.Errorf("%q is taken for an extension", wrong)
				}
			}()
			blocks.RegisterDocumentChooser("document_chooser."+wrong, wrong)
		})
	}

	t.Run("default", func(t *testing.T) {
		ch := blocks.RegisterPageChooser("page_chooser.defaulted", &productPage{})
		defer func() {
			if recover() == nil {
				t.Error("a chooser default should panic")
			}
		}()
		blocks.RegisterStructBlock("struct.card", blocks.StructField{Name: "target", Block: ch, Default: 3})
	})

	t.Run("two fields with one name", func(t *testing.T) {
		defer func() {
			if said := fmt.Sprint(recover()); !strings.Contains(said, `"struct.twice" has two fields "text"`) {
				t.Errorf("registering it says %q", said)
			}
		}()
		text := blocks.StructField{Name: "text", Block: blocks.CharBlock{}}
		blocks.RegisterStructBlock("struct.twice", text, text)
	})
}
