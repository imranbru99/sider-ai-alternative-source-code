package bitext

import (
	"crypto/sha256"
	"encoding/hex"
	"sort"
	"strings"
	"unicode"
)

// Hash identifies a source passage regardless of spaces.
func Hash(s string) string {
	h := sha256.Sum256([]byte(strings.Join(strings.Fields(s), " ")))
	return hex.EncodeToString(h[:12])
}

func ideograph(r rune) bool {
	return r >= 0x2e80 && r < 0xa4d0 || r >= 0xac00 && r < 0xd7b0 || r >= 0x20000 && r < 0x32000 ||
		r >= 0x0e00 && r < 0x0f00 || r >= 0x1000 && r < 0x10a0 || r >= 0x1780 && r < 0x1800
}

// Words cuts a text into words and marks. Scripts without spaces give one part per character.
func Words(s string) []string {
	var out []string
	rs := []rune(s)
	for i := 0; i < len(rs); {
		r := rs[i]
		j := i + 1
		switch {
		case unicode.IsSpace(r):
			i++
			continue
		case ideograph(r):
			for j < len(rs) && joined(rs[j-1], rs[j]) {
				j++
			}
		case unicode.IsLetter(r) || unicode.IsDigit(r) || unicode.Is(unicode.M, r):
			for j < len(rs) && !ideograph(rs[j]) && (unicode.IsLetter(rs[j]) || unicode.IsDigit(rs[j]) || unicode.Is(unicode.M, rs[j]) || rs[j] == 0x200d || rs[j] == 0x200c ||
				(rs[j] == '\'' || rs[j] == '’') && j+1 < len(rs) && unicode.IsLetter(rs[j+1])) {
				j++
			}
		default:
			for j < len(rs) && joined(rs[j-1], rs[j]) {
				j++
			}
		}
		out = append(out, string(rs[i:j]))
		i = j
	}
	return out
}

func fold(words []string) []string {
	out := make([]string, len(words))
	for i, w := range words {
		out[i] = strings.ToLower(w)
	}
	return out
}

// Like measures how much two word lists have in common, from 0 to 100, with word order counted.
func like(a, b []string) int {
	if len(a) == 0 || len(b) == 0 {
		return 0
	}
	n := len(a) + len(b)
	if len(a) > 400 {
		a = a[:400]
	}
	if len(b) > 400 {
		b = b[:400]
	}
	return min(100, 200*lcs(a, b)/min(n, len(a)+len(b)))
}

func lcs(a, b []string) int {
	row := make([]int, len(b)+1)
	for i := range a {
		diag := 0
		for j := range b {
			up := row[j+1]
			if a[i] == b[j] {
				row[j+1] = diag + 1
			} else if row[j] > up {
				row[j+1] = row[j]
			}
			diag = up
		}
	}
	return row[len(b)]
}

// Similar compares two passages, 0 to 100. Only equal passages reach 100.
func Similar(a, b string) int {
	if Hash(a) == Hash(b) {
		return 100
	}
	return min(99, like(fold(Words(a)), fold(Words(b))))
}

// Piece is a part of a marked difference.
type Piece struct {
	Op   string // "", "del" or "ins"
	Text string
}

// Diff marks what changed from a to b, word by word.
func Diff(a, b string) []Piece {
	a, b = strings.ToValidUTF8(a, ""), strings.ToValidUTF8(b, "")
	x, y := spaced(a), spaced(b)
	if len(x)*len(y) > 4_000_000 {
		return []Piece{{"del", a}, {"ins", b}}
	}
	t := make([][]int32, len(x)+1)
	for i := range t {
		t[i] = make([]int32, len(y)+1)
	}
	for i := len(x) - 1; i >= 0; i-- {
		for j := len(y) - 1; j >= 0; j-- {
			if x[i] == y[j] {
				t[i][j] = t[i+1][j+1] + 1
			} else {
				t[i][j] = max(t[i+1][j], t[i][j+1])
			}
		}
	}
	var out []Piece
	add := func(op, s string) {
		if n := len(out); n > 0 && out[n-1].Op == op {
			out[n-1].Text += s
		} else {
			out = append(out, Piece{op, s})
		}
	}
	i, j := 0, 0
	for i < len(x) || j < len(y) {
		switch {
		case i < len(x) && j < len(y) && x[i] == y[j]:
			add("", x[i])
			i++
			j++
		case i < len(x) && (j == len(y) || t[i+1][j] >= t[i][j+1]):
			add("del", x[i])
			i++
		default:
			add("ins", y[j])
			j++
		}
	}
	return out
}

