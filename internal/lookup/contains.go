package lookup

import (
	"cmp"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// Words returns the first 20 different words of a search, in lower case and without the quotes and
// commas around them. Each costs a query.
func Words(text string) []string {
	var words []string
	for word := range strings.FieldsSeq(strings.ToLower(text)) {
		word = cmp.Or(strings.Trim(word, `.,;:!?()[]{}"'“”„‚‘’«»‹›`), word)
		if len(words) < 20 && !slices.Contains(words, word) {
			words = append(words, word)
		}
	}
	return words
}

// Contains is true where one of the columns has text in it, in capitals or not.
func Contains(text string, columns ...string) clause.Expression {
	return contains{text, columns}
}

type contains struct {
	text    string
	columns []string
}

var globText = strings.NewReplacer("*", "[*]", "?", "[?]", "[", "[[]")

// Build does not use LIKE. Its capitals are those of A to Z only, on SQLite and, when the
// database has the C locale, on PostgreSQL.
func (c contains) Build(b clause.Builder) {
	operator, pattern := " GLOB ", "*"+anyCase(c.text, globText.Replace)+"*"
	if b.(*gorm.Statement).Dialector.Name() == "postgres" {
		operator, pattern = " ~ ", anyCase(c.text, regexp.QuoteMeta)
	}
	b.WriteByte('(')
	for i, column := range c.columns {
		if i > 0 {
			b.WriteString(" OR ")
		}
		b.WriteString("CAST(")
		b.WriteQuoted(column)
		b.WriteString(" AS TEXT)" + operator)
		b.AddVar(b, pattern)
	}
	b.WriteByte(')')
}

// anyCase turns "no" into "[nN][oO]", and quotes what is not a letter.
func anyCase(text string, quote func(string) string) string {
	var b strings.Builder
	for _, r := range text {
		forms := string(r)
		for f := unicode.SimpleFold(r); f != r; f = unicode.SimpleFold(f) {
			forms += string(f)
		}
		if unicode.ToLower(r) == 'i' {
			forms += "iIİ"
		}
		if len(forms) > len(string(r)) {
			b.WriteString("[" + forms + "]")
		} else {
			b.WriteString(quote(forms))
		}
	}
	return b.String()
}
