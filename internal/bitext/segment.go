package bitext

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// Limits on what one text may hold.
const (
	MaxText     = 400_000 // characters
	MaxPassages = 5_000
	longPassage = 900 // characters; longer passages are cut at the next natural place
)

// Block is a paragraph, heading, list item or quotation of the source.
type Block struct {
	Kind string // h1, h2, h3, p, li, quote
	Text string
}

// Passage is one numbered piece of the source.
type Passage struct {
	Kind string
	Para int // blocks are counted from 1
	Text string
}

// Clean makes one line of text out of anything: spaces are joined, control and direction override characters go.
func Clean(s string) string {
	var b strings.Builder
	space := false
	for _, r := range s {
		switch {
		case r == utf8.RuneError || r == 0xfeff || r == 0xad:
			continue
		case r >= 0x202a && r <= 0x202e || r >= 0x2066 && r <= 0x2069:
			continue // embedded overrides could make a text read differently from what it says
		case r == '\u00a0' || r == '\u202f':
			if b.Len() > 0 && !space {
				b.WriteRune(r)
			}
			continue
		case unicode.IsSpace(r):
			space = true
			continue
		case unicode.IsControl(r):
			continue
		}
		if space && b.Len() > 0 {
			b.WriteByte(' ')
		}
		space = false
		b.WriteRune(r)
	}
	return strings.TrimRightFunc(b.String(), unicode.IsSpace)
}

var abbreviations = func() map[string]map[string]bool {
	src := map[string]string{
		"":   "etc vs al fig figs no nos vol pp p ed eds cf approx tel ca st dr mr mrs ms prof jr sr inc ltd co corp e.g i.e a.m p.m u.s u.k ph.d",
		"en": "gen col capt lt sgt rev hon gov sen rep mt ft ave blvd rd jan feb mar apr jun jul aug sep sept oct nov dec dept est min max",
		"de": "z.b d.h u.a bzw usw ggf evtl inkl exkl nr str abs art s hr fr bspw vgl sog zzgl o.ä u.u i.d.r z.t mio mrd geb gest std tgl jan feb aug sept okt nov dez",
		"fr": "m mm mme mlle mlles me mgr art av bd c.-à-d env ex p.ex janv févr avr juil sept oct nov déc tél n° éd vol chap",
		"es": "sr sra srta dra d dña ud uds pág págs p.ej núm av avda aprox tel art cap ee.uu",
		"it": "sig sig.ra sigg dott dott.ssa ing avv pag pagg es p.es art tel ecc n cap",
		"pt": "sr sra dra exmo exma pág págs p.ex av tel art cap núm n.º",
		"nl": "dhr mevr mw drs ir ing bijv d.w.z nl o.a enz blz nr art ca m.b.t t.a.v",
		"ru": "г гг ул д кв стр см т.е т.к т.д т.п др руб коп тыс млн млрд им проф акад",
		"uk": "м вул буд кв стор див т.д т.п ін грн коп тис млн млрд ім проф",
		"pl": "np tzn tzw itd itp ul nr prof inż mgr godz str ok zł r",
		"tr": "dr prof sn vb vs bkz yy cad sok no örn",
		"cs": "např tzn tzv atd apod č str ul mj ing mgr prof hod kč",
		"sv": "t.ex bl.a d.v.s osv m.m ca kl nr s.k",
		"da": "f.eks bl.a dvs osv ca kl nr m.m",
		"no": "f.eks bl.a dvs osv ca kl nr m.m",
		"fi": "esim ks ym jne mm nro n klo",
	}
	out := map[string]map[string]bool{}
	for l, words := range src {
		out[l] = map[string]bool{}
		for _, w := range strings.Fields(words) {
			out[l][w] = true
		}
	}
	return out
}()

// languages that write "3." for "third"
var ordinals = map[string]bool{"de": true, "da": true, "no": true, "fi": true, "cs": true, "sk": true, "sl": true, "hr": true, "sr": true, "hu": true, "et": true, "lv": true, "pl": true, "tr": true}

const (
	enders     = ".!?…؟۔։።।॥။៕។༎"
	wideEnders = "。！？｡"
	closers    = `"'”’»›)]}」』）】》〉〕`
)