// spaced is Words with the spaces kept as parts of their own.
func spaced(s string) []string {
	var out []string
	rest := s
	for _, w := range Words(s) {
		i := strings.Index(rest, w)
		if i > 0 {
			out = append(out, rest[:i])
		}
		out = append(out, w)
		rest = rest[i+len(w):]
	}
	if rest != "" {
		out = append(out, rest)
	}
	return out
}

// Entry is one approved pair in the memory.
type Entry struct {
	ID             int64
	Source, Target string
	words          []string
}

// Memory finds approved passages by similarity.
type Memory struct {
	entries []Entry
	by      map[string][]int32
}

// NewMemory builds the word index.
func NewMemory(entries []Entry) *Memory {
	m := &Memory{entries: entries, by: map[string][]int32{}}
	for i := range m.entries {
		e := &m.entries[i]
		e.words = fold(Words(e.Source))
		seen := map[string]bool{}
		for _, w := range e.words {
			if !seen[w] {
				seen[w] = true
				m.by[w] = append(m.by[w], int32(i))
			}
		}
	}
	return m
}

// Hit is a passage from the memory with its likeness in percent.
type Hit struct {
	Entry
	Score int
	Diff  []Piece // from the remembered source to the new one
}

// Find returns the best entries at or above the given likeness.
func (m *Memory) Find(source string, atLeast, limit int) []Hit {
	words := fold(Words(source))
	shared := map[int32]int{}
	uniq := map[string]bool{}
	for _, w := range words {
		if !uniq[w] {
			uniq[w] = true
			for _, i := range m.by[w] {
				shared[i]++
			}
		}
	}
	type cand struct {
		i int32
		n int
	}
	var cs []cand
	for i, n := range shared {
		e := m.entries[i]
		if s, l := min(len(words), len(e.words)), max(len(words), len(e.words)); 200*s/(s+l) < atLeast || n*100 < len(uniq)*atLeast/3 {
			continue
		}
		cs = append(cs, cand{i, n})
	}
	sort.Slice(cs, func(a, b int) bool { return cs[a].n > cs[b].n || cs[a].n == cs[b].n && cs[a].i > cs[b].i })
	var out []Hit
	h := Hash(source)
	for _, c := range cs[:min(len(cs), 60)] {
		e := m.entries[c.i]
		score := min(99, like(e.words, words))
		if Hash(e.Source) == h {
			score = 100
		}
		if score >= atLeast {
			out = append(out, Hit{Entry: e, Score: score})
		}
	}
	sort.SliceStable(out, func(a, b int) bool { return out[a].Score > out[b].Score })
	out = out[:min(len(out), limit)]
	for i := range out {
		if out[i].Score < 100 {
			out[i].Diff = Diff(out[i].Source, source)
		}
	}
	return out
}

// Step says what happens to one passage when a new version of the source arrives.
type Step struct {
	Old, New int // index into the old and new list, -1 for none
	Kind     string
	Score    int
}

