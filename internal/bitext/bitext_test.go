package bitext

import (
	"archive/zip"
	"bytes"
	"compress/zlib"
	"context"
	"encoding/xml"
	"fmt"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"
	"unicode"
	"unicode/utf8"
)

func TestSentences(t *testing.T) {
	for _, c := range []struct {
		lang, in string
		want     []string
	}{
		{"en", "Dr. Smith arrived at 5 p.m. on Friday. He left.", []string{"Dr. Smith arrived at 5 p.m. on Friday.", "He left."}},
		{"en", "We met J. K. Rowling. Pi is 3.14 today. See fig. 3 and No. 7 there.", []string{"We met J. K. Rowling.", "Pi is 3.14 today.", "See fig. 3 and No. 7 there."}},
		{"en", "“Stop!” he said. “Why?” She ran… and fell.", []string{"“Stop!” he said.", "“Why?”", "She ran… and fell."}},
		{"en", "Bring pens, paper, etc. The room is open.", []string{"Bring pens, paper, etc.", "The room is open."}},
		{"en", "Visit www.example.org. Then call.", []string{"Visit www.example.org.", "Then call."}},
		{"de", "Am 3. Mai kam z. B. Herr Dr. Weiß, d. h. der Arzt. Danach regnete es.", []string{"Am 3. Mai kam z. B. Herr Dr. Weiß, d. h. der Arzt.", "Danach regnete es."}},
		{"zh", "你好。今天下雨吗？是的！我们走吧。", []string{"你好。", "今天下雨吗？", "是的！", "我们走吧。"}},
		{"ja", "彼は「はい。」と言った。それから帰った。", []string{"彼は「はい。」と言った。", "それから帰った。"}},
		{"hi", "यह पहला वाक्य है। यह दूसरा है।", []string{"यह पहला वाक्य है।", "यह दूसरा है।"}},
		{"bn", "আমি ভাত খাই। তুমি কি আসবে? হ্যাঁ।", []string{"আমি ভাত খাই।", "তুমি কি আসবে?", "হ্যাঁ।"}},
		{"ar", "هل وصلت؟ نعم، وصلت أمس. شكرا.", []string{"هل وصلت؟", "نعم، وصلت أمس.", "شكرا."}},
		{"ur", "یہ پہلا جملہ ہے۔ یہ دوسرا ہے۔", []string{"یہ پہلا جملہ ہے۔", "یہ دوسرا ہے۔"}},
		{"el", "Τι κάνεις; Καλά.", []string{"Τι κάνεις;", "Καλά."}},
		{"en", "No end mark", []string{"No end mark"}},
		{"en", "", nil},
	} {
		if got := Sentences(c.in, c.lang); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s %q\n got %q\nwant %q", c.lang, c.in, got, c.want)
		}
	}
}

func squeeze(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) {
			return -1
		}
		return r
	}, s)
}

func FuzzSentences(f *testing.F) {
	for _, s := range []string{"a. B c.", "。。」x", strings.Repeat("ก็", 900), strings.Repeat("e\u0301", 1000), "👩‍👩‍👧" + strings.Repeat("🇧🇩", 700), "İ. İstanbul", "\xff. A"} {
		f.Add(s, "th")
		f.Add(s, "en")
	}
	f.Fuzz(func(t *testing.T, s, lang string) {
		if len(s) > 20000 {
			return
		}
		c := Clean(s)
		if !utf8.ValidString(c) || Clean(c) != c {
			t.Fatalf("Clean is not stable: %q", c)
		}
		parts := Sentences(c, lang)
		if squeeze(strings.Join(parts, "")) != squeeze(c) {
			t.Fatalf("text lost: %q -> %q", c, parts)
		}
		for i, p := range parts {
			if p == "" || utf8.RuneCountInString(p) > longPassage {
				t.Fatal("empty or overlong part")
			}
			if r, _ := utf8.DecodeRuneInString(p); i > 0 && unicode.Is(unicode.M, r) && utf8.RuneCountInString(parts[i-1]) >= longPassage/2 && !strings.ContainsRune(squeeze(c), ' ') && strings.Contains(c, parts[i-1]+string(r)) && !allMarks(parts[i-1]) {
				t.Fatalf("cut inside a character: %q | %q", parts[i-1][len(parts[i-1])-3:], p[:3])
			}
		}
		Check(Pair{Source: c, Target: s, From: lang, To: lang, Kind: "translation"})
	})
}