// Sentences cuts one block into sentences. Nothing is lost: joining the parts gives the block back, apart from spaces.
func Sentences(text, lang string) []string {
	rs := []rune(text)
	l, _ := FindLang(lang)
	base, _, _ := strings.Cut(l.Code, "-")
	var out []string
	start := 0
	take := func(end int) {
		if s := strings.TrimSpace(string(rs[start:end])); s != "" {
			out = append(out, long(s)...)
		}
		start = end
	}
	for i := 0; i < len(rs); i++ {
		wide := strings.ContainsRune(wideEnders, rs[i])
		greek := base == "el" && (rs[i] == ';' || rs[i] == '\u037e')
		if !wide && !greek && !strings.ContainsRune(enders, rs[i]) {
			continue
		}
		dot := i
		for i+1 < len(rs) && (strings.ContainsRune(enders+wideEnders, rs[i+1]) || strings.ContainsRune(closers, rs[i+1])) {
			i++
			if strings.ContainsRune(wideEnders, rs[i]) {
				wide = true
			}
		}
		end := i + 1
		if end >= len(rs) {
			break
		}
		if wide {
			// a quotation inside a sentence goes on after the bracket: 「はい。」と言った
			if strings.ContainsRune(closers, rs[i]) && strings.ContainsRune("と、，,", rs[end]) {
				continue
			}
			take(end)
			continue
		}
		if !unicode.IsSpace(rs[end]) {
			continue
		}
		next := end
		for next < len(rs) && unicode.IsSpace(rs[next]) {
			next++
		}
		if next == len(rs) {
			break
		}
		if rs[dot] == '.' && i == dot && !endsAt(rs, dot, next, base) {
			continue
		}
		if unicode.IsLower(rs[next]) { // "Stop!" he said. Wait … then go.
			continue
		}
		take(next)
		i = next - 1
	}
	take(len(rs))
	return out
}

// endsAt decides whether the single full stop at i ends a sentence.
func endsAt(rs []rune, i, next int, lang string) bool {
	from := i
	for from > 0 && !unicode.IsSpace(rs[from-1]) && !strings.ContainsRune("([{\"'“‘«„‚", rs[from-1]) {
		from--
	}
	word := strings.ToLower(string(rs[from:i]))
	if word == "" {
		return true
	}
	if abbreviations[""][word] || abbreviations[lang][word] {
		// "at 5 p.m. The" and "etc. The" can end a sentence; titles and numbers cannot
		switch word {
		case "etc", "usw", "ecc", "enz", "osv", "itd", "itp", "atd", "jne", "a.m", "p.m", "т.д", "т.п", "u.s", "u.k", "inc", "ltd", "co", "corp", "jr":
			return unicode.IsUpper(rs[next])
		}
		return false
	}
	letters, digits := 0, 0
	for _, r := range word {
		if unicode.IsLetter(r) {
			letters++
		} else if unicode.IsDigit(r) {
			digits++
		}
	}
	if letters == 1 && digits == 0 && len([]rune(word)) == 1 && unicode.IsUpper(rs[from]) {
		return false // initials: J. K. Rowling
	}
	if letters == 1 && digits == 0 && next+1 < len(rs) && unicode.IsLetter(rs[next]) && rs[next+1] == '.' {
		return false // z. B.
	}
	if digits > 0 && letters == 0 {
		if from == 0 {
			return false // "1. First point"
		}
		if ordinals[lang] && digits <= 2 {
			return false // am 3. Mai
		}
	}
	return true
}

// long cuts an overlong piece at a clause mark or a space, never inside a character.
func long(s string) []string {
	var out []string
	for {
		rs := []rune(s)
		if len(rs) <= longPassage {
			return append(out, s)
		}
		cut := 0
		for _, set := range []string{";；:：،؛、，,", " \u200b"} {
			for i := longPassage - 1; i > longPassage/2; i-- {
				if strings.ContainsRune(set, rs[i]) && (set[0] == ' ' || i+1 < len(rs) && (rs[i] > 0x2000 || unicode.IsSpace(rs[i+1]))) {
					cut = i + 1
					break
				}
			}
			if cut > 0 {
				break
			}
		}
		if cut == 0 {
			cut = longPassage
			for cut > longPassage/2 && joined(rs[cut-1], rs[cut]) {
				cut--
			}
		}
		out = append(out, strings.TrimSpace(string(rs[:cut])))
		s = strings.TrimSpace(string(rs[cut:]))
	}
}

