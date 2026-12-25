package bitext

import (
	"bytes"
	"compress/zlib"
	"context"
	"encoding/ascii85"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"math"
	"sort"
	"strconv"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

// A small PDF reader for text only. It opens no attachments, runs no scripts, follows no links and starts no other program.
// Everything is limited: object count, nesting, unpacked bytes, pages, operators and time.
const (
	pdfObjects  = 200_000
	pdfNesting  = 40
	pdfUnpacked = 64 << 20 // all streams together
	pdfStream   = 16 << 20
	pdfPages    = 600
	pdfOps      = 4_000_000
	pdfForms    = 6 // forms inside forms
)

type (
	pdfName string
	pdfRef  int
	pdfDict map[string]any
	pdfStr  []byte
	pdfOp   string
)

type pdfObj struct {
	val    any
	stream []byte // raw, still packed
}

type pdfFile struct {
	ctx      context.Context
	data     []byte
	objs     map[int]pdfObj
	unpacked int64
	ops      int
	fonts    map[int]*pdfFont
	bad      int // characters without a known letter
	good     int
	blank    []int // pages without text
	broken   int
}

func pdfSpace(c byte) bool {
	return c == ' ' || c == '\n' || c == '\r' || c == '\t' || c == '\f' || c == 0
}
func pdfDelim(c byte) bool { return strings.IndexByte("()<>[]{}/%", c) >= 0 }

type pdfLex struct {
	b []byte
	i int
}

func (l *pdfLex) skip() {
	for l.i < len(l.b) {
		if c := l.b[l.i]; pdfSpace(c) {
			l.i++
		} else if c == '%' {
			for l.i < len(l.b) && l.b[l.i] != '\n' && l.b[l.i] != '\r' {
				l.i++
			}
		} else {
			return
		}
	}
}

var errPDF = errors.New("damaged")

// value reads one object or operator.
func (l *pdfLex) value(depth int) (any, error) {
	if depth > pdfNesting {
		return nil, errPDF
	}
	l.skip()
	if l.i >= len(l.b) {
		return nil, io.EOF
	}
	c := l.b[l.i]
	switch {
	case c == '/':
		l.i++
		var out []byte
		for l.i < len(l.b) && !pdfSpace(l.b[l.i]) && !pdfDelim(l.b[l.i]) {
			if l.b[l.i] == '#' && l.i+2 < len(l.b) {
				if v, err := strconv.ParseUint(string(l.b[l.i+1:l.i+3]), 16, 8); err == nil {
					out = append(out, byte(v))
					l.i += 3
					continue
				}
			}
			out = append(out, l.b[l.i])
			l.i++
		}
		return pdfName(out), nil
	case c == '(':
		return l.str(), nil
	case c == '<' && l.i+1 < len(l.b) && l.b[l.i+1] == '<':
		l.i += 2
		d := pdfDict{}
		for {
			l.skip()
			if l.i+1 < len(l.b) && l.b[l.i] == '>' && l.b[l.i+1] == '>' {
				l.i += 2
				return d, nil
			}
			k, err := l.value(depth + 1)
			if err != nil {
				return nil, errPDF
			}
			n, ok := k.(pdfName)
			if !ok {
				return nil, errPDF
			}
			v, err := l.ref(depth + 1)
			if err != nil {
				return nil, errPDF
			}
			d[string(n)] = v
		}
	case c == '<':
		end := bytes.IndexByte(l.b[l.i:min(len(l.b), l.i+1<<20)], '>')
		if end < 0 {
			return nil, errPDF
		}
		h := make([]byte, 0, end)
		for _, x := range l.b[l.i+1 : l.i+end] {
			if !pdfSpace(x) {
				h = append(h, x)
			}
		}
		l.i += end + 1
		if len(h)%2 == 1 {
			h = append(h, '0')
		}
		out := make([]byte, len(h)/2)
		if _, err := hex.Decode(out, h); err != nil {
			return pdfStr{}, nil
		}
		return pdfStr(out), nil
	case c == '[':
		l.i++
		arr := []any{}
		for {
			l.skip()
			if l.i < len(l.b) && l.b[l.i] == ']' {
				l.i++
				return arr, nil
			}
			v, err := l.ref(depth + 1)
			if err != nil {
				return nil, errPDF
			}
			arr = append(arr, v)
		}
	case c == ')' || c == '>' || c == ']' || c == '{' || c == '}':
		l.i++
		return pdfOp(string(c)), nil
	}
	from := l.i
	for l.i < len(l.b) && !pdfSpace(l.b[l.i]) && !pdfDelim(l.b[l.i]) {
		l.i++
	}
	w := string(l.b[from:l.i])
	if c >= '0' && c <= '9' || c == '-' || c == '+' || c == '.' {
		if f, err := strconv.ParseFloat(w, 64); err == nil && !math.IsNaN(f) && !math.IsInf(f, 0) {
			return f, nil
		}
		return 0.0, nil
	}
	switch w {
	case "true":
		return true, nil
	case "false":
		return false, nil
	case "null":
		return nil, nil
	}
	return pdfOp(w), nil
}

// ref reads a value that may be a reference such as "12 0 R".
func (l *pdfLex) ref(depth int) (any, error) {
	v, err := l.value(depth)
	n, ok := v.(float64)
	if err != nil || !ok || n < 0 || n != math.Trunc(n) || n > 1e9 {
		return v, err
	}
	save := l.i
	l.skip()
	from := l.i
	for l.i < len(l.b) && l.b[l.i] >= '0' && l.b[l.i] <= '9' {
		l.i++
	}
	if l.i > from && l.i-from < 6 {
		l.skip()
		if l.i < len(l.b) && l.b[l.i] == 'R' && (l.i+1 == len(l.b) || pdfSpace(l.b[l.i+1]) || pdfDelim(l.b[l.i+1])) {
			l.i++
			return pdfRef(int(n)), nil
		}
	}
	l.i = save
	return v, nil
}

func (l *pdfLex) str() pdfStr {
	l.i++
	depth := 1
	var out []byte
	for l.i < len(l.b) {
		c := l.b[l.i]
		l.i++
		switch c {
		case '(':
			depth++
		case ')':
			if depth--; depth == 0 {
				return out
			}
		case '\\':
			if l.i >= len(l.b) {
				return out
			}
			e := l.b[l.i]
			l.i++
			switch e {
			case 'n':
				c = '\n'
			case 'r':
				c = '\r'
			case 't':
				c = '\t'
			case 'b', 'f':
				c = ' '
			case '\r':
				if l.i < len(l.b) && l.b[l.i] == '\n' {
					l.i++
				}
				continue
			case '\n':
				continue
			default:
				if e >= '0' && e <= '7' {
					v := int(e - '0')
					for k := 0; k < 2 && l.i < len(l.b) && l.b[l.i] >= '0' && l.b[l.i] <= '7'; k++ {
						v = v*8 + int(l.b[l.i]-'0')
						l.i++
					}
					c = byte(v)
				} else {
					c = e
				}
			}
		}
		out = append(out, c)
	}
	return out
}

// PDF reads the text of a PDF, or says why that is not possible.
func PDF(ctx context.Context, data []byte) (Page, error) {
	pg := Page{}
	if i := bytes.Index(data[:min(len(data), 1024)], []byte("%PDF-")); i < 0 {
		return pg, problem("This is not a PDF file.")
	}
	f := &pdfFile{ctx: ctx, data: data, objs: map[int]pdfObj{}, fonts: map[int]*pdfFont{}}
	if err := f.scan(); err != nil {
		return pg, err
	}
	pages := f.pages()
	if len(pages) == 0 {
		return pg, problem("No pages were found in this PDF. The file may be damaged.")
	}
	var lines []pdfLine
	for i, p := range pages {
		if ctx.Err() != nil {
			return pg, problem("Reading this PDF took too long. Copy the text out of it and paste it instead.")
		}
		ls, err := f.page(p)
		if err != nil {
			return pg, err
		}
		if len(ls) == 0 {
			f.blank = append(f.blank, i+1)
		} else {
			ls[0].page = true
		}
		lines = append(lines, ls...)
	}
	if f.good+f.bad == 0 {
		return pg, problem("This PDF holds no text, only pictures of pages. Reading scans is not possible here. Run it through text recognition first or paste the text.")
	}
	if f.bad*20 > f.good {
		return pg, problem("The letters of this PDF are stored without their meaning, so the text would come out wrong. Copy the text from your PDF reader and check it, or ask for the original file.")
	}
	pg.Blocks = paragraphs(lines)
	if len(pg.Blocks) == 0 {
		return pg, problem("This PDF holds no readable text.")
	}
	pg.Notes = append(pg.Notes, "A PDF stores letters on a page, not paragraphs. Compare the order and the paragraph breaks with the original, above all where it has columns or tables.")
	if n := len(f.blank); n > 0 {
		s := make([]string, 0, 8)
		for _, p := range f.blank[:min(n, 8)] {
			s = append(s, strconv.Itoa(p))
		}
		more := ""
		if n > 8 {
			more = fmt.Sprintf(" and %d more", n-8)
		}
		pg.Notes = append(pg.Notes, "No text was found on page "+strings.Join(s, ", ")+more+". These may be pictures or empty pages.")
	}
	if f.bad > 0 {
		pg.Notes = append(pg.Notes, fmt.Sprintf("%d characters have no known letter and were left out.", f.bad))
	}
	if f.broken > 0 {
		pg.Notes = append(pg.Notes, fmt.Sprintf("%d parts of the file are damaged or packed in a way that is not supported. Text may be missing.", f.broken))
	}
	return pg, nil
}

// scan collects every object from the file itself instead of trusting its table of contents.
func (f *pdfFile) scan() error {
	b := f.data
	var packed []int
	tries := 0
	for i := 0; i < len(b); {
		j := bytes.Index(b[i:], []byte("obj"))
		if j < 0 {
			break
		}
		at := i + j
		i = at + 3
		if at >= 3 && string(b[at-3:at]) == "end" {
			continue
		}
		num, ok := headNumber(b, at)
		if !ok {
			continue
		}
		if len(f.objs) >= pdfObjects {
			return problem("This PDF holds more than %d objects. It was not read.", pdfObjects)
		}
		if tries++; (tries%512 == 0 || f.broken > 0) && f.ctx.Err() != nil {
			return problem("Reading this PDF took too long.")
		}
		if f.broken > 300 {
			return problem("This PDF is damaged in many places. It was not read any further.")
		}
		l := &pdfLex{b, at + 3}
		v, err := l.ref(0)
		if err != nil {
			f.broken++
			continue
		}
		o := pdfObj{val: v}
		end := l.i
		if d, ok := v.(pdfDict); ok {
			l.skip()
			if bytes.HasPrefix(b[l.i:], []byte("stream")) {
				s := l.i + 6
				if s < len(b) && b[s] == '\r' {
					s++
				}
				if s < len(b) && b[s] == '\n' {
					s++
				}
				n := -1
				if x, ok := d["Length"].(float64); ok && x >= 0 && x <= float64(len(b)-s) {
					n = int(x)
					if t := bytes.TrimLeft(b[s+n:min(len(b), s+n+20)], "\r\n \x00\t"); !bytes.HasPrefix(t, []byte("endstream")) {
						n = -1
					}
				}
				if n < 0 {
					if n = bytes.Index(b[s:], []byte("endstream")); n < 0 {
						n = len(b) - s
						f.broken++
					}
				}
				o.stream = b[s : s+n]
				end = s + n
				if d["Type"] == pdfName("ObjStm") {
					packed = append(packed, num)
				}
			}
			if d["Type"] == pdfName("XRef") && d["Encrypt"] != nil {
				return problem("This PDF is protected. Remove the protection in your PDF reader if you are allowed to, or paste the text.")
			}
		}
		f.objs[num] = o // the last version of an object counts
		i = max(end, at+3)
	}
	for i := 0; ; {
		j := bytes.Index(b[i:], []byte("trailer"))
		if j < 0 {
			break
		}
		i += j + 7
		if v, err := (&pdfLex{b, i}).value(0); err == nil {
			if d, ok := v.(pdfDict); ok && d["Encrypt"] != nil {
				return problem("This PDF is protected. Remove the protection in your PDF reader if you are allowed to, or paste the text.")
			}
		}
	}
	for _, num := range packed {
		o := f.objs[num]
		d := o.val.(pdfDict)
		body, err := f.unpack(o)
		if err != nil {
			if p, ok := err.(Problem); ok {
				return p
			}
			f.broken++
			continue
		}
		n, first := int(num64(f.get(d["N"]))), int(num64(f.get(d["First"])))
		if n < 0 || n > pdfObjects || first < 0 || first > len(body) {
			f.broken++
			continue
		}
		head := &pdfLex{body[:first], 0}
		for k := 0; k < n; k++ {
			a, e1 := head.value(0)
			o, e2 := head.value(0)
			an, ok1 := a.(float64)
			on, ok2 := o.(float64)
			if e1 != nil || e2 != nil || !ok1 || !ok2 || on < 0 || int(on) > len(body)-first {
				break
			}
			if len(f.objs) >= pdfObjects {
				return problem("This PDF holds more than %d objects. It was not read.", pdfObjects)
			}
			if _, there := f.objs[int(an)]; there {
				continue
			}
			if v, err := (&pdfLex{body, first + int(on)}).ref(0); err == nil {
				f.objs[int(an)] = pdfObj{val: v}
			}
		}
	}
	return nil
}

// headNumber reads "12 0 " backwards from the word obj.
func headNumber(b []byte, at int) (int, bool) {
	i := at
	back := func(ok func(byte) bool) int {
		from := i
		for i > 0 && ok(b[i-1]) && from-i < 12 {
			i--
		}
		return from - i
	}
	digit := func(c byte) bool { return c >= '0' && c <= '9' }
	back(pdfSpace)
	if back(digit) == 0 || back(pdfSpace) == 0 {
		return 0, false
	}
	end := i
	if back(digit) == 0 {
		return 0, false
	}
	n, err := strconv.Atoi(string(b[i:end]))
	return n, err == nil && n >= 0 && n < 10_000_000
}

func num64(v any) float64 { n, _ := v.(float64); return n }

// get follows references, a few steps at most.
func (f *pdfFile) get(v any) any {
	for range 10 {
		r, ok := v.(pdfRef)
		if !ok {
			return v
		}
		v = f.objs[int(r)].val
	}
	return nil
}

func (f *pdfFile) dict(v any) pdfDict { d, _ := f.get(v).(pdfDict); return d }

func (f *pdfFile) obj(v any) pdfObj {
	for range 10 {
		r, ok := v.(pdfRef)
		if !ok {
			return pdfObj{val: v}
		}
		o := f.objs[int(r)]
		if _, again := o.val.(pdfRef); !again {
			return o
		}
		v = o.val
	}
	return pdfObj{}
}

func (f *pdfFile) unpack(o pdfObj) ([]byte, error) {
	d, _ := o.val.(pdfDict)
	if o.stream == nil {
		return nil, errPDF
	}
	var filters []any
	switch v := f.get(d["Filter"]).(type) {
	case pdfName:
		filters = []any{v}
	case []any:
		filters = v
	}
	if len(filters) > 4 {
		return nil, errPDF
	}
	body := o.stream
	for i, x := range filters {
		var parms pdfDict
		switch p := f.get(d["DecodeParms"]).(type) {
		case pdfDict:
			parms = p
		case []any:
			if i < len(p) {
				parms = f.dict(p[i])
			}
		}
		n, _ := f.get(x).(pdfName)
		var err error
		switch n {
		case "FlateDecode", "Fl":
			body, err = f.inflate(body)
			if err == nil && num64(f.get(parms["Predictor"])) >= 10 {
				body, err = unpredict(body, int(num64(f.get(parms["Columns"]))), int(num64(f.get(parms["Colors"]))), int(num64(f.get(parms["BitsPerComponent"]))))
			}
		case "ASCIIHexDecode", "AHx":
			v, e := (&pdfLex{append(append([]byte("<"), bytes.TrimRight(bytes.TrimSpace(body), ">")...), '>'), 0}).value(0)
			s, _ := v.(pdfStr)
			body, err = s, e
		case "ASCII85Decode", "A85":
			t := bytes.TrimSpace(body)
			t = bytes.TrimSuffix(bytes.TrimSpace(bytes.TrimPrefix(t, []byte("<~"))), []byte("~>"))
			body, err = io.ReadAll(io.LimitReader(ascii85.NewDecoder(bytes.NewReader(t)), pdfStream))
		default:
			return nil, errPDF // pictures and rare kinds of packing
		}
		if err != nil {
			return nil, err
		}
	}
	return body, nil
}

func (f *pdfFile) inflate(b []byte) ([]byte, error) {
	r, err := zlib.NewReader(bytes.NewReader(b))
	if err != nil {
		return nil, errPDF
	}
	var out bytes.Buffer
	n, err := io.Copy(&out, &bounded{io.LimitReader(r, pdfStream+1), pdfStream, f.ctx})
	if f.unpacked += n; f.unpacked > pdfUnpacked {
		return nil, errTooBig
	}
	var p Problem
	if errors.As(err, &p) {
		return nil, p
	}
	if err != nil && out.Len() == 0 {
		return nil, errPDF
	}
	if err != nil {
		f.broken++ // keep what came out before the damage
	}
	return out.Bytes(), nil
}

func unpredict(b []byte, cols, colors, bits int) ([]byte, error) {
	if cols == 0 {
		cols = 1
	}
	if colors == 0 {
		colors = 1
	}
	if bits == 0 {
		bits = 8
	}
	if cols < 0 || colors < 0 || bits < 0 || cols > 1<<16 || colors > 8 || bits > 16 {
		return nil, errPDF
	}
	bpp, row := max(1, colors*bits/8), (cols*colors*bits+7)/8
	out := make([]byte, 0, len(b))
	prev := make([]byte, row)
	for i := 0; i+1 < len(b); i += row + 1 {
		cur := make([]byte, row)
		copy(cur, b[i+1:min(len(b), i+1+row)])
		for k := range cur {
			var a, c byte
			if k >= bpp {
				a, c = cur[k-bpp], prev[k-bpp]
			}
			switch b[i] {
			case 1:
				cur[k] += a
			case 2:
				cur[k] += prev[k]
			case 3:
				cur[k] += byte((int(a) + int(prev[k])) / 2)
			case 4:
				p := int(a) + int(prev[k]) - int(c)
				pa, pb, pc := abs(p-int(a)), abs(p-int(prev[k])), abs(p-int(c))
				switch {
				case pa <= pb && pa <= pc:
					cur[k] += a
				case pb <= pc:
					cur[k] += prev[k]
				default:
					cur[k] += c
				}
			}
		}
		out = append(out, cur...)
		prev = cur
	}
	return out, nil
}

func abs(n int) int {
	if n < 0 {
		return -n
	}
	return n
}

// pages walks the page tree in order. A tree that is broken or circular falls back to the order of the objects.
func (f *pdfFile) pages() []pdfDict {
	var out []pdfDict
	seen := map[int]bool{}
	var walk func(v any, up pdfDict, depth int)
	walk = func(v any, up pdfDict, depth int) {
		if r, ok := v.(pdfRef); ok {
			if seen[int(r)] {
				return
			}
			seen[int(r)] = true
		}
		d := f.dict(v)
		if d == nil || depth > pdfNesting || len(out) >= pdfPages {
			return
		}
		if d["Resources"] == nil && up["Resources"] != nil {
			c := pdfDict{}
			for k, x := range d {
				c[k] = x
			}
			c["Resources"] = up["Resources"]
			d = c
		}
		if kids, ok := f.get(d["Kids"]).([]any); ok {
			for _, k := range kids {
				walk(k, d, depth+1)
			}
		} else if d["Contents"] != nil || d["Type"] == pdfName("Page") {
			out = append(out, d)
		}
	}
	nums := make([]int, 0, len(f.objs))
	for n := range f.objs {
		nums = append(nums, n)
	}
	sort.Ints(nums)
	for _, n := range nums {
		if d, ok := f.objs[n].val.(pdfDict); ok && d["Type"] == pdfName("Catalog") {
			out, seen = nil, map[int]bool{}
			walk(d["Pages"], nil, 0)
		}
	}
	if len(out) == 0 {
		for _, n := range nums {
			if d, ok := f.objs[n].val.(pdfDict); ok && d["Type"] == pdfName("Page") && len(out) < pdfPages {
				out = append(out, d)
			}
		}
	}
	return out
}

type pdfFont struct {
	two     bool // two bytes per character
	uni     map[int]string
	simple  *[256]rune
	widths  map[int]float64
	missing float64
}

func (f *pdfFile) font(v any) *pdfFont {
	id := -1
	if r, ok := v.(pdfRef); ok {
		id = int(r)
		if ft := f.fonts[id]; ft != nil {
			return ft
		}
	}
	d := f.dict(v)
	ft := &pdfFont{widths: map[int]float64{}, missing: 500}
	if id >= 0 {
		f.fonts[id] = ft
	}
	if o := f.obj(d["ToUnicode"]); o.stream != nil {
		if b, err := f.unpack(o); err == nil {
			ft.uni = cmap(b)
		}
	}
	if d["Subtype"] == pdfName("Type0") {
		ft.two = true
		ft.missing = 1000
		if kids, ok := f.get(d["DescendantFonts"]).([]any); ok && len(kids) > 0 {
			k := f.dict(kids[0])
			if w := num64(f.get(k["DW"])); w > 0 {
				ft.missing = w
			}
			if ws, ok := f.get(k["W"]).([]any); ok {
				for i := 0; i+1 < len(ws); {
					first := int(num64(f.get(ws[i])))
					if list, ok := f.get(ws[i+1]).([]any); ok {
						for j, w := range list {
							ft.widths[first+j] = num64(f.get(w))
						}
						i += 2
					} else if i+2 < len(ws) {
						last, w := int(num64(f.get(ws[i+1]))), num64(f.get(ws[i+2]))
						for c := first; c <= last && c-first < 70000 && len(ft.widths) < 70000; c++ {
							ft.widths[c] = w
						}
						i += 3
					} else {
						break
					}
				}
			}
		}
		return ft
	}
	table := winAnsi
	enc := f.get(d["Encoding"])
	if e, ok := enc.(pdfDict); ok {
		if diff, ok := f.get(e["Differences"]).([]any); ok {
			code := 0
			for _, x := range diff {
				switch x := f.get(x).(type) {
				case float64:
					code = int(x)
				case pdfName:
					if code >= 0 && code < 256 {
						table[code] = glyph(string(x))
					}
					code++
				}
			}
		}
	} else if enc == nil && ft.uni == nil {
		// an embedded font without any table: letters are only certain for the standard fonts
		if fd := f.dict(d["FontDescriptor"]); fd != nil && int(num64(f.get(fd["Flags"])))&4 != 0 {
			table = [256]rune{}
		}
	}
	ft.simple = &table
	first := int(num64(f.get(d["FirstChar"])))
	if ws, ok := f.get(d["Widths"]).([]any); ok {
		for i, w := range ws[:min(len(ws), 256)] {
			ft.widths[first+i] = num64(f.get(w))
		}
	}
	return ft
}

func cmap(b []byte) map[int]string {
	out := map[int]string{}
	l := &pdfLex{b, 0}
	var stack []any
	code := func(v any) (int, bool) {
		s, ok := v.(pdfStr)
		if !ok || len(s) == 0 || len(s) > 4 {
			return 0, false
		}
		n := 0
		for _, c := range s {
			n = n<<8 | int(c)
		}
		return n, true
	}
	text := func(v any, add int) string {
		s, _ := v.(pdfStr)
		if len(s) == 1 {
			return string(rune(int(s[0]) + add))
		}
		u := make([]uint16, 0, len(s)/2)
		for i := 0; i+1 < len(s) && i < 32; i += 2 {
			u = append(u, uint16(s[i])<<8|uint16(s[i+1]))
		}
		rs := utf16.Decode(u)
		if len(rs) > 0 {
			rs[len(rs)-1] += rune(add)
		}
		return string(rs)
	}
	for steps := 0; steps < 1_000_000 && len(out) < 70000; steps++ {
		v, err := l.value(0)
		if err == io.EOF {
			break
		}
		if err != nil {
			l.i++
			continue
		}
		op, ok := v.(pdfOp)
		if !ok {
			if len(stack) < 200_000 {
				stack = append(stack, v)
			}
			continue
		}
		switch op {
		case "endbfchar":
			for i := 0; i+1 < len(stack); i += 2 {
				if c, ok := code(stack[i]); ok {
					out[c] = text(stack[i+1], 0)
				}
			}
		case "endbfrange":
			for i := 0; i+2 < len(stack); i += 3 {
				a, ok1 := code(stack[i])
				z, ok2 := code(stack[i+1])
				if !ok1 || !ok2 {
					continue
				}
				if list, ok := stack[i+2].([]any); ok {
					for k, x := range list {
						if a+k <= z {
							out[a+k] = text(x, 0)
						}
					}
					continue
				}
				for c := a; c <= z && c-a < 65536 && len(out) < 70000; c++ {
					out[c] = text(stack[i+2], c-a)
				}
			}
		}
		stack = stack[:0]
	}
	return out
}

// winAnsi is the Windows character table, which the standard fonts use here.
var winAnsi = func() (t [256]rune) {
	for i := 32; i < 256; i++ {
		t[i] = rune(i)
	}
	for i, r := range []rune("€\x00‚ƒ„…†‡ˆ‰Š‹Œ\x00Ž\x00\x00‘’“”•–—˜™š›œ\x00žŸ") {
		t[128+i] = r
	}
	t[127], t[173] = 0, '-'
	return
}()

var glyphs = func() map[string]rune {
	m := map[string]rune{}
	for i, n := range strings.Fields("space exclam quotedbl numbersign dollar percent ampersand quotesingle parenleft parenright asterisk plus comma hyphen period slash zero one two three four five six seven eight nine colon semicolon less equal greater question at") {
		m[n] = rune(32 + i)
	}
	for i, n := range strings.Fields("bracketleft backslash bracketright asciicircum underscore grave") {
		m[n] = rune(91 + i)
	}
	for i, n := range strings.Fields("braceleft bar braceright asciitilde") {
		m[n] = rune(123 + i)
	}
	for i, n := range strings.Fields("exclamdown cent sterling currency yen brokenbar section dieresis copyright ordfeminine guillemotleft logicalnot softhyphen registered macron degree plusminus twosuperior threesuperior acute mu paragraph periodcentered cedilla onesuperior ordmasculine guillemotright onequarter onehalf threequarters questiondown Agrave Aacute Acircumflex Atilde Adieresis Aring AE Ccedilla Egrave Eacute Ecircumflex Edieresis Igrave Iacute Icircumflex Idieresis Eth Ntilde Ograve Oacute Ocircumflex Otilde Odieresis multiply Oslash Ugrave Uacute Ucircumflex Udieresis Yacute Thorn germandbls agrave aacute acircumflex atilde adieresis aring ae ccedilla egrave eacute ecircumflex edieresis igrave iacute icircumflex idieresis eth ntilde ograve oacute ocircumflex otilde odieresis divide oslash ugrave uacute ucircumflex udieresis yacute thorn ydieresis") {
		m[n] = rune(161 + i)
	}
	for n, r := range map[string]rune{"quoteleft": '‘', "quoteright": '’', "quotedblleft": '“', "quotedblright": '”', "quotesinglbase": '‚', "quotedblbase": '„', "endash": '–', "emdash": '—', "bullet": '•', "ellipsis": '…', "dagger": '†', "daggerdbl": '‡', "Euro": '€', "trademark": '™', "guilsinglleft": '‹', "guilsinglright": '›', "OE": 'Œ', "oe": 'œ', "Scaron": 'Š', "scaron": 'š', "Zcaron": 'Ž', "zcaron": 'ž', "Ydieresis": 'Ÿ', "fraction": '⁄', "minus": '−', "nbspace": ' ', "dotlessi": 'ı', "florin": 'ƒ', "perthousand": '‰', "Lslash": 'Ł', "lslash": 'ł', "fi": 'ﬁ', "fl": 'ﬂ', "ff": 'ﬀ', "ffi": 'ﬃ', "ffl": 'ﬄ', "f_i": 'ﬁ', "f_l": 'ﬂ'} {
		m[n] = r
	}
	return m
}()

func glyph(n string) rune {
	if len(n) == 1 {
		return rune(n[0])
	}
	if r, ok := glyphs[n]; ok {
		return r
	}
	if strings.HasPrefix(n, "uni") && len(n) >= 7 {
		if v, err := strconv.ParseUint(n[3:7], 16, 16); err == nil {
			return rune(v)
		}
	}
	return 0
}

var ligature = strings.NewReplacer("ﬀ", "ff", "ﬁ", "fi", "ﬂ", "fl", "ﬃ", "ffi", "ﬄ", "ffl")

type pdfLine struct {
	text       string
	x, y, size float64
	end        float64
	page       bool // first line of a page
}

type matrix [6]float64

func (m matrix) mul(n matrix) matrix {
	return matrix{m[0]*n[0] + m[1]*n[2], m[0]*n[1] + m[1]*n[3], m[2]*n[0] + m[3]*n[2], m[2]*n[1] + m[3]*n[3], m[4]*n[0] + m[5]*n[2] + n[4], m[4]*n[1] + m[5]*n[3] + n[5]}
}

type pdfPen struct {
	f     *pdfFile
	lines []pdfLine
	cur   strings.Builder
	last  pdfLine
	open  bool
}

func (p *pdfPen) flush() {
	if t := Clean(ligature.Replace(p.cur.String())); t != "" {
		p.last.text = t
		p.lines = append(p.lines, p.last)
	}
	p.cur.Reset()
	p.open = false
}

func (p *pdfPen) put(s string, x, y, size, width float64) {
	if p.open {
		dy, gap := math.Abs(y-p.last.y), x-p.last.end
		if dy > size*.4 || gap < -size*2 {
			p.flush()
		} else if gap > size*.18 && !strings.HasSuffix(p.cur.String(), " ") {
			p.cur.WriteByte(' ')
		}
	}
	if !p.open {
		if strings.TrimSpace(s) == "" {
			return
		}
		p.last = pdfLine{x: x, y: y, size: size}
		p.open = true
	}
	if size > p.last.size {
		p.last.size = size
	}
	p.last.end = x + width
	if p.cur.Len() < 1<<20 {
		p.cur.WriteString(s)
	}
}

func (f *pdfFile) page(d pdfDict) ([]pdfLine, error) {
	var body []byte
	add := func(v any) error {
		o := f.obj(v)
		if o.stream == nil {
			return nil
		}
		b, err := f.unpack(o)
		if err != nil {
			if p, ok := err.(Problem); ok {
				return p
			}
			f.broken++
			return nil
		}
		if len(body)+len(b) > pdfStream {
			return errTooBig
		}
		body = append(append(body, b...), '\n')
		return nil
	}
	if arr, ok := f.get(d["Contents"]).([]any); ok {
		for _, v := range arr[:min(len(arr), 2000)] {
			if err := add(v); err != nil {
				return nil, err
			}
		}
	} else if err := add(d["Contents"]); err != nil {
		return nil, err
	}
	p := &pdfPen{f: f}
	err := f.run(body, f.dict(d["Resources"]), p, matrix{1, 0, 0, 1, 0, 0}, 0)
	p.flush()
	return p.lines, err
}

type pdfState struct {
	ctm                matrix
	font               *pdfFont
	size, char, word   float64
	lead, scale, raise float64
}

func (f *pdfFile) run(body []byte, res pdfDict, p *pdfPen, ctm matrix, depth int) error {
	l := &pdfLex{body, 0}
	st := pdfState{ctm: ctm, scale: 1}
	var saved []pdfState
	tm, lm := matrix{1, 0, 0, 1, 0, 0}, matrix{1, 0, 0, 1, 0, 0}
	var args []any
	n := func(i int) float64 {
		if i < len(args) {
			return num64(args[i])
		}
		return 0
	}
	move := func(x, y float64) { lm = matrix{1, 0, 0, 1, x, y}.mul(lm); tm = lm }
	show := func(s pdfStr) {
		if st.font == nil {
			f.bad += len(s)
			return
		}
		step := 1
		if st.font.two {
			step = 2
		}
		for i := 0; i+step <= len(s); i += step {
			c := int(s[i])
			if step == 2 {
				c = c<<8 | int(s[i+1])
			}
			t := ""
			if u, ok := st.font.uni[c]; ok {
				t = u
			} else if st.font.simple != nil && st.font.simple[c] != 0 {
				t = string(st.font.simple[c])
			}
			if t == "" || strings.ContainsRune(t, utf8.RuneError) || t[0] < 32 && t != "\t" {
				f.bad++
				t = ""
			} else {
				f.good++
			}
			w, ok := st.font.widths[c]
			if !ok {
				w = st.font.missing
			}
			adv := (w/1000*st.size + st.char) * st.scale
			if step == 1 && c == 32 {
				adv += st.word * st.scale
			}
			m := matrix{st.size * st.scale, 0, 0, st.size, 0, st.raise}.mul(tm).mul(st.ctm)
			size := math.Hypot(m[2], m[3])
			across := math.Hypot(tm.mul(st.ctm)[0], tm.mul(st.ctm)[1])
			// positions along the writing line, so that turned text stays together
			ux, uy := 1.0, 0.0
			if q := math.Hypot(m[0], m[1]); q > 0 {
				ux, uy = m[0]/q, m[1]/q
			}
			if t != "" && size > .5 && size < 2000 {
				p.put(t, m[4]*ux+m[5]*uy, m[5]*ux-m[4]*uy, size, adv*across)
			}
			tm = matrix{1, 0, 0, 1, adv, 0}.mul(tm)
		}
	}
	for {
		if f.ops++; f.ops > pdfOps {
			return problem("This PDF has more drawing steps than a text needs. It was not read any further.")
		}
		if f.ops%256 == 0 && f.ctx.Err() != nil {
			return problem("Reading this PDF took too long. Copy the text out of it and paste it instead.")
		}
		v, err := l.value(0)
		if err == io.EOF {
			return nil
		}
		if err != nil {
			l.i++
			args = args[:0]
			continue
		}
		op, ok := v.(pdfOp)
		if !ok {
			if len(args) < 64 {
				args = append(args, v)
			}
			continue
		}
		switch op {
		case "q":
			if len(saved) < 200 {
				saved = append(saved, st)
			}
		case "Q":
			if len(saved) > 0 {
				st = saved[len(saved)-1]
				saved = saved[:len(saved)-1]
			}
		case "cm":
			st.ctm = matrix{n(0), n(1), n(2), n(3), n(4), n(5)}.mul(st.ctm)
		case "BT":
			tm, lm = matrix{1, 0, 0, 1, 0, 0}, matrix{1, 0, 0, 1, 0, 0}
		case "Tf":
			if len(args) == 2 {
				name, _ := args[0].(pdfName)
				st.size = n(1)
				if ft, ok := f.dict(res["Font"])[string(name)]; ok {
					st.font = f.font(ft)
				} else {
					st.font = nil
				}
			}
		case "Td":
			move(n(0), n(1))
		case "TD":
			st.lead = -n(1)
			move(n(0), n(1))
		case "Tm":
			lm = matrix{n(0), n(1), n(2), n(3), n(4), n(5)}
			tm = lm
		case "T*":
			move(0, -st.lead)
		case "TL":
			st.lead = n(0)
		case "Tc":
			st.char = n(0)
		case "Tw":
			st.word = n(0)
		case "Tz":
			st.scale = n(0) / 100
		case "Ts":
			st.raise = n(0)
		case "Tj", "'", "\"":
			if op != "Tj" {
				if op == "\"" && len(args) == 3 {
					st.word, st.char = n(0), n(1)
				}
				move(0, -st.lead)
			}
			if len(args) > 0 {
				if s, ok := args[len(args)-1].(pdfStr); ok {
					show(s)
				}
			}
		case "TJ":
			if len(args) > 0 {
				arr, _ := args[0].([]any)
				for _, x := range arr {
					switch x := x.(type) {
					case pdfStr:
						show(x)
					case float64:
						tm = matrix{1, 0, 0, 1, -x / 1000 * st.size * st.scale, 0}.mul(tm)
					}
				}
			}
		case "Do":
			if len(args) > 0 && depth < pdfForms {
				name, _ := args[0].(pdfName)
				o := f.obj(f.dict(res["XObject"])[string(name)])
				d, _ := o.val.(pdfDict)
				if d["Subtype"] == pdfName("Form") {
					b, err := f.unpack(o)
					if pr, ok := err.(Problem); ok {
						return pr
					}
					if err != nil {
						f.broken++
						break
					}
					m := st.ctm
					if a, ok := f.get(d["Matrix"]).([]any); ok && len(a) == 6 {
						m = matrix{num64(a[0]), num64(a[1]), num64(a[2]), num64(a[3]), num64(a[4]), num64(a[5])}.mul(m)
					}
					r := f.dict(d["Resources"])
					if r == nil {
						r = res
					}
					if err := f.run(b, r, p, m, depth+1); err != nil {
						return err
					}
				}
			}
		case "BI": // a picture inside the page: skip its data
			if i := bytes.Index(l.b[l.i:], []byte("EI")); i >= 0 {
				l.i += i + 2
			}
		}
		args = args[:0]
	}
}

// paragraphs joins lines by their distance, indent and size.
func paragraphs(lines []pdfLine) []Block {
	if len(lines) == 0 {
		return nil
	}
	// lines that return on most pages are running heads and page numbers
	pages, count := 0, map[string]int{}
	key := func(s string) string {
		return strings.Map(func(r rune) rune {
			if r >= '0' && r <= '9' {
				return -1
			}
			return r
		}, s)
	}
	edge := map[int]bool{}
	for i := range lines {
		if lines[i].page {
			pages++
			edge[i] = true
			if i > 0 {
				edge[i-1] = true
			}
		}
	}
	edge[len(lines)-1] = true
	for i := range edge {
		count[key(lines[i].text)]++
	}
	var kept []pdfLine
	weight := map[float64]int{}
	for i, l := range lines {
		if edge[i] && pages > 2 && count[key(l.text)]*3 > pages*2 {
			continue
		}
		l.size = math.Round(l.size*2) / 2
		weight[l.size] += len(l.text)
		kept = append(kept, l)
	}
	body, most := 0.0, 0
	for s, w := range weight {
		if w > most || w == most && s < body {
			body, most = s, w
		}
	}
	right := 0.0
	for _, l := range kept {
		if l.size == body && l.end > right {
			right = l.end
		}
	}
	// the usual distance between lines
	steps := map[float64]int{}
	for i := 1; i < len(kept); i++ {
		if d := math.Round(kept[i-1].y - kept[i].y); d > 0 && kept[i].size == body && kept[i-1].size == body {
			steps[d]++
		}
	}
	step, most := body*1.2, 0
	for d, n := range steps {
		if n > most || n == most && d < step {
			step, most = d, n
		}
	}
	var out []Block
	var cur strings.Builder
	var prev pdfLine
	kind := "p"
	flush := func() {
		if t := Clean(cur.String()); t != "" {
			out = append(out, Block{kind, t})
		}
		cur.Reset()
	}
	for i, l := range kept {
		k := "p"
		switch {
		case l.size >= body*1.5:
			k = "h1"
		case l.size >= body*1.15:
			k = "h2"
		}
		text := l.text
		bullet := false
		for _, m := range []string{"•", "▪", "◦", "‣", "–\u00a0"} {
			if strings.HasPrefix(text, m) {
				text, bullet = strings.TrimSpace(strings.TrimPrefix(text, m)), true
			}
		}
		if bullet {
			k = "li"
		}
		if i > 0 {
			gap := prev.y - l.y
			ended := strings.ContainsAny(lastRune(prev.text), ".!?:。！？؟।")
			newPara := bullet || l.size != prev.size ||
				!l.page && (gap > math.Max(step, l.size)*1.35 || gap < -l.size) && (ended || gap > step*1.35) ||
				l.page && ended ||
				l.x > prev.x+l.size*.8 && ended ||
				ended && right > 0 && prev.end < prev.x+(right-prev.x)*.75 ||
				right > 0 && l.size == body && prev.end < prev.x+(right-prev.x)*.5 && !strings.HasSuffix(prev.text, "-")
			if newPara {
				flush()
				kind = k
			} else if s := cur.String(); strings.HasSuffix(s, "-") && len(s) > 1 && startsLower(text) {
				cur.Reset()
				cur.WriteString(strings.TrimSuffix(s, "-"))
			} else if !strings.HasSuffix(s, "-") && !wideEdge(s, text) {
				cur.WriteByte(' ')
			}
		} else {
			kind = k
		}
		cur.WriteString(text)
		prev = l
	}
	flush()
	return out
}

func lastRune(s string) string {
	s = strings.TrimRight(s, closers+" ")
	r, _ := utf8.DecodeLastRuneInString(s)
	return string(r)
}

func startsLower(s string) bool {
	r, _ := utf8.DecodeRuneInString(s)
	return strings.ToUpper(string(r)) != string(r)
}

// wideEdge reports whether two lines of Chinese or Japanese meet, which need no space.
func wideEdge(a, b string) bool {
	x, _ := utf8.DecodeLastRuneInString(a)
	y, _ := utf8.DecodeRuneInString(b)
	return x >= 0x2e80 && x < 0xa000 && y >= 0x2e80 && y < 0xa000
}