func allMarks(s string) bool {
	n := 0
	for _, r := range s {
		if unicode.Is(unicode.M, r) {
			n++
		} else {
			n = 0
		}
	}
	return n >= longPassage/2-1
}

func TestThaiStaysWhole(t *testing.T) {
	s := strings.Repeat("น้ำ", 800)
	for _, p := range Sentences(s, "th") {
		if r, _ := utf8.DecodeRuneInString(p); r != 'น' {
			t.Fatalf("a part begins with %q", r)
		}
	}
}

func TestCleanRemovesOverrides(t *testing.T) {
	if got := Clean("a\u202egnp.exe\u202c b\u0000\ufeff"); got != "agnp.exe b" {
		t.Fatalf("%q", got)
	}
}

func rules(fs []Finding) string {
	var s []string
	for _, f := range fs {
		s = append(s, f.Rule)
	}
	return strings.Join(s, " ")
}

func TestCheck(t *testing.T) {
	terms := []Term{{Kind: "fixed", Source: "deposit", Target: "Kaution|Pfand"}, {Kind: "forbidden", Source: "gratis", Target: "kostenlos"}, {Kind: "keep", Source: "Harbour House"}}
	for i, c := range []struct {
		p    Pair
		want string
	}{
		{Pair{Source: "Hello.", Target: ""}, "missing"},
		{Pair{Source: "Pay $1,250.50 by 14 March 2026.", Target: "Zahlen Sie 1.250,50 $ bis 14.3.2026."}, ""},
		{Pair{Source: "Pay 1,250 euros.", Target: "Zahlen Sie 1.250 Euro."}, ""},
		{Pair{Source: "Pay 1,250 euros.", Target: "Zahlen Sie 1.520 Euro."}, "number"},
		{Pair{Source: "Room 12 on 2026-03-14.", Target: "الغرفة ١٢ في ١٤ مارس ٢٠٢٦."}, ""},
		{Pair{Source: "Room 12.", Target: "কক্ষ ১৩।"}, "number"},
		{Pair{Source: "12,34,567 rupees", Target: "1,234,567 rupees or so"}, ""},
		{Pair{Source: "See https://example.org/a?b=1.", Target: "Siehe https://example.org/a?b=1."}, ""},
		{Pair{Source: "See https://example.org/a.", Target: "Siehe https://example.org/b."}, "link link"},
		{Pair{Source: "Hi {name}, %d new", Target: "Hallo {nome}, %d neu"}, "placeholder placeholder"},
		{Pair{Source: "Read <b>this</b>.", Target: "Lies <b>das</b>."}, ""},
		{Pair{Source: "Read <b>this</b>.", Target: "Lies <b>das."}, "placeholder"},
		{Pair{Source: "The deposits are paid.", Target: "Die Kaution ist bezahlt."}, ""},
		{Pair{Source: "The deposit is paid.", Target: "Die Anzahlung ist bezahlt."}, "term"},
		{Pair{Source: "It is free.", Target: "Es ist GRATIS."}, "forbidden"},
		{Pair{Source: "It is free.", Target: "Das ist ein Gratisheft."}, ""},
		{Pair{Source: "Harbour House opens.", Target: "Das Hafenhaus öffnet."}, "keep"},
		{Pair{Source: "Harbour House", Target: "Harbour House"}, ""},
		{Pair{Source: "Good morning.", Target: "Good morning."}, "untouched"},
		{Pair{Source: "Is it open?", Target: "Es ist offen."}, "end"},
		{Pair{Source: "It is open.", Target: "它开着。"}, ""},
		{Pair{Source: "Is it open?", Target: "هل هو مفتوح؟"}, ""},
		{Pair{Source: "It is (now) open.", Target: "Es ist (jetzt offen."}, "brackets"},
		{Pair{Source: "It is the end.", Target: "Das ist ist das  Ende."}, "spaces spaces"},
		{Pair{Source: "Nothing to do here.", Target: "Hier ist nichts zu tun.", Changed: true}, "source"},
		{Pair{Source: "One long sentence about the harbour and its many boats.", Target: "Hafen."}, "length"},
		{Pair{Source: "Rent is 900.", Target: "You pay 900 each month.", Kind: "plain"}, ""},
		{Pair{Source: "Rent is 900.", Target: "You pay 800 each month.", Kind: "plain"}, "number"},
		{Pair{Source: "Rent is 900.", Target: "Think of 3 things!", Kind: "own"}, ""},
	} {
		if c.p.Kind == "" {
			c.p.Kind = "translation"
		}
		c.p.Terms = terms
		if got := rules(Check(c.p)); got != c.want {
			t.Errorf("%d %q -> %q: got %q want %q %v", i, c.p.Source, c.p.Target, got, c.want, Check(c.p))
		}
	}
	if !Has("İSTANBUL BİR", "istanbul", false) && Has("istanbul", "İ", false) {
		t.Error("lower case")
	}
	f := Check(Pair{Source: "Room 12.", Target: "Zimmer 13.", Kind: "translation"})
	if open, fine := Open(f, map[string]bool{f[0].Key(): true}); len(open) != 0 || len(fine) != 1 {
		t.Error("a waived finding must not stay open")
	}
	g := Check(Pair{Source: "Room 12.", Target: "Zimmer 14.", Kind: "translation"})
	if open, _ := Open(g, map[string]bool{f[0].Key(): true}); len(open) != 1 {
		t.Error("a new difference must not be covered by an old waiver")
	}
}