// joined reports whether b belongs to the character that a began.
func joined(a, b rune) bool {
	return unicode.Is(unicode.M, b) || b == 0x200d || a == 0x200d || b >= 0xfe00 && b <= 0xfe0f || b >= 0x1f3fb && b <= 0x1f3ff || a >= 0x1f1e6 && a <= 0x1f1ff && b >= 0x1f1e6 && b <= 0x1f1ff ||
		a >= 0x0e40 && a <= 0x0e44 || a >= 0x0ec0 && a <= 0x0ec4 // Thai and Lao vowels that are written first
}

// Cut turns blocks into numbered passages, one per sentence or one per block.
func Cut(blocks []Block, lang string, sentences bool) []Passage {
	var out []Passage
	para := 0
	for _, b := range blocks {
		t := Clean(b.Text)
		if t == "" {
			continue
		}
		para++
		parts := []string{t}
		if sentences && !strings.HasPrefix(b.Kind, "h") {
			parts = Sentences(t, lang)
		} else {
			parts = long(t)
		}
		for _, p := range parts {
			out = append(out, Passage{b.Kind, para, p})
		}
	}
	return out
}

// Plain reads plain text: an empty line ends a paragraph. A text without empty lines has one paragraph per line.
func Plain(s string) []Block {
	s = strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\r", "\n")
	var out []Block
	sep := "\n"
	for _, l := range strings.Split(strings.Trim(s, "\n \t"), "\n") {
		if strings.TrimSpace(l) == "" {
			sep = "\n\n"
			break
		}
	}
	var cur []string
	flush := func() {
		if t := Clean(strings.Join(cur, "\n")); t != "" {
			out = append(out, Block{"p", t})
		}
		cur = nil
	}
	for _, l := range strings.Split(s, "\n") {
		if strings.TrimSpace(l) == "" {
			flush()
			continue
		}
		cur = append(cur, l)
		if sep == "\n" {
			flush()
		}
	}
	flush()
	return out
}

// Markdown reads headings, lists, quotations and paragraphs. Marks inside a line stay, so that they can be checked in the second column.
func Markdown(s string) []Block {
	s = strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\r", "\n")
	if strings.HasPrefix(s, "---\n") { // front matter is not part of the text
		if i := strings.Index(s[4:], "\n---"); i >= 0 {
			s = s[4+i+4:]
		}
	}
	var out []Block
	var cur []string
	kind, code := "p", false
	flush := func() {
		if t := Clean(strings.Join(cur, "\n")); t != "" {
			out = append(out, Block{kind, t})
		}
		cur, kind = nil, "p"
	}
	for _, line := range strings.Split(s, "\n") {
		t := strings.TrimSpace(line)
		if strings.HasPrefix(t, "```") || strings.HasPrefix(t, "~~~") {
			flush()
			code = !code
			continue
		}
		if code { // program code is not translated
			continue
		}
		switch {
		case t == "" || strings.Trim(t, "-") == "" && len(t) > 2 || strings.Trim(t, "*") == "" && len(t) > 2:
			flush()
		case t[0] == '#' && strings.HasPrefix(strings.TrimLeft(t, "#"), " "):
			flush()
			n := len(t) - len(strings.TrimLeft(t, "#"))
			out = append(out, Block{[]string{"h1", "h2", "h3"}[min(n, 3)-1], Clean(strings.Trim(t, "# "))})
		case strings.HasPrefix(t, "- ") || strings.HasPrefix(t, "* ") || strings.HasPrefix(t, "+ "):
			flush()
			kind, cur = "li", []string{t[2:]}
		case t[0] == '>':
			if kind != "quote" {
				flush()
				kind = "quote"
			}
			cur = append(cur, strings.TrimLeft(t, "> "))
		default:
			if kind == "quote" {
				flush()
			}
			cur = append(cur, t)
		}
	}
	flush()
	keep := out[:0]
	for _, b := range out {
		if b.Text != "" {
			keep = append(keep, b)
		}
	}
	return keep
}
