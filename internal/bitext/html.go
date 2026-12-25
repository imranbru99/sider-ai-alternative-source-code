package bitext

import (
	"html"
	"regexp"
	"strings"
)

// Page is what was read from a file or a web page.
type Page struct {
	Title, Lang string
	Blocks      []Block
	Notes       []string // what could not be read, in plain words
}

var (
	attrLang  = regexp.MustCompile(`(?i)<html[^>]{0,500}\slang\s*=\s*["']?([a-zA-Z-]{2,12})`)
	skipTags  = map[string]bool{"script": true, "style": true, "noscript": true, "template": true, "svg": true, "math": true, "nav": true, "footer": true, "aside": true, "form": true, "select": true, "button": true, "iframe": true, "object": true, "textarea": true, "head": true}
	rawTags   = map[string]bool{"script": true, "style": true, "textarea": true, "title": true, "iframe": true, "noscript": true}
	voidTags  = map[string]bool{"br": true, "hr": true, "img": true, "input": true, "meta": true, "link": true, "wbr": true, "area": true, "base": true, "col": true, "embed": true, "source": true, "track": true}
	blockTags = map[string]string{"p": "p", "div": "p", "section": "p", "article": "p", "main": "p", "header": "p", "li": "li", "dt": "li", "dd": "li", "blockquote": "quote", "h1": "h1", "h2": "h2", "h3": "h3", "h4": "h3", "h5": "h3", "h6": "h3", "td": "p", "th": "p", "tr": "p", "table": "p", "ul": "p", "ol": "p", "dl": "p", "figure": "p", "figcaption": "p", "caption": "p", "address": "p", "body": "p", "pre": "p", "summary": "p", "details": "p", "hr": "p"}
)

type tag struct {
	name       string
	close      bool
	text       string // text before the tag
	hidden, ok bool
}

// HTML reads the paragraphs of a page. Menus, forms, scripts and hidden parts are left out. Nothing the page points to is loaded.
func HTML(src string) Page {
	pg := Page{}
	if m := attrLang.FindStringSubmatch(src[:min(len(src), 20000)]); m != nil {
		if l, ok := FindLang(m[1]); ok {
			pg.Lang = l.Code
		}
	}
	all, art := []Block{}, []Block{}
	var buf strings.Builder
	kind, inArt := "p", 0
	var skip []string // open tags inside a part that is left out
	flush := func() {
		if t := Clean(html.UnescapeString(buf.String())); t != "" {
			b := Block{kind, t}
			all = append(all, b)
			if inArt > 0 {
				art = append(art, b)
			}
		}
		buf.Reset()
		kind = "p"
	}
	low := asciiLower(src)
	for i := 0; i < len(src); {
		t, next := nextTag(src, low, i)
		if len(skip) == 0 {
			buf.WriteString(t.text)
		}
		i = next
		if !t.ok {
			break
		}
		if t.name == "title" && !t.close {
			end := strings.Index(low[i:], "</title")
			if end < 0 {
				break
			}
			if pg.Title == "" {
				pg.Title = Clean(html.UnescapeString(src[i : i+end]))
			}
			i += end
			continue
		}
		if len(skip) > 0 {
			switch {
			case t.close && t.name == skip[0] && len(skip) == 1:
				skip = nil
			case t.close && len(skip) > 1 && t.name == skip[0]:
				skip = skip[:len(skip)-1]
			case !t.close && t.name == skip[0]:
				skip = append(skip, t.name)
			}
			continue
		}
		if !t.close && (skipTags[t.name] || t.hidden && !voidTags[t.name]) {
			flush()
			if rawTags[t.name] {
				if end := strings.Index(low[i:], "</"+t.name); end >= 0 {
					i += end
				} else {
					i = len(src)
				}
				if t.name == "noscript" || t.name == "iframe" {
					skip = []string{t.name}
				}
				continue
			}
			skip = []string{t.name}
			continue
		}
		if t.name == "br" {
			buf.WriteString("\n")
		}
		if t.name == "img" || t.name == "input" {
			continue
		}
		if k, ok := blockTags[t.name]; ok {
			keep := kind
			flush()
			if (t.name == "article" || t.name == "main") && !t.close {
				inArt++
			} else if (t.name == "article" || t.name == "main") && inArt > 0 {
				inArt--
			}
			if !t.close {
				if k == "p" && (keep == "li" || keep == "quote") && t.name == "p" {
					k = keep // <li><p>
				}
				kind = k
			}
		}
	}
	flush()
	pg.Blocks = all
	if n := size(art); n > 200 && n*3 > size(all) {
		pg.Blocks = art
	}
	return pg
}

func size(bs []Block) int {
	n := 0
	for _, b := range bs {
		n += len(b.Text)
	}
	return n
}

// asciiLower keeps every byte position, unlike strings.ToLower.
func asciiLower(s string) string {
	b := []byte(s)
	for i, c := range b {
		if c >= 'A' && c <= 'Z' {
			b[i] = c + 32
		}
	}
	return string(b)
}

// nextTag returns the text up to the next tag and the tag itself.
func nextTag(src, low string, i int) (tag, int) {
	start := i
	for {
		j := strings.IndexByte(src[i:], '<')
		if j < 0 {
			return tag{text: src[start:]}, len(src)
		}
		i += j
		if strings.HasPrefix(src[i:], "<!--") {
			end := strings.Index(src[i+4:], "-->")
			if end < 0 {
				return tag{text: src[start:i]}, len(src)
			}
			return tag{text: src[start:i], ok: true, name: "!"}, i + 4 + end + 3
		}
		if i+1 < len(src) && (src[i+1] == '!' || src[i+1] == '?' || src[i+1] == '/' || low[i+1] >= 'a' && low[i+1] <= 'z') {
			break
		}
		i++ // a plain "<" in the text
	}
	t := tag{text: src[start:i], ok: true}
	p := i + 1
	if p < len(src) && src[p] == '/' {
		t.close = true
		p++
	}
	from := p
	for p < len(low) && (low[p] >= 'a' && low[p] <= 'z' || low[p] >= '0' && low[p] <= '9') {
		p++
	}
	t.name = low[from:p]
	quote := byte(0)
	attrs := p
	for ; p < len(src); p++ {
		c := src[p]
		if quote != 0 {
			if c == quote {
				quote = 0
			}
			continue
		}
		if c == '"' || c == '\'' {
			quote = c
		} else if c == '>' {
			break
		}
	}
	a := low[attrs:min(p, len(low))]
	if !t.close && a != "" && len(a) < 4000 {
		t.hidden = hiddenAttr.MatchString(a)
	}
	return t, min(p+1, len(src))
}

var hiddenAttr = regexp.MustCompile(`\shidden(\s|=|/|$)|aria-hidden\s*=\s*["']?true|style\s*=\s*["'][^"']{0,300}(display\s*:\s*none|visibility\s*:\s*hidden)|role\s*=\s*["']?(navigation|banner|search|dialog)`)