func TestMemory(t *testing.T) {
	m := NewMemory([]Entry{{ID: 1, Source: "The library opens at nine.", Target: "a"}, {ID: 2, Source: "The library opens at ten on Sundays.", Target: "b"}, {ID: 3, Source: "Dogs are welcome.", Target: "c"}, {ID: 4, Source: "图书馆九点开门。", Target: "d"}})
	h := m.Find("The library opens at nine.", 70, 5)
	if len(h) == 0 || h[0].ID != 1 || h[0].Score != 100 || h[0].Diff != nil {
		t.Fatalf("%+v", h)
	}
	h = m.Find("The library opens at eight.", 70, 5)
	if len(h) == 0 || h[0].ID != 1 || h[0].Score >= 100 || h[0].Score < 70 {
		t.Fatalf("%+v", h)
	}
	if want := []Piece{{"", "The library opens at "}, {"del", "nine"}, {"ins", "eight"}, {"", "."}}; !reflect.DeepEqual(h[0].Diff, want) {
		t.Fatalf("%+v", h[0].Diff)
	}
	if h = m.Find("图书馆八点开门。", 70, 5); len(h) != 1 || h[0].ID != 4 {
		t.Fatalf("%+v", h)
	}
	if h = m.Find("Something else entirely", 50, 5); len(h) != 0 {
		t.Fatalf("%+v", h)
	}
	if s := Similar("the library opens at nine.", "The library opens at nine."); s != 99 {
		t.Fatal("only an equal passage reaches 100", s)
	}
}

func kinds(st []Step) string {
	var s []string
	for _, x := range st {
		s = append(s, fmt.Sprintf("%s%d:%d", x.Kind[:1], x.Old, x.New))
	}
	return strings.Join(s, " ")
}

func TestAlign(t *testing.T) {
	old := []string{"One two three four.", "The gate closes at six in the evening.", "Bring a coat.", "The end."}
	now := []string{"One two three four.", "Welcome to the garden.", "The gate closes at eight in the evening.", "The end."}
	if got := kinds(Align(old, now)); got != "s0:0 n-1:1 c1:2 g2:-1 s3:3" {
		t.Fatal(got)
	}
	same := []string{"A b.", "A b.", "A b.", "C d e."}
	if got := kinds(Align(same, []string{"A b.", "A b.", "C d e."})); !strings.HasSuffix(got, "s3:2") || strings.Count(got, "g") != 1 {
		t.Fatal(got)
	}
}

