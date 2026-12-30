package lookup

import (
	"cmp"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// around is what may be beside a word without being a part of it.
const around = `.,;:!?()[]{}"'“”„‚‘’«»‹›`

// Words returns the first 20 different words of a search, in lower case and without the quotes and
// commas around them. Each costs a query.
func Words(text string) []string {
	var words []string
	text = strings.ReplaceAll(text, "\x00", "") // PostgreSQL has no such character
	for word := range strings.FieldsSeq(strings.ToLower(text)) {
		word = cmp.Or(strings.Trim(word, around), word)
		if len(words) < 20 && !slices.Contains(words, word) {
			words = append(words, word)
		}
	}
	return words
}

// Phrase returns patterns for PostgreSQL that find a text which begins with these words, one which goes on with another
// word then, and one which has no more.
func Phrase(words []string) (begins, goesOn, all string) {
	gap := `[\s` + regexp.QuoteMeta(around) + `]`
	var forms []string
	for _, word := range words {
		forms = append(forms, anyCase(word, regexp.QuoteMeta))
	}
	begins = "^" + gap + "*" + strings.Join(forms, gap+"+")
	return begins, begins + "(" + gap + "|$)", begins + gap + "*$"
}

// Contains is true where one of the columns has text in it, in capitals or not.
func Contains(text string, columns ...string) clause.Expression {
	return contains{text: text, columns: columns}
}

// Begins is Contains for one column, whose beginning it looks at.
func Begins(text, column string) clause.Expression {
	return contains{text: text, columns: []string{column}, begins: true}
}

type contains struct {
	text    string
	columns []string
	begins  bool
}

var globText = strings.NewReplacer("*", "[*]", "?", "[?]", "[", "[[]")

// Build does not use LIKE. Its capitals are those of A to Z only, on SQLite and, when the
// database has the C locale, on PostgreSQL.
func (c contains) Build(b clause.Builder) {
	operator, patterns := " GLOB ", globs(c.text)
	if b.(*gorm.Statement).Dialector.Name() == "postgres" {
		operator, patterns = " ~ ", []string{anyCase(c.text, regexp.QuoteMeta)}
	}
	for i := range patterns {
		switch {
		case !c.begins:
		case operator == " ~ ":
			patterns[i] = "^" + patterns[i]
		default:
			patterns[i] = strings.TrimPrefix(patterns[i], "*")
		}
	}
	b.WriteByte('(')
	for i, column := range c.columns {
		for j, pattern := range patterns {
			if i+j > 0 {
				b.WriteString(" OR ")
			}
			b.WriteString("CAST(")
			b.WriteQuoted(column)
			b.WriteString(" AS TEXT)" + operator)
			b.AddVar(b, pattern)
		}
	}
	b.WriteByte(')')
}

// globs has a pattern for each form of the first letter. SQLite is much slower with one that begins with a choice.
func globs(text string) []string {
	if text == "" {
		return []string{"*"}
	}
	first, size := utf8.DecodeRuneInString(text)
	var patterns []string
	for _, form := range forms(first) {
		patterns = append(patterns, "*"+globText.Replace(string(form))+anyCase(text[size:], globText.Replace)+"*")
	}
	return patterns
}

// anyCase turns "no" into "[nN][oO]", and quotes what is not a letter.
func anyCase(text string, quote func(string) string) string {
	var b strings.Builder
	for _, r := range text {
		if all := forms(r); len(all) > 1 {
			b.WriteString("[" + string(all) + "]")
		} else {
			b.WriteString(quote(string(r)))
		}
	}
	return b.String()
}

// forms returns r and its other case, but not the letters that only look like one, such as the sign for Kelvin.
func forms(r rune) []rune {
	if unicode.ToLower(r) == 'i' {
		return []rune("iIİ")
	}
	all := []rune{r}
	for f := unicode.SimpleFold(r); f != r; f = unicode.SimpleFold(f) {
		if f != 'ſ' && f != '\u212a' {
			all = append(all, f)
		}
	}
	return all
}
