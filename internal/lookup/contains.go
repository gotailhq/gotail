package lookup

import (
	"strings"
	"unicode"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// Contains is true where one of the columns has text in it, in capitals or not.
func Contains(text string, columns ...string) clause.Expression {
	return contains{text, columns}
}

type contains struct {
	text    string
	columns []string
}

var plainText = strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)

// Build uses GLOB on SQLite, where LIKE and LOWER only know the capitals of A to Z.
func (c contains) Build(b clause.Builder) {
	operator, pattern := " GLOB ", "*"+anyCase(c.text)+"*"
	if b.(*gorm.Statement).Dialector.Name() == "postgres" {
		operator, pattern = " ILIKE ", "%"+plainText.Replace(c.text)+"%"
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

// anyCase turns "no?" into "[nN][oO][?]".
func anyCase(text string) string {
	var b strings.Builder
	for _, r := range text {
		forms := string(r)
		for f := unicode.SimpleFold(r); f != r; f = unicode.SimpleFold(f) {
			forms += string(f)
		}
		if unicode.ToLower(r) == 'i' {
			forms += "iIİ"
		}
		if len(forms) > len(string(r)) || strings.ContainsRune("*?[", r) {
			forms = "[" + forms + "]"
		}
		b.WriteString(forms)
	}
	return b.String()
}
