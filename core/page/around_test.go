package page

import "testing"

// The page for errors has breadcrumbs too, and while the database is away nobody knows of any site.
func TestAPageWithoutASiteHasNothingAboveIt(t *testing.T) {
	for _, path := range []Path{"", "nowhere", "a.b.c"} {
		if above, err := (BasePage{Path: path}).Ancestors(); err != nil || len(above) > 0 {
			t.Errorf("above %q are %v, %v", path, above, err)
		}
	}
}
