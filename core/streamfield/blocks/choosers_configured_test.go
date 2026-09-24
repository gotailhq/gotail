package blocks_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/gotailhq/gotail/core/page"
	"github.com/gotailhq/gotail/core/streamfield"
	"github.com/gotailhq/gotail/core/streamfield/blocks"
)

// The page types a registered chooser is pinned to. Nothing registers them as
// page types: a chooser only needs a prototype to read ContentType from.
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

// decode reads a stored chooser payload into a fresh registered instance, the
// way the engine does: the value in a stream is the bare id, which the block
// reads through its object form.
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

// TestRegisterPageChooserCarriesItsTypes: the allowed types are captured at
// registration, reachable from the admin's description and from every stored
// block of that type.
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
	if !strings.Contains(v.Label, "ProductPage") || !strings.Contains(v.Description, "ProductPage") {
		t.Errorf("the restriction is not visible in the picker: %q / %q", v.Label, v.Description)
	}

	// A block read back from storage knows the same constraint.
	stored := decode(t, "page_chooser.product", "5")
	got, ok := streamfield.BlockConstraints(stored)
	if !ok || len(got.PageTypes) != 2 || !got.LiveOnly {
		t.Errorf("stored constraints = %+v, %v", got, ok)
	}

	// And it renders through the same resolver as the plain chooser.
	ctx := streamfield.WithPageResolver(context.Background(), func(_ context.Context, id uint) (string, error) {
		return "/shop/product-" + itoa(id), nil
	})
	ctx = streamfield.WithPageInfoResolver(ctx, func(_ context.Context, _ uint) (string, bool, error) {
		return "shop.ProductPage", true, nil
	})
	out, err := stored.RenderPublic(ctx)
	if err != nil || !strings.Contains(string(out), `href="/shop/product-5"`) {
		t.Errorf("render = %q, %v", out, err)
	}

	// Without prototypes it accepts anything, drafts included: the plain
	// page_chooser under a name of its own.
	anyInst := blocks.RegisterPageChooser("page_chooser.any")
	av := streamfield.DescribeBlock(anyInst)
	if len(av.PageTypes) != 0 || av.LiveOnly {
		t.Errorf("an unconstrained chooser described itself as %+v", av)
	}
	if ac, ok := streamfield.BlockConstraints(anyInst); !ok || len(ac.PageTypes) != 0 || ac.LiveOnly {
		t.Errorf("unconstrained constraints = %+v, %v", ac, ok)
	}
}

// TestPageChooserRefusesWhatItDoesNotAllow: the render check. A reference
// outside the declared types, or a draft, renders nothing — and the page around
// it still renders.
func TestPageChooserRefusesWhatItDoesNotAllow(t *testing.T) {
	setup(t)
	blocks.RegisterPageChooser("page_chooser.product", &productPage{})

	link := streamfield.WithPageResolver(context.Background(), func(_ context.Context, id uint) (string, error) {
		return "/shop/product-" + itoa(id), nil
	})
	withInfo := func(contentType string, live bool) context.Context {
		return streamfield.WithPageInfoResolver(link, func(_ context.Context, _ uint) (string, bool, error) {
			return contentType, live, nil
		})
	}

	b := decode(t, "page_chooser.product", "5")

	out, err := b.RenderPublic(withInfo("shop.ProductPage", true))
	if err != nil || !strings.Contains(string(out), `href="/shop/product-5"`) {
		t.Errorf("an allowed page rendered %q, %v", out, err)
	}

	out, err = b.RenderPublic(withInfo("news.NewsPage", true))
	if err != nil || out != "" {
		t.Errorf("a page of another type rendered %q, %v (want nothing, no error)", out, err)
	}

	out, err = b.RenderPublic(withInfo("shop.ProductPage", false))
	if err != nil || out != "" {
		t.Errorf("a draft rendered %q, %v (want nothing, no error)", out, err)
	}

	// Without a page-info resolver there is nothing to check against, and a
	// block does not refuse on ignorance: the application installed none.
	out, err = b.RenderPublic(link)
	if err != nil || !strings.Contains(string(out), `href="/shop/product-5"`) {
		t.Errorf("with no resolver installed the block rendered %q, %v", out, err)
	}

	// An empty reference is not a refusal, it is an empty block.
	if out, err := decode(t, "page_chooser.product", "0").RenderPublic(withInfo("news.NewsPage", true)); err != nil || out != "" {
		t.Errorf("an empty chooser rendered %q, %v", out, err)
	}
}

