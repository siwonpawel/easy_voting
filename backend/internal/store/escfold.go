package store

import (
	"strings"
	"unicode"
)

// foldSpec holds, per ASCII base letter, the accented Latin letters folding onto
// it: ";" separates the groups, ":" the base letter from its letters. Uppercase
// variants are derived. It covers Latin-1 Supplement and Latin Extended-A (the
// scripts the contest sings in) plus the Extended-B letters the export uses.
const foldSpec = "a:àáâãäåāăąǎȁȃȧǟǡǻ" +
	";b:ƀḃḅḇ" +
	";c:çćĉċčƈ" +
	";d:ďḋḍḏ" +
	";e:èéêëēĕėęěȅȇȩ" +
	";g:ĝğġģǧǵ" +
	";h:ĥȟ" +
	";i:ìíîïĩīĭįǐȉȋɨ" +
	";j:ĵǰ" +
	";k:ķǩ" +
	";l:ĺļľŀ" +
	";m:ḿṁṃ" +
	";n:ñńņňŉǹɲ" +
	";o:òóôõöōŏőǒȍȏȫȭȯȱǫǭǿ" +
	";p:ṕṗ" +
	";r:ŕŗřȑȓɍ" +
	";s:śŝşšșȿ" +
	";t:ţťŧțȶ" +
	";u:ùúûüũūŭůűųǔȕȗưǖǘǚǜ" +
	";w:ŵẁẃẅẇẉẘ" +
	";y:ýÿŷȳẏẙ" +
	";z:źżžẑẓẕƶ"

// foldExpand holds the letters that fold to more than one ASCII letter.
var foldExpand = map[rune]string{
	'ß': "ss", 'æ': "ae", 'œ': "oe", 'þ': "th", 'ð': "d", 'ø': "o",
	'đ': "d", 'ħ': "h", 'ı': "i", 'ĸ': "k", 'ł': "l", 'ŋ': "n", 'ſ': "s",
}

// foldBase is the accented → base letter table built from foldSpec.
var foldBase = func() map[rune]rune {
	table := make(map[rune]rune)
	for _, group := range strings.Split(foldSpec, ";") {
		base, letters, ok := strings.Cut(group, ":")
		if !ok {
			continue
		}
		baseRune := []rune(base)[0]
		for _, letter := range letters {
			table[letter] = baseRune
			table[unicode.ToUpper(letter)] = baseRune
		}
	}
	return table
}()

var foldExpandAll = func() map[rune]string {
	table := make(map[rune]string, len(foldExpand)*2)
	for letter, ascii := range foldExpand {
		table[letter] = ascii
		table[unicode.ToUpper(letter)] = ascii
	}
	return table
}()

// FoldSearchToken returns the ASCII-folded lowercase form of s, the form the
// *_norm search columns of the ESC tables store: accented Latin letters become
// their base letters ("Käärijä" → "kaarija", "Željko Joksimović" → "zeljko
// joksimovic"), everything else is lowercased and non-Latin scripts are kept as
// they are. It is shared by cmd/escimport (which writes the columns) and the
// API layer (which folds the query tokens to compare against them), so both
// sides always agree.
func FoldSearchToken(s string) string {
	var builder strings.Builder
	builder.Grow(len(s))
	for _, r := range s {
		if r < unicode.MaxASCII {
			if 'A' <= r && r <= 'Z' {
				r += 'a' - 'A'
			}
			builder.WriteRune(r)
			continue
		}
		if base, ok := foldBase[r]; ok {
			builder.WriteRune(base)
			continue
		}
		if expansion, ok := foldExpandAll[r]; ok {
			builder.WriteString(expansion)
			continue
		}
		builder.WriteRune(unicode.ToLower(r))
	}
	return builder.String()
}