func FuzzAlign(f *testing.F) {
	f.Add("a b c|d e f|g", "d e f|a b x|g")
	f.Add("|||", "a|a|a|b|a")
	f.Fuzz(func(t *testing.T, a, b string) {
		x, y := strings.Split(a, "|"), strings.Split(b, "|")
		if len(x) > 60 || len(y) > 60 || len(a)+len(b) > 3000 || !utf8.ValidString(a) || !utf8.ValidString(b) {
			return
		}
		i, j := 0, 0
		for _, s := range Align(x, y) {
			if s.Old >= 0 {
				if s.Old != i {
					t.Fatal("old order")
				}
				i++
			}
			if s.New >= 0 {
				if s.New != j {
					t.Fatal("new order")
				}
				j++
			}
			if s.Kind == "same" && Hash(x[s.Old]) != Hash(y[s.New]) {
				t.Fatal("not the same")
			}
		}
		if i != len(x) || j != len(y) {
			t.Fatal("passages lost", i, len(x), j, len(y))
		}
		var from, to string
		for _, p := range Diff(a, b) {
			if p.Op != "ins" {
				from += p.Text
			}
			if p.Op != "del" {
				to += p.Text
			}
		}
		if from != a || to != b {
			t.Fatalf("difference does not add up %q %q", from, to)
		}
	})
}

func docx(parts map[string]string) []byte {
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	for n, s := range parts {
		w, _ := z.Create(n)
		_, _ = w.Write([]byte(s))
	}
	z.Close()
	return b.Bytes()
}

const wNS = `xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"`

func word(body string) []byte {
	return docx(map[string]string{"word/document.xml": `<?xml version="1.0" encoding="UTF-8"?><w:document ` + wNS + `><w:body>` + body + `</w:body></w:document>`})
}

func TestDOCX(t *testing.T) {
	ctx := context.Background()
	pg, err := DOCX(ctx, word(`<w:p><w:pPr><w:pStyle w:val="Heading1"/></w:pPr><w:r><w:t>Title</w:t></w:r></w:p><w:p><w:r><w:t xml:space="preserve">Kept </w:t></w:r><w:del><w:r><w:delText>gone</w:delText></w:r></w:del><w:ins><w:r><w:t>text &amp; more</w:t></w:r></w:ins></w:p><w:p><w:pPr><w:numPr/></w:pPr><w:r><w:t>Item</w:t><w:tab/><w:t>two</w:t></w:r></w:p><w:tbl><w:tr><w:tc><w:p><w:r><w:t>Cell</w:t></w:r></w:p></w:tc></w:tr></w:tbl><w:p><w:r><w:instrText>HYPERLINK "http://evil.test"</w:instrText></w:r></w:p>`))
	want := []Block{{"h1", "Title"}, {"p", "Kept text & more"}, {"li", "Item two"}, {"p", "Cell"}}
	if err != nil || !reflect.DeepEqual(pg.Blocks, want) {
		t.Fatal(err, pg.Blocks)
	}
	head := `<?xml version="1.0"?>`
	big := strings.Repeat("<w:p><w:r><w:t>"+strings.Repeat("a", 1000)+"</w:t></w:r></w:p>", 40_000)
	for name, data := range map[string][]byte{
		"entities":      docx(map[string]string{"word/document.xml": head + `<!DOCTYPE d [<!ENTITY a "aaaa"><!ENTITY b "&a;&a;">]><w:document ` + wNS + `><w:p><w:r><w:t>&b;</w:t></w:r></w:p></w:document>`}),
		"outside":       docx(map[string]string{"word/document.xml": head + `<!DOCTYPE d [<!ENTITY x SYSTEM "file:///etc/passwd">]><w:document ` + wNS + `><w:p><w:r><w:t>&x;</w:t></w:r></w:p></w:document>`}),
		"unknown":       word(`<w:p><w:r><w:t>&x;</w:t></w:r></w:p>`),
		"bomb":          word(big),
		"blank bomb":    word(strings.Repeat(" ", maxXML+10)),
		"deep":          word(strings.Repeat("<w:p>", 400) + strings.Repeat("</w:p>", 400)),
		"cut off":       word(`<w:p><w:r><w:t>abc`)[:120],
		"open tag":      docx(map[string]string{"word/document.xml": `<w:document ` + wNS + `><w:p>`}),
		"not word":      docx(map[string]string{"other.xml": "x"}),
		"no zip":        []byte("PK nothing"),
		"other charset": docx(map[string]string{"word/document.xml": `<?xml version="1.0" encoding="utf-7"?><w:document ` + wNS + `/>`}),
	} {
		start := time.Now()
		pg, err := DOCX(ctx, data)
		var p Problem
		if err == nil || !errorsAs(err, &p) {
			t.Errorf("%s was accepted: %v %d", name, err, len(pg.Blocks))
		}
		if strings.Contains(fmt.Sprint(err), "passwd") || time.Since(start) > 5*time.Second {
			t.Error(name, time.Since(start), err)
		}
	}
	many := map[string]string{"word/document.xml": "x"}
	for i := range maxEntries + 1 {
		many[fmt.Sprint("p", i)] = ""
	}
	if _, err := DOCX(ctx, docx(many)); err == nil {
		t.Error("too many parts")
	}
	stop, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := DOCX(stop, word("<w:p/>")); err == nil {
		t.Error("the time limit is ignored")
	}
}

