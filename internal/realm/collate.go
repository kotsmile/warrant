package realm

import "strings"

// Collate orders two names the way the committed realm already orders them.
//
// It is NOT a byte comparison, and the file is what proves it: 10-roles.yaml
// lists `wiki:group.acme:guest` BEFORE `wiki:group.web:read`.
// Byte-wise that is backwards — `:` (0x3a) sorts before `a` (0x61) — but it is
// what a human sort produces, and what every collation library produces, since
// punctuation is weak: compare `acme…` against `webr…` and `a` wins.
//
// So punctuation is dropped for the primary comparison and the raw strings
// break the tie. That is the whole of it: no locale tables, no case folding
// (every name here is lower-case by rule), nothing that could disagree with
// itself between two machines. What matters is that it is DETERMINISTIC and
// that it agrees with the order the files are already in — a sort that
// disagreed would reorder a hundred lines the first time warrant wrote one.
//
// Returns <0, 0 or >0 like strings.Compare.
func Collate(a, b string) int {
	if c := strings.Compare(fold(a), fold(b)); c != 0 {
		return c
	}
	return strings.Compare(a, b)
}

// fold drops the characters a name uses as SEPARATORS rather than as content:
// the colons of a role name, the dots of a scope qualifier, the slashes of a
// group path, the hyphens and underscores of a handle, and the `*` of a
// deprecated wildcard spelling.
func fold(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, c := range s {
		switch c {
		case ':', '.', '/', '-', '_', '*':
		default:
			b.WriteRune(c)
		}
	}
	return b.String()
}
