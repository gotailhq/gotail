package inside

import (
	"context"
	"testing"
)

// Twenty entries that all show each other are millions, also when they are only five levels deep.
func TestAPageComesToAnEnd(t *testing.T) {
	page := Page(context.Background(), 1)
	entry := Entry(page, "terms", 1)
	for range 5 {
		if Ends(page, most) || Ends(entry, most) {
			t.Fatal("what stands on the page itself has no limit, and neither have its entries")
		}
	}
	further := Entry(entry, "terms", 2)
	for i := range 10 {
		if Ends(Entry(entry, "terms", uint(3+i)), most/10) {
			t.Fatalf("%d blocks were too many", (i+1)*most/10)
		}
	}
	if !Ends(further, 1) {
		t.Error("one more is shown")
	}
	if Ends(Entry(Entry(Page(context.Background(), 1), "terms", 1), "terms", 2), 1) {
		t.Error("the next visitor gets less")
	}
}