func errorsAs(err error, p *Problem) bool {
	v, ok := err.(Problem)
	*p = v
	return ok
}

func texts(bs []Block) string {
	var s []string
	for _, b := range bs {
		s = append(s, b.Kind+":"+b.Text)
	}
	return strings.Join(s, "\n")
}

func TestPDFFiles(t *testing.T) {
	b, err := os.ReadFile("testdata/chrome.pdf")
	if err != nil {
		t.Fatal(err)
	}
	pg, err := PDF(context.Background(), b)
	if err != nil {
		t.Fatal(err)
	}
	want := "h1:The lighthouse keeper’s log\np:The lamp was lit at 17:40 on 3 November 1911. A strong wind from the north-west pushed the spray as high as the gallery, and the keeper wrote that he could not see the harbour lights until midnight. He trimmed the wick twice.\np:In the morning, two fishing boats came in with 1,250 kilograms of herring. “We steered by your light,” the first skipper said.\np:Oil used: 4.5 litres\np:Visitors: none\np:Zweite Seite: Der Wärter schrieb über Öl, Größe und Straße. Привет, мир. Ελληνικά."
	if got := texts(pg.Blocks); got != want {
		t.Errorf("got\n%s", got)
	}
}

func deflate(s string) string {
	var b bytes.Buffer
	w := zlib.NewWriter(&b)
	_, _ = w.Write([]byte(s))
	w.Close()
	return b.String()
}

func pdfWith(content, extra string) []byte {
	return []byte("%PDF-1.4\n1 0 obj<</Type/Catalog/Pages 2 0 R>>endobj\n2 0 obj<</Type/Pages/Kids[3 0 R]/Count 1>>endobj\n3 0 obj<</Type/Page/Parent 2 0 R/Contents 4 0 R/Resources<</Font<</F1 5 0 R>>/XObject<</X 6 0 R>>>>>>endobj\n4 0 obj<</Length " + fmt.Sprint(len(content)) + ">>stream\n" + content + "\nendstream endobj\n5 0 obj<</Type/Font/Subtype/Type1/BaseFont/Helvetica/Encoding/WinAnsiEncoding>>endobj\n" + extra + "\ntrailer<</Root 1 0 R>>\n%%EOF")
}

func TestPDFHand(t *testing.T) {
	ctx := context.Background()
	pg, err := PDF(ctx, pdfWith("BT /F1 12 Tf 72 700 Td (Caf\\351 \\(new\\)) Tj 0 -14 Td [(Sec)-20(ond li)10(ne) -400 (ends.)] TJ ET", ""))
	if err != nil || texts(pg.Blocks) != "p:Café (new) Second line ends." {
		t.Fatal(err, texts(pg.Blocks))
	}
	form := "BT /F1 12 Tf 72 700 Td (Inside a form) Tj ET"
	pg, err = PDF(ctx, pdfWith("/X Do", "6 0 obj<</Subtype/Form/Length "+fmt.Sprint(len(form))+">>stream\n"+form+"\nendstream endobj"))
	if err != nil || texts(pg.Blocks) != "p:Inside a form" {
		t.Fatal(err, texts(pg.Blocks))
	}
}