// TestConstrainedDocumentAndImageChoosers covers the same rule for the media
// choosers, where the constraint is a file type compared through the stored
// MIME type.
func TestConstrainedDocumentAndImageChoosers(t *testing.T) {
	setup(t)

	docInst := blocks.RegisterDocumentChooser("document_chooser.brochure", "PDF")
	dv := streamfield.DescribeBlock(docInst)
	if len(dv.DocumentTypes) != 1 || dv.DocumentTypes[0] != "pdf" {
		t.Errorf("document types = %v, want one canonical pdf", dv.DocumentTypes)
	}

	docCtx := func(mime string) context.Context {
		ctx := streamfield.WithDocumentResolver(context.Background(), func(_ context.Context, _ uint) (string, string, error) {
			return "/media/brochure.pdf", "The brochure", nil
		})
		return streamfield.WithDocumentTypeResolver(ctx, func(_ context.Context, _ uint) (string, error) {
			return mime, nil
		})
	}
	doc := decode(t, "document_chooser.brochure", "3")
	if out, err := doc.RenderPublic(docCtx("application/pdf")); err != nil || !strings.Contains(string(out), `href="/media/brochure.pdf"`) {
		t.Errorf("an allowed document rendered %q, %v", out, err)
	}
	if out, err := doc.RenderPublic(docCtx("text/plain")); err != nil || out != "" {
		t.Errorf("a document outside the list rendered %q, %v", out, err)
	}

	// "JPG" and "jpeg" are one format: a project writes either and matches the
	// MIME type the media library stored.
	imgInst := blocks.RegisterImageChooser("image_chooser.portrait", "JPG", "PNG")
	iv := streamfield.DescribeBlock(imgInst)
	if got := strings.Join(iv.ImageTypes, ","); got != "jpeg,png" {
		t.Errorf("image types = %q, want jpeg,png", got)
	}

	imgCtx := func(mime string) context.Context {
		ctx := streamfield.WithMediaResolver(context.Background(), func(_ context.Context, _ uint) (string, string, error) {
			return "/media/portrait.jpg", "A portrait", nil
		})
		return streamfield.WithImageTypeResolver(ctx, func(_ context.Context, _ uint) (string, error) {
			return mime, nil
		})
	}
	img := decode(t, "image_chooser.portrait", "9")
	if out, err := img.RenderPublic(imgCtx("image/jpeg")); err != nil || !strings.Contains(string(out), `src="/media/portrait.jpg"`) {
		t.Errorf("an allowed image rendered %q, %v", out, err)
	}
	if out, err := img.RenderPublic(imgCtx("image/svg+xml")); err != nil || out != "" {
		t.Errorf("an image outside the list rendered %q, %v", out, err)
	}

	// A reference that cannot be read at all is the caller's problem, not a
	// silent empty block: the media row it points at is gone.
	broken := streamfield.WithImageTypeResolver(context.Background(), func(_ context.Context, _ uint) (string, error) {
		return "", errors.New("no such image")
	})
	if _, err := img.RenderPublic(streamfield.WithMediaResolver(broken, func(_ context.Context, _ uint) (string, string, error) {
		return "/media/portrait.jpg", "", nil
	})); err == nil {
		t.Error("an unreadable reference should be reported")
	}
}

// TestRegisterChooserRefusesBadRegistration: a name covers one constraint, so
// registering it twice is a mistake that must not be silent.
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

	// A chooser points at a record, so a struct field default must not
	// pre-fill one — an id nobody chose.
	t.Run("default", func(t *testing.T) {
		ch := blocks.RegisterPageChooser("page_chooser.defaulted", &productPage{})
		defer func() {
			if recover() == nil {
				t.Error("a chooser default should panic")
			}
		}()
		blocks.RegisterStructBlock("struct.card", blocks.StructField{Name: "target", Block: ch, Default: 3})
	})
}