// Align compares two versions passage by passage: same, changed, new and gone.
func Align(old, now []string) []Step {
	a, b := make([]string, len(old)), make([]string, len(now))
	for i, s := range old {
		a[i] = Hash(s)
	}
	for i, s := range now {
		b[i] = Hash(s)
	}
	var out []Step
	lo := 0
	for lo < len(a) && lo < len(b) && a[lo] == b[lo] {
		out = append(out, Step{lo, lo, "same", 100})
		lo++
	}
	hiA, hiB := len(a), len(b)
	for hiA > lo && hiB > lo && a[hiA-1] == b[hiB-1] {
		hiA--
		hiB--
	}
	// passages that stand once in both versions are fixed points, in the longest run that keeps the order
	pairs := anchors(a[lo:hiA], b[lo:hiB])
	i, j := lo, lo
	for _, p := range append(pairs, [2]int{hiA - lo, hiB - lo}) {
		out = append(out, between(old, now, a, b, i, lo+p[0], j, lo+p[1])...)
		if lo+p[0] < hiA {
			out = append(out, Step{lo + p[0], lo + p[1], "same", 100})
		}
		i, j = lo+p[0]+1, lo+p[1]+1
	}
	for k := 0; hiA+k < len(a); k++ {
		out = append(out, Step{hiA + k, hiB + k, "same", 100})
	}
	return out
}

func anchors(a, b []string) [][2]int {
	ca, cb, at := map[string]int{}, map[string]int{}, map[string]int{}
	for _, h := range a {
		ca[h]++
	}
	for j, h := range b {
		cb[h]++
		at[h] = j
	}
	var ps [][2]int
	for i, h := range a {
		if ca[h] == 1 && cb[h] == 1 {
			ps = append(ps, [2]int{i, at[h]})
		}
	}
	// longest increasing run
	tails, prev := []int{}, make([]int, len(ps))
	for k, p := range ps {
		n := sort.Search(len(tails), func(x int) bool { return ps[tails[x]][1] >= p[1] })
		prev[k] = -1
		if n > 0 {
			prev[k] = tails[n-1]
		}
		if n == len(tails) {
			tails = append(tails, k)
		} else {
			tails[n] = k
		}
	}
	out := make([][2]int, len(tails))
	if len(tails) > 0 {
		for k, n := tails[len(tails)-1], len(tails)-1; n >= 0; n-- {
			out[n] = ps[k]
			k = prev[k]
		}
	}
	return out
}

// between pairs the passages of one changed stretch.
func between(old, now, ha, hb []string, i, iEnd, j, jEnd int) []Step {
	n, m := iEnd-i, jEnd-j
	var out []Step
	if n > 0 && m > 0 && n*m <= 250_000 {
		aw, bw := make([][]string, n), make([][]string, m)
		for k := range aw {
			aw[k] = fold(Words(old[i+k]))
		}
		for k := range bw {
			bw[k] = fold(Words(now[j+k]))
		}
		score := make([][]int, n)
		best := make([][]int, n+1)
		for k := range best {
			best[k] = make([]int, m+1)
		}
		for x := n - 1; x >= 0; x-- {
			score[x] = make([]int, m)
			for y := m - 1; y >= 0; y-- {
				s := 0
				if ha[i+x] == hb[j+y] {
					s = 200
				} else if l, h := min(len(aw[x]), len(bw[y])), max(len(aw[x]), len(bw[y])); h > 0 && 200*l/(l+h) >= 50 {
					s = min(99, like(aw[x], bw[y]))
				}
				if s < 50 {
					s = 0
				}
				score[x][y] = s
				best[x][y] = max(best[x+1][y], best[x][y+1])
				if s > 0 {
					best[x][y] = max(best[x][y], s+best[x+1][y+1])
				}
			}
		}
		x, y := 0, 0
		for x < n && y < m {
			s := score[x][y]
			switch {
			case s > 0 && best[x][y] == s+best[x+1][y+1]:
				kind := "changed"
				if s == 200 {
					kind, s = "same", 100
				}
				out = append(out, Step{i + x, j + y, kind, s})
				x++
				y++
			case best[x][y] == best[x+1][y]:
				out = append(out, Step{i + x, -1, "gone", 0})
				x++
			default:
				out = append(out, Step{-1, j + y, "new", 0})
				y++
			}
		}
		i, j = i+x, j+y
	}
	for ; i < iEnd; i++ {
		out = append(out, Step{i, -1, "gone", 0})
	}
	for ; j < jEnd; j++ {
		out = append(out, Step{-1, j, "new", 0})
	}
	return out
}