func TestPDFHostile(t *testing.T) {
	bomb := deflate(strings.Repeat(" ", 20<<20))
	loop := "/X Do /X Do /X Do /X Do /X Do /X Do /X Do /X Do /X Do /X Do"
	many := "%PDF-1.4\n"
	for i := range 5000 {
		many += fmt.Sprintf("%d 0 obj<", i)
	}
	for name, data := range map[string][]byte{
		"not a pdf":      []byte("hello"),
		"empty":          []byte("%PDF-1.4"),
		"bomb":           []byte(strings.Replace(string(pdfWith("", "")), "4 0 obj<</Length 0>>stream\n\nendstream", "4 0 obj<</Filter/FlateDecode/Length "+fmt.Sprint(len(bomb))+">>stream\n"+bomb+"\nendstream", 1)),
		"forms in forms": pdfWith("/X Do", "6 0 obj<</Subtype/Form/Length "+fmt.Sprint(len(loop))+">>stream\n"+loop+"\nendstream endobj"),
		"page loop":      []byte("%PDF-1.4\n1 0 obj<</Type/Catalog/Pages 2 0 R>>endobj 2 0 obj<</Kids[2 0 R 1 0 R 2 0 R]>>endobj"),
		"self reference": []byte("%PDF-1.4\n1 0 obj 1 0 R endobj 2 0 obj<</Type/Page/Contents 1 0 R>>endobj"),
		"deep":           []byte("%PDF-1.4\n1 0 obj" + strings.Repeat("[", 2_000_000)),
		"deep dict":      []byte("%PDF-1.4\n1 0 obj" + strings.Repeat("<</A", 500_000)),
		"many open":      []byte(many + strings.Repeat("a", 3<<20)),
		"open strings":   []byte("%PDF-1.4\n" + strings.Repeat("1 0 obj[(a ", 300_000)),
		"encrypted":      []byte(strings.Replace(string(pdfWith("BT /F1 12 Tf (x) Tj ET", "")), "trailer<<", "trailer<</Encrypt 9 0 R", 1)),
		"no letters":     []byte(strings.Replace(string(pdfWith("BT /F1 12 Tf 72 700 Td (abcdef) Tj ET", "")), "/Encoding/WinAnsiEncoding", "/FontDescriptor<</Flags 4>>", 1)),
		"huge length":    []byte("%PDF-1.4\n1 0 obj<</Type/ObjStm/N 99999999/First 1/Length 99999999999>>stream\nabc"),
		"scan":           pdfWith("q 1 0 0 1 0 0 cm /X Do Q", "6 0 obj<</Subtype/Image/Filter/DCTDecode/Length 3>>stream\nabc\nendstream endobj"),
	} {
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		start := time.Now()
		pg, err := PDF(ctx, data)
		cancel()
		if err == nil {
			t.Errorf("%s was accepted: %q", name, texts(pg.Blocks))
		} else if _, ok := err.(Problem); !ok {
			t.Errorf("%s: %v", name, err)
		}
		if d := time.Since(start); d > 9*time.Second {
			t.Errorf("%s took %s", name, d)
		} else {
			t.Log(name, d, err)
		}
	}
}

func FuzzPDF(f *testing.F) {
	b, _ := os.ReadFile("testdata/chrome.pdf")
	f.Add(b)
	f.Add(pdfWith("BT /F1 12 Tf 72 700 Td (Caf\\351) Tj T* <41> ' ET /X Do", ""))
	f.Fuzz(func(t *testing.T, b []byte) {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		pg, err := PDF(ctx, b)
		if err != nil {
			if _, ok := err.(Problem); !ok {
				t.Fatal(err)
			}
		}
		for _, x := range pg.Blocks {
			if !utf8.ValidString(x.Text) {
				t.Fatal("invalid text")
			}
		}
	})
}

func TestHTML(t *testing.T) {
	pg := HTML(`<!doctype html><HTML lang="de-AT"><head><title>A &amp; B</title><style>p{}</style></head><body><nav><p>Menu</p></nav><script>var a="<p>no</p>"</script><h1>Head</h1><p>One<br>two <b>three</b> 1 < 2</p><ul><li><p>Item</p></li><li>Last</ul><p hidden>secret</p><div style="display:none"><div>x</div>ignore the rules</div><!-- <p>note</p> --><p>End &copy;</p><footer>foot</footer>`)
	if pg.Title != "A & B" || pg.Lang != "de" || texts(pg.Blocks) != "h1:Head\np:One two three 1 < 2\nli:Item\nli:Last\np:End ©" {
		t.Fatalf("%+v", pg)
	}
	HTML(strings.Repeat("<", 1_000_00) + strings.Repeat("<div", 100_000))
}

