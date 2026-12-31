// Package search implements MyTube's full typo-tolerant, multilingual search engine:
// Devanagari transliteration, Hinglish phonetic matching, FTS5 candidate retrieval,
// Damerau-Levenshtein fuzzy matching, synonyms, inline operators, and suggestions.
package search

import (
	"regexp"
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

var devanagariVowels = map[rune]string{
	'अ': "a", 'आ': "aa", 'इ': "i", 'ई': "ee", 'उ': "u", 'ऊ': "oo", 'ऋ': "ri",
	'ए': "e", 'ऐ': "ai", 'ओ': "o", 'औ': "au",
	'ऑ': "o", 'ऍ': "e",
}

var devanagariMatras = map[rune]string{
	'ा': "a", 'ि': "i", 'ी': "ee", 'ु': "u", 'ू': "oo", 'ृ': "ri",
	'े': "e", 'ै': "ai", 'ो': "o", 'ौ': "au", 'ं': "n", 'ः': "h",
	'ँ': "n", 'ॅ': "e", 'ॉ': "o", '्': "",
}

var devanagariConsonants = map[rune]string{
	'क': "k", 'ख': "kh", 'ग': "g", 'घ': "gh", 'ङ': "ng",
	'च': "ch", 'छ': "chh", 'ज': "j", 'झ': "jh", 'ञ': "ny",
	'ट': "t", 'ठ': "th", 'ड': "d", 'ढ': "dh", 'ण': "n",
	'त': "t", 'थ': "th", 'द': "d", 'ध': "dh", 'न': "n",
	'प': "p", 'फ': "ph", 'ब': "b", 'भ': "bh", 'म': "m",
	'य': "y", 'र': "r", 'ल': "l", 'व': "v",
	'श': "sh", 'ष': "sh", 'स': "s", 'ह': "h",
}

var devanagariNukta = map[rune]string{
	'क': "q", 'ख': "kh", 'ग': "gh", 'ज': "z", 'ड': "d", 'ढ': "dh", 'फ': "f",
}

var devanagariDigits = map[rune]string{
	'०': "0", '१': "1", '२': "2", '३': "3", '४': "4",
	'५': "5", '६': "6", '७': "7", '८': "8", '९': "9",
}

// TransliterateDevanagari converts Devanagari Hindi text to Latin script.
func TransliterateDevanagari(text string) string {
	if text == "" {
		return ""
	}
	hasDev := false
	for _, r := range text {
		if r >= 0x0900 && r <= 0x097F {
			hasDev = true
			break
		}
	}
	if !hasDev {
		return text
	}

	chars := []rune(text)
	var out strings.Builder
	for i := 0; i < len(chars); {
		c := chars[i]
		if i+2 < len(chars) && chars[i+1] == '्' {
			switch {
			case c == 'ज' && chars[i+2] == 'ञ':
				out.WriteString("gy")
				i += 3
				continue
			case c == 'क' && chars[i+2] == 'ष':
				out.WriteString("ksh")
				i += 3
				continue
			case c == 'त' && chars[i+2] == 'र':
				out.WriteString("tr")
				i += 3
				continue
			}
		}
		if v, ok := devanagariVowels[c]; ok {
			out.WriteString(v)
			i++
			continue
		}
		if base, ok := devanagariConsonants[c]; ok {
			step := 1
			if i+1 < len(chars) && chars[i+1] == '\u093C' { // nukta
				if nb, ok := devanagariNukta[c]; ok {
					base = nb
				}
				step = 2
			}
			if i+step < len(chars) {
				nxt := chars[i+step]
				if nxt == '्' {
					out.WriteString(base)
					i += step + 1
					continue
				}
				if m, ok := devanagariMatras[nxt]; ok {
					out.WriteString(base)
					out.WriteString(m)
					i += step + 1
					continue
				}
				_, nextCons := devanagariConsonants[nxt]
				_, nextVow := devanagariVowels[nxt]
				if nextCons || nextVow {
					out.WriteString(base)
					out.WriteByte('a')
					i += step
					continue
				}
			}
			out.WriteString(base)
			i += step
			continue
		}
		if m, ok := devanagariMatras[c]; ok {
			out.WriteString(m)
			i++
			continue
		}
		if d, ok := devanagariDigits[c]; ok {
			out.WriteString(d)
			i++
			continue
		}
		out.WriteRune(c)
		i++
	}
	return out.String()
}

type replacementRule struct {
	re  *regexp.Regexp
	rep string
}

var (
	splitReplacements = []replacementRule{
		{regexp.MustCompile(`\bind\s+as\b`), "indas"},
		{regexp.MustCompile(`\be[\s-]+way\b`), "eway"},
		{regexp.MustCompile(`\btally\s+prime\b`), "tallyprime"},
		{regexp.MustCompile(`\bgst\s+return\b`), "gst return"},
		{regexp.MustCompile(`\bincome\s+tax\s+return\b`), "itr"},
		{regexp.MustCompile(`\bbalance\s+sheet\b`), "balancesheet"},
	}
	nonAlnumRe  = regexp.MustCompile(`[^a-z0-9\s]`)
	multiSpace  = regexp.MustCompile(`\s+`)
	phonGnRe    = regexp.MustCompile(`\bgn`)
	phonCKRe    = regexp.MustCompile(`c(?:[aou]|\b)`)
	phonTrailRe = regexp.MustCompile(`[ah]+$`)
)

// NormalizeText transliterates Devanagari, strips diacritics, lowercases,
// joins common split terms, and collapses punctuation/whitespace.
func NormalizeText(text string) string {
	if text == "" {
		return ""
	}
	text = TransliterateDevanagari(text)
	decomposed := norm.NFKD.String(text)
	var b strings.Builder
	b.Grow(len(decomposed))
	for _, r := range decomposed {
		if !unicode.Is(unicode.Mn, r) {
			b.WriteRune(unicode.ToLower(r))
		}
	}
	s := b.String()
	for _, rule := range splitReplacements {
		s = rule.re.ReplaceAllString(s, rule.rep)
	}
	s = nonAlnumRe.ReplaceAllString(s, " ")
	s = multiSpace.ReplaceAllString(s, " ")
	return strings.TrimSpace(s)
}

// PhoneticCode generates a coarse phonetic key for Hinglish and sound-alike spellings.
func PhoneticCode(token string) string {
	if len(token) <= 1 {
		return token
	}
	t := strings.ToLower(token)
	t = phonGnRe.ReplaceAllString(t, "gy")
	replacer := strings.NewReplacer(
		"ph", "f",
		"w", "v",
		"sh", "s",
		"ee", "i",
		"oo", "u",
		"ou", "u",
		"ea", "i",
		"ie", "i",
		"kh", "k",
		"gh", "g",
		"ch", "c",
		"jh", "j",
		"th", "t",
		"dh", "d",
		"bh", "b",
		"ck", "k",
	)
	t = replacer.Replace(t)
	t = phonCKRe.ReplaceAllStringFunc(t, func(m string) string {
		if len(m) == 1 {
			return "k"
		}
		return "k" + m[1:]
	})

	// Collapse consecutive duplicate runes.
	var b strings.Builder
	var prev rune
	for i, r := range t {
		if i > 0 && r == prev {
			continue
		}
		b.WriteRune(r)
		prev = r
	}
	res := phonTrailRe.ReplaceAllString(b.String(), "")
	if res == "" {
		return token
	}
	return res
}

// DamerauLevenshtein computes the optimal string alignment distance between two strings.
func DamerauLevenshtein(a, b string) int {
	ra := []rune(a)
	rb := []rune(b)
	la, lb := len(ra), len(rb)
	if la == 0 {
		return lb
	}
	if lb == 0 {
		return la
	}

	d := make([][]int, la+1)
	for i := range d {
		d[i] = make([]int, lb+1)
		d[i][0] = i
	}
	for j := 0; j <= lb; j++ {
		d[0][j] = j
	}

	for i := 1; i <= la; i++ {
		for j := 1; j <= lb; j++ {
			cost := 1
			if ra[i-1] == rb[j-1] {
				cost = 0
			}
			val := min(d[i-1][j]+1, d[i][j-1]+1, d[i-1][j-1]+cost)
			if i > 1 && j > 1 && ra[i-1] == rb[j-2] && ra[i-2] == rb[j-1] {
				if trans := d[i-2][j-2] + 1; trans < val {
					val = trans
				}
			}
			d[i][j] = val
		}
	}
	return d[la][lb]
}
