package bitext

import (
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Finding is one thing that does not match between a passage and its second column.
type Finding struct {
	Rule   string `json:"rule"`
	Level  string `json:"level"` // stop: blocks approval. look: worth a look.
	Text   string `json:"text"`
	Detail string `json:"detail"` // identifies the finding, so that "this is fine" holds for exactly this one
}

// Term is a line of a word list.
type Term struct {
	ID                   int64
	Kind                 string // fixed, forbidden, keep
	Source, Target, Note string
	Case                 bool
	key                  string // the beginning of the first word, to skip most lines quickly
}

// Prepare makes the checks fast for long word lists.
func Prepare(terms []Term) []Term {
	for i := range terms {
		if w := fold(Words(terms[i].Source)); len(w) > 0 {
			r := []rune(w[0])
			terms[i].key = string(r[:min(len(r), 3)])
		}
	}
	return terms
}

// Pair is what the checks look at.
type Pair struct {
	Source, Target string
	From, To       string // languages
	Kind           string // translation, plain, explain, own
	Terms          []Term
	Changed        bool // the source changed after the second column was written
}

// RuleNames are shown in the check list.
var RuleNames = map[string]string{
	"missing": "Missing", "untouched": "Same as the source", "source": "Source has changed", "number": "Numbers and dates", "link": "Links and addresses", "placeholder": "Placeholders",
	"term": "Fixed words", "forbidden": "Forbidden words", "keep": "Names", "end": "End of the passage", "brackets": "Brackets and quotes", "spaces": "Spaces and doubles", "length": "Length", "uneven": "Same source, different text",
}

var (
	linkRe = regexp.MustCompile(`(?i)\bhttps?://[^\s<>"'“”«»（）()\[\]]+|\bwww\.[^\s<>"'“”«»（）()\[\]]+|[\p{L}0-9._%+-]+@[\p{L}0-9-]+(?:\.[\p{L}0-9-]+)+`)
	holdRe = regexp.MustCompile(`\{\{[^{}]{1,60}\}\}|\$?\{[^{}\s]{0,60}\}|%\([A-Za-z_][A-Za-z0-9_]{0,40}\)[sd]|%(?:\d+\$)?(?:\.\d+)?[sdfiuxXc@]\b|%%|</?[A-Za-z][A-Za-z0-9]{0,15}(?:\s[^<>]{0,200})?/?>|\[\[[^\[\]]{1,60}\]\]`)
	numRe  = regexp.MustCompile(`\p{Nd}+(?:[.,:/'’\x{00a0}\x{202f}\x{066b}\x{066c} \-–]?\p{Nd}+)*`)
	// hour, minutes and the first letter of am or pm
	clockRes = []*regexp.Regexp{
		regexp.MustCompile(`\b(\d{1,2}):(\d{2})\b(?:\s?([AaPp])\.?\s?[Mm]\b)?`),
		regexp.MustCompile(`\b(\d{1,2})\s?[hH]\s?(\d{2})\b`),
		regexp.MustCompile(`\b(\d{1,2})\.(\d{2})\s?Uhr`),
		regexp.MustCompile(`\b(\d{1,2})()\s?([AaPp])\.?\s?[Mm]\b`),
	}
	spaceRe = regexp.MustCompile(`[^\s]  +[^\s]`)
)

// digits turns every kind of decimal digit into 0-9.
func digits(s string) string {
	return strings.Map(func(r rune) rune {
		if r < 0x80 || !unicode.Is(unicode.Nd, r) {
			return r
		}
		z := r
		for unicode.Is(unicode.Nd, z-1) && r-z < 9 {
			z--
		}
		// blocks of digits start at a multiple of ten in every script but some mathematical ones
		if v, ok := digitValue(r); ok {
			return '0' + v
		}
		return '0' + (r - z)
	}, s)
}

func digitValue(r rune) (rune, bool) {
	for _, z := range []rune{0x660, 0x6f0, 0x7c0, 0x966, 0x9e6, 0xa66, 0xae6, 0xb66, 0xbe6, 0xc66, 0xce6, 0xd66, 0xde6, 0xe50, 0xed0, 0xf20, 0x1040, 0x17e0, 0x1810, 0xff10} {
		if r >= z && r < z+10 {
			return r - z, true
		}
	}
	return 0, false
}

// clocks takes the times out of a text, so that 6:30 pm, 18:30, 18.30 Uhr and 18 h 30 are the same, and 9:00 equals 9.
func clocks(s string) (rest string, out []string) {
	for _, re := range clockRes {
		s = re.ReplaceAllStringFunc(s, func(m string) string {
			g := append(re.FindStringSubmatch(m), "", "")
			h, _ := strconv.Atoi(g[1])
			min, half := g[2], strings.ToLower(g[3])
			if v, _ := strconv.Atoi(min); h > 24 || v > 59 {
				return m
			}
			switch {
			case half == "p" && h < 12:
				h += 12
			case half == "a" && h == 12:
				h = 0
			}
			t := strconv.Itoa(h)
			if min != "" && min != "00" {
				t += ":" + min
			}
			out = append(out, t)
			return " ; "
		})
	}
	return s, out
}

// numbers lists the numbers of a text in a form that is the same for 1,250.5 and 1.250,5 and 1 250,5.
// Dates and ranges come out as their parts, so that 2026-03-14 equals 14.03.2026.
func numbers(s string) []string {
	s = holdRe.ReplaceAllString(linkRe.ReplaceAllString(s, " "), " ")
	var out []string
	s, out = clocks(digits(s))
	for _, m := range numRe.FindAllString(s, -1) {
		out = append(out, number(digits(m))...)
	}
	return out
}

func number(m string) []string {
	type part struct {
		sep string
		d   string
	}
	var ps []part
	sep, cur := "", ""
	for _, r := range m {
		if r >= '0' && r <= '9' {
			cur += string(r)
			continue
		}
		ps = append(ps, part{sep, cur})
		sep, cur = string(r), ""
	}
	ps = append(ps, part{sep, cur})
	var out []string
	flush := func(i, d string) {
		i = strings.TrimLeft(i, "0")
		if i == "" {
			i = "0"
		}
		if d = strings.TrimRight(d, "0"); d != "" {
			i += "." + d
		}
		out = append(out, i)
	}
	group := func(s string) bool { return strings.Contains(".,'’\u00a0\u202f\u066c ", s) }
	decimal := func(s string) bool { return s == "." || s == "," || s == "\u066b" }
	for i := 0; i < len(ps); {
		whole := ps[i].d
		j := i + 1
		// thousands: one mark, three digits each time
		if j < len(ps) && group(ps[j].sep) && len(ps[i].d) <= 3 && len(ps[j].d) == 3 {
			mark := ps[j].sep
			k, w := j, whole
			for k < len(ps) && ps[k].sep == mark && len(ps[k].d) == 3 {
				w += ps[k].d
				k++
			}
			follow := k < len(ps) && ps[k].sep != mark && decimal(ps[k].sep)
			if k == len(ps) || follow || ps[k].sep != mark {
				// 1.250 alone may be a thousand or a decimal; both readings compare equal below
				if k-j == 1 && !follow && decimal(mark) {
					out = append(out, strings.TrimLeft(whole+ps[j].d, "0"))
					i = k
					continue
				}
				d := ""
				if follow {
					d = ps[k].d
					k++
				}
				flush(w, d)
				i = k
				continue
			}
		}
		// Indian grouping: 12,34,567
		if j+1 < len(ps) && ps[j].sep == "," && len(ps[i].d) <= 2 && len(ps[j].d) == 2 {
			k, w := j, whole
			for k < len(ps) && ps[k].sep == "," && len(ps[k].d) == 2 {
				w += ps[k].d
				k++
			}
			if k < len(ps) && ps[k].sep == "," && len(ps[k].d) == 3 {
				w += ps[k].d
				k++
				d := ""
				if k < len(ps) && ps[k].sep == "." {
					d = ps[k].d
					k++
				}
				flush(w, d)
				i = k
				continue
			}
		}
		// 14.03.2026 or 2.0.1: the same mark again and again separates parts
		if k := j; k < len(ps) && decimal(ps[k].sep) {
			for k < len(ps) && ps[k].sep == ps[j].sep {
				k++
			}
			if k-i >= 3 {
				for ; i < k; i++ {
					flush(ps[i].d, "")
				}
				continue
			}
		}
		if j < len(ps) && decimal(ps[j].sep) && (j+1 == len(ps) || !decimal(ps[j+1].sep)) {
			flush(whole, ps[j].d)
			i = j + 1
			continue
		}
		flush(whole, "")
		i = j
	}
	return out
}

// bag compares two lists regardless of order.
func bag(a, b []string) (missing, extra []string) {
	n := map[string]int{}
	for _, x := range b {
		n[x]++
	}
	for _, x := range a {
		if n[x] > 0 {
			n[x]--
		} else {
			missing = append(missing, x)
		}
	}
	for _, x := range b {
		if n[x] > 0 {
			n[x]--
			extra = append(extra, x)
		}
	}
	return
}

func links(s string) []string {
	out := linkRe.FindAllString(s, -1)
	for i := range out {
		out[i] = strings.TrimRight(out[i], ".,;:!?…。，、؟»”’")
	}
	return out
}

// month names let "14 March" match "14.3."
var months = func() map[string]string {
	m := map[string]string{}
	for _, line := range []string{
		"january february march april may june july august september october november december",
		"januar februar märz april mai juni juli august september oktober november dezember",
		"janvier février mars avril mai juin juillet août septembre octobre novembre décembre",
		"enero febrero marzo abril mayo junio julio agosto septiembre octubre noviembre diciembre",
		"gennaio febbraio marzo aprile maggio giugno luglio agosto settembre ottobre novembre dicembre",
		"janeiro fevereiro março abril maio junho julho agosto setembro outubro novembro dezembro",
		"januari februari maart april mei juni juli augustus september oktober november december",
		"января февраля марта апреля мая июня июля августа сентября октября ноября декабря",
		"stycznia lutego marca kwietnia maja czerwca lipca sierpnia września października listopada grudnia",
		"يناير فبراير مارس أبريل مايو يونيو يوليو أغسطس سبتمبر أكتوبر نوفمبر ديسمبر",
		"জানুয়ারি ফেব্রুয়ারি মার্চ এপ্রিল মে জুন জুলাই আগস্ট সেপ্টেম্বর অক্টোবর নভেম্বর ডিসেম্বর",
		"ocak şubat mart nisan mayıs haziran temmuz ağustos eylül ekim kasım aralık",
	} {
		for i, w := range strings.Fields(line) {
			m[w] = fmt.Sprint(i + 1)
		}
	}
	return m
}()

func monthNumbers(s string) map[string]bool {
	out := map[string]bool{}
	for _, w := range fold(Words(s)) {
		if n, ok := months[w]; ok {
			out[n] = true
		}
	}
	return out
}

// Has reports whether a phrase stands in a text as whole words. Upper and lower case count only when asked.
func Has(text, phrase string, matchCase bool) bool { return count(text, phrase, matchCase) > 0 }

func count(text, phrase string, matchCase bool) int {
	t, p := Words(text), Words(phrase)
	if len(p) == 0 {
		return 0
	}
	if !matchCase {
		t, p = fold(t), fold(p)
	}
	n := 0
	for i := 0; i+len(p) <= len(t); i++ {
		ok := true
		for j := range p {
			if t[i+j] != p[j] {
				ok = false
				break
			}
		}
		if ok {
			n++
			i += len(p) - 1
		}
	}
	return n
}

// hasForm also accepts endings, because words change in a sentence: "contract" is found in "contracts".
func hasForm(text, phrase string, matchCase bool) bool {
	if Has(text, phrase, matchCase) {
		return true
	}
	t, p := Words(text), Words(phrase)
	if len(p) == 0 {
		return false
	}
	if !matchCase {
		t, p = fold(t), fold(p)
	}
	for i := 0; i+len(p) <= len(t); i++ {
		ok := true
		for j := range p {
			if t[i+j] == p[j] {
				continue
			}
			n := utf8.RuneCountInString(p[j])
			stem := []rune(p[j])
			if n >= 5 {
				stem = stem[:n-1]
			}
			if n < 4 || !strings.HasPrefix(t[i+j], string(stem)) || utf8.RuneCountInString(t[i+j]) > n+4 {
				ok = false
				break
			}
		}
		if ok {
			return true
		}
	}
	return false
}

func lastMark(s string) string {
	s = strings.TrimRight(strings.TrimRightFunc(s, unicode.IsSpace), closers+"*_`")
	r, _ := utf8.DecodeLastRuneInString(s)
	switch r {
	case '.', '。', '۔', '।', '॥', '։', '።', '។', '၊', '။', '｡':
		return "a full stop"
	case '?', '？', '؟', '\u037e':
		return "a question mark"
	case '!', '！':
		return "an exclamation mark"
	case ':', '：':
		return "a colon"
	case '…':
		return "an ellipsis"
	case ',', '，', '、', '،':
		return "a comma"
	case ';', '；', '؛':
		return "a semicolon"
	}
	return "no mark"
}

func quoteAll(list []string) string {
	for i := range list {
		list[i] = "“" + list[i] + "”"
	}
	return strings.Join(list, ", ")
}

// Check compares one passage with its second column. It uses rules only, no language model.
func Check(p Pair) []Finding {
	var out []Finding
	add := func(rule, level, detail, format string, args ...any) {
		out = append(out, Finding{rule, level, fmt.Sprintf(format, args...), detail})
	}
	if strings.TrimSpace(p.Target) == "" {
		add("missing", "stop", "", "Nothing is written here yet.")
		return out
	}
	src, dst := p.Source, p.Target
	if p.Changed {
		add("source", "stop", Hash(src), "The source changed after this was written. Compare and save again.")
	}
	low := strings.ToLower(src)
	lowDst := strings.ToLower(dst)
	for _, t := range p.Terms {
		if t.Kind == "forbidden" && strings.Contains(lowDst, t.key) && Has(dst, t.Source, t.Case) {
			use := ""
			if t.Target != "" {
				use = " Use “" + t.Target + "”."
			}
			add("forbidden", "stop", t.Source, "“%s” is on the list of forbidden words.%s", t.Source, use)
		}
	}
	if p.Kind == "explain" || p.Kind == "own" {
		return out
	}
	translation := p.Kind == "translation"
	if translation && Hash(src) == Hash(dst) && hasLetters(src) && !kept(src, p.Terms) {
		add("untouched", "look", Hash(src), "The second column is the same as the source.")
	}
	a, b := links(src), links(dst)
	if miss, extra := bag(a, b); len(miss)+len(extra) > 0 {
		if len(miss) > 0 {
			add("link", "stop", strings.Join(miss, " "), "Missing: %s.", strings.Join(miss, ", "))
		}
		if len(extra) > 0 {
			add("link", "stop", "+"+strings.Join(extra, " "), "Not in the source: %s.", strings.Join(extra, ", "))
		}
	}
	if miss, extra := bag(holdRe.FindAllString(src, -1), holdRe.FindAllString(dst, -1)); len(miss)+len(extra) > 0 {
		if len(miss) > 0 {
			add("placeholder", "stop", strings.Join(miss, " "), "Missing: %s.", strings.Join(miss, ", "))
		}
		if len(extra) > 0 {
			add("placeholder", "stop", "+"+strings.Join(extra, " "), "Not in the source: %s.", strings.Join(extra, ", "))
		}
	}
	miss, extra := bag(numbers(src), numbers(dst))
	ms, md := monthNumbers(src), monthNumbers(dst)
	miss, extra = drop(miss, md), drop(extra, ms)
	if len(miss) > 0 && p.Kind != "plain" || len(extra) > 0 {
		var say []string
		if len(miss) > 0 {
			say = append(say, "in the source only: "+strings.Join(miss, ", "))
		}
		if len(extra) > 0 {
			say = append(say, "in the second column only: "+strings.Join(extra, ", "))
		}
		s := strings.Join(say, "; ")
		add("number", "look", s, "%s.", strings.ToUpper(s[:1])+s[1:])
	}
	for _, t := range p.Terms {
		if !strings.Contains(low, t.key) {
			continue
		}
		switch t.Kind {
		case "keep":
			if n, m := count(src, t.Source, true), count(dst, t.Source, true); n > 0 && m == 0 && !strings.Contains(dst, t.Source) {
				add("keep", "stop", t.Source, "“%s” should stay as it is.", t.Source)
			}
		case "fixed":
			if !translation || !hasForm(src, t.Source, t.Case) {
				continue
			}
			alts := strings.Split(t.Target, "|")
			ok := false
			for i := range alts {
				alts[i] = strings.TrimSpace(alts[i])
				ok = ok || hasForm(dst, alts[i], t.Case) || alts[i] != "" && glued(p.To) && strings.Contains(strings.ToLower(dst), strings.ToLower(alts[i]))
			}
			if !ok {
				add("term", "look", t.Source, "“%s” should be written as %s.", t.Source, strings.ReplaceAll(quoteAll(alts), "”, “", "” or “"))
			}
		}
	}
	if translation {
		if x, y := lastMark(src), lastMark(dst); x != y && !(p.To == "th" || p.To == "lo") {
			add("end", "look", x+"/"+y, "The source ends with %s, the second column with %s.", x, y)
		}
	}
	for _, pr := range []string{"()", "[]", "«»", "“”", "「」", "『』", "（）", "【】"} {
		rs := []rune(pr)
		o, c := strings.Count(dst, string(rs[0])), strings.Count(dst, string(rs[1]))
		so, sc := strings.Count(src, string(rs[0])), strings.Count(src, string(rs[1]))
		if o != c && so == sc && !(pr == "“”" && strings.Contains(dst, "„")) {
			add("brackets", "look", pr, "%s and %s do not pair up.", string(rs[0]), string(rs[1]))
		}
	}
	if spaceRe.MatchString(dst) && !spaceRe.MatchString(src) {
		add("spaces", "look", "double", "There are two spaces in a row.")
	}
	ws := Words(dst)
	for i := 1; i < len(ws); i++ {
		if utf8.RuneCountInString(ws[i]) > 2 && !ideograph([]rune(ws[i])[0]) && ws[i] == ws[i-1] && strings.Contains(dst, ws[i]+" "+ws[i]) && !strings.Contains(src, ws[i]+" "+ws[i]) && unicode.IsLetter([]rune(ws[i])[0]) {
			add("spaces", "look", ws[i], "“%s” stands twice in a row.", ws[i])
			break
		}
	}
	if x, y := weight(src), weight(dst); translation && x >= 40 && (y*4 < x || y > x*4) {
		say := "much shorter"
		if y > x {
			say = "much longer"
		}
		add("length", "look", say, "The second column is %s than the source.", say)
	}
	return out
}

func glued(lang string) bool {
	switch lang {
	case "zh", "zh-Hant", "ja", "ko", "th", "lo", "km", "my":
		return true
	}
	return false
}

func drop(list []string, months map[string]bool) []string {
	var out []string
	for _, x := range list {
		if !months[x] {
			out = append(out, x)
		}
	}
	return out
}

// weight counts characters, with ideographs as two and a half letters.
func weight(s string) int {
	n := 0
	for _, r := range s {
		if ideograph(r) && r >= 0x2e80 {
			n += 5
		} else {
			n += 2
		}
	}
	return n / 2
}

func hasLetters(s string) bool {
	s = holdRe.ReplaceAllString(linkRe.ReplaceAllString(s, ""), "")
	return strings.IndexFunc(s, unicode.IsLetter) >= 0
}

// kept reports whether a passage consists of names that stay as they are.
func kept(s string, terms []Term) bool {
	for _, t := range terms {
		if t.Kind == "keep" {
			s = strings.ReplaceAll(s, t.Source, "")
		}
	}
	return !hasLetters(s)
}

// Hints returns the lines of the word lists that matter for a passage.
func Hints(source string, terms []Term) []Term {
	var out []Term
	low := strings.ToLower(source)
	for _, t := range terms {
		if t.Kind != "forbidden" && !strings.Contains(low, t.key) {
			continue
		}
		if t.Kind == "forbidden" || t.Kind == "keep" && strings.Contains(source, t.Source) || t.Kind == "fixed" && hasForm(source, t.Source, t.Case) {
			out = append(out, t)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Kind == "fixed" && out[j].Kind != "fixed" })
	return out
}

// Open drops findings that a person marked as fine.
func Open(list []Finding, fine map[string]bool) (open, waived []Finding) {
	for _, f := range list {
		if fine[f.Key()] && f.Rule != "missing" {
			waived = append(waived, f)
		} else {
			open = append(open, f)
		}
	}
	return
}

// Key identifies a finding.
func (f Finding) Key() string { return f.Rule + ":" + Hash(f.Detail) }