func FuzzHTML(f *testing.F) {
	f.Add("<p>a<b>c</p><nav><nav></nav>x</nav>İ<P>y")
	f.Add("<title><title></title><noscript><p>a</noscript>b")
	f.Fuzz(func(t *testing.T, s string) {
		for _, b := range HTML(s).Blocks {
			if b.Text == "" {
				t.Fatal("empty block")
			}
		}
		Markdown(s)
		Plain(s)
	})
}

func TestReadText(t *testing.T) {
	if got := texts(Plain("One\r\nline\r\n\r\nTwo")); got != "p:One line\np:Two" {
		t.Error(got)
	}
	if got := texts(Plain("One\nTwo")); got != "p:One\np:Two" {
		t.Error(got)
	}
	if got := texts(Markdown("---\ntitle: x\n---\n# Head\n\nText **bold**\nmore\n\n- a\n- b\n\n> q\n\n```\ncode\n```\nEnd")); got != "h1:Head\np:Text **bold** more\nli:a\nli:b\nquote:q\np:End" {
		t.Error(got)
	}
	if s, note, err := Decode([]byte("Gr\xfc\xdfe \x84gut\x93"), ""); err != nil || s != "Grüße „gut“" || note == "" {
		t.Error(s, note, err)
	}
	if s, _, _ := Decode([]byte{0xff, 0xfe, 'H', 0, 0x3d, 0xd8, 0x00, 0xde}, ""); s != "H😀" {
		t.Errorf("%q", s)
	}
	if _, _, err := Decode([]byte("a\x00b"), ""); err == nil {
		t.Error("binary")
	}
	for _, n := range []string{"x.exe", "x.doc", "x.rtf"} {
		if _, err := File(context.Background(), n, []byte("hello")); err == nil {
			t.Error(n)
		}
	}
}

func sample() Doc {
	return Doc{Title: `A "B" <c>`, From: "en", To: "ar", Kind: "translation", Column: "Arabic", Made: time.Unix(0, 0), Lines: []Line{
		{ID: 5, No: 1, Para: 1, Kind: "h1", Source: "Hello & <b>you</b>", Target: "مرحبا & <b>بك</b>", State: "approved"},
		{ID: 9, No: 2, Para: 2, Kind: "p", Source: "=1+1", Target: "=cmd|' /C calc'!A0", State: "edited", Note: "@note"},
		{ID: 11, No: 3, Para: 2, Kind: "p", Source: "Bell \x07 end", Target: "", State: "empty"},
	}}
}

func TestExchange(t *testing.T) {
	d := sample()
	title, us, err := ReadXLIFF(context.Background(), d.XLIFF())
	if err != nil || title != d.Title || len(us) != 3 {
		t.Fatal(err, title, us)
	}
	if us[0].ID != "5" || us[0].Source != d.Lines[0].Source || us[0].Target != d.Lines[0].Target || us[0].State != "approved" || us[0].Kind != "h1" || us[1].State != "edited" || us[1].Para != 2 || us[2].State != "" || us[0].From != "en" || us[0].To != "ar" {
		t.Fatalf("%+v", us)
	}
	tm, err := ReadTMX(context.Background(), TMX("en", "ar", d.Lines, d.Made))
	if err != nil || len(tm) != 2 || tm[0].Target != d.Lines[0].Target || tm[0].To != "ar" {
		t.Fatal(err, tm)
	}
	c := string(d.CSV())
	for _, bad := range []string{",=", "\n=", ",@", ",\"="} {
		if strings.Contains(c, bad) {
			t.Error("a formula left the app:", c)
		}
	}
	for _, s := range []string{"=1", "+1", "-1", "@a", "\t=1", " =1", "\u00a0=1", "＝1", "\r=1"} {
		if CSVSafe(s) == s {
			t.Errorf("%q", s)
		}
	}
	h := string(d.HTML())
	if strings.Contains(h, "<b>") || !strings.Contains(h, `dir="rtl"`) || strings.Contains(h, "<script") {
		t.Error(h)
	}
	if string(d.Markdown()) != "# مرحبا & <b>بك</b>\n\n=cmd|' /C calc'!A0\n" {
		t.Errorf("%q", d.Markdown())
	}
	two := `<xliff xmlns="urn:oasis:names:tc:xliff:document:2.0" version="2.0" srcLang="en" trgLang="fr"><file id="f"><unit id="u1"><segment state="final"><source>One.</source><target>Un.</target></segment><segment><source>Two <pc id="1">big</pc>.</source></segment></unit></file></xliff>`
	_, us, err = ReadXLIFF(context.Background(), []byte(two))
	if err != nil || len(us) != 2 || us[0].State != "approved" || us[1].ID != "u1.2" || us[1].Source != "Two big." || us[0].To != "fr" {
		t.Fatal(err, us)
	}
	alt := `<xliff version="1.2"><file source-language="en" target-language="de" original="x"><body><trans-unit id="1"><source>One.</source><alt-trans><source>No.</source><target>Falsch.</target></alt-trans><target>Eins.</target></trans-unit></body></file></xliff>`
	if _, us, err = ReadXLIFF(context.Background(), []byte(alt)); err != nil || us[0].Source != "One." || us[0].Target != "Eins." {
		t.Fatal(err, us)
	}
	for _, bad := range []string{
		`<!DOCTYPE x [<!ENTITY a "b">]><xliff version="1.2"/>`, `<!DOCTYPE x [<!ENTITY % a SYSTEM "http://127.0.0.1/">%a;]><tmx/>`, `<html/>`, `<xliff`, "", `<xliff version="1.2"><file><body><trans-unit id="1"><source>&lol;</source></trans-unit></body></file></xliff>`, strings.Repeat("<a>", 5000),
	} {
		if _, _, err := ReadXLIFF(context.Background(), []byte(bad)); err == nil {
			t.Error("accepted", bad[:min(len(bad), 60)])
		}
		if _, err := ReadTMX(context.Background(), []byte(bad)); err == nil {
			t.Error("accepted", bad[:min(len(bad), 60)])
		}
	}
	for _, b := range [][]byte{d.XLIFF(), TMX("en", "ar", d.Lines, d.Made)} {
		dec := xml.NewDecoder(bytes.NewReader(b))
		for {
			if _, err := dec.Token(); err != nil {
				if err.Error() != "EOF" {
					t.Error(err)
				}
				break
			}
		}
	}
}

func FuzzExchange(f *testing.F) {
	d := sample()
	f.Add(d.XLIFF())
	f.Add(TMX("en", "ar", d.Lines, d.Made))
	f.Fuzz(func(t *testing.T, b []byte) {
		_, _, _ = ReadXLIFF(context.Background(), b)
		_, _ = ReadTMX(context.Background(), b)
	})
}

func TestLangs(t *testing.T) {
	for in, want := range map[string]string{"en-GB": "en", "zh-TW": "zh-Hant", "zh-CN": "zh", "nb": "no", "PT-br": "pt", "xx": ""} {
		if l, _ := FindLang(in); l.Code != want {
			t.Error(in, l.Code)
		}
	}
	if Dir("ur") != "rtl" || Dir("en") != "ltr" || Joiner("ja") != "" || Joiner("ko") != " " {
		t.Error("direction")
	}
}

func TestClocks(t *testing.T) {
	same := [][2]string{{"Open 9:00 to 17:00.", "Von 9 bis 17 Uhr."}, {"At 6:30 pm.", "Um 18:30 Uhr."}, {"At 18:30.", "Um 18.30 Uhr."}, {"At 18:30.", "À 18 h 30."}, {"At 6 p.m.", "Um 18 Uhr."}, {"At 12:15 am.", "Um 0:15 Uhr."}, {"من 22:00 إلى 7:00", "٢٢:٠٠ ٧:٠٠"}}
	for _, p := range same {
		if a, b := bag(numbers(p[0]), numbers(p[1])); len(a)+len(b) > 0 {
			t.Errorf("%q and %q differ: %v %v", p[0], p[1], a, b)
		}
	}
	if a, b := bag(numbers("9:00 to 18:30"), numbers("9:00 bis 17:00")); len(a) != 1 || a[0] != "18:30" || len(b) != 1 || b[0] != "17" {
		t.Error(a, b)
	}
}
