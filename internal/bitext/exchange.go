package bitext

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/xml"
	"errors"
	"html"
	"io"
	"strconv"
	"strings"
	"time"
)

// Line is one passage with its second column, ready to leave the app.
type Line struct {
	ID                    int64
	No, Para              int
	Kind                  string
	Source, Target, State string
	Note                  string
}

// Doc is a text with one second column.
type Doc struct {
	Title, From, To, Kind string // Kind is the kind of the second column
	Column                string
	Lines                 []Line
	Made                  time.Time
}

// CSVSafe keeps spreadsheets from running a cell as a formula.
func CSVSafe(s string) string {
	if t := strings.TrimLeft(s, " \t\r\n\u00a0\ufeff"); t != "" && strings.ContainsRune("=+-@＝＋－＠", []rune(t)[0]) || strings.HasPrefix(s, "\t") || strings.HasPrefix(s, "\r") {
		return "'" + s
	}
	return s
}

// CSV writes one line per passage.
func (d Doc) CSV() []byte {
	var b bytes.Buffer
	b.WriteString("\ufeff") // spreadsheets recognise UTF-8 by this mark
	w := csv.NewWriter(&b)
	_ = w.Write([]string{"number", "source", "second_column", "state", "note"})
	for _, l := range d.Lines {
		_ = w.Write([]string{strconv.Itoa(l.No), CSVSafe(l.Source), CSVSafe(l.Target), l.State, CSVSafe(l.Note)})
	}
	w.Flush()
	return b.Bytes()
}

// flow joins the passages of the second column to paragraphs.
func (d Doc) flow(each func(kind, text string)) {
	lang := d.To
	var cur []string
	for i, l := range d.Lines {
		if l.Target != "" {
			cur = append(cur, strings.Join(strings.Fields(l.Target), " "))
		}
		if i+1 == len(d.Lines) || d.Lines[i+1].Para != l.Para {
			if len(cur) > 0 {
				each(l.Kind, strings.Join(cur, Joiner(lang)))
			}
			cur = nil
		}
	}
}

// Text writes the second column alone as plain text.
func (d Doc) Text() []byte {
	var b bytes.Buffer
	d.flow(func(_, t string) { b.WriteString(t + "\n\n") })
	return bytes.TrimSuffix(b.Bytes(), []byte("\n"))
}

// Markdown writes the second column alone with headings, lists and quotations.
func (d Doc) Markdown() []byte {
	var b bytes.Buffer
	last := ""
	d.flow(func(k, t string) {
		if last == "li" && k != "li" {
			b.WriteString("\n")
		}
		last = k
		switch k {
		case "h1", "h2", "h3":
			b.WriteString(strings.Repeat("#", int(k[1]-'0')) + " " + t + "\n\n")
		case "li":
			b.WriteString("- " + t + "\n")
		case "quote":
			b.WriteString("> " + t + "\n\n")
		default:
			if n := strings.IndexAny(t, "#>-+*"); n == 0 && (strings.HasPrefix(t[1:], " ") || t[0] == '#' || t[0] == '>') {
				t = "\\" + t // a paragraph that would turn into a list or heading
			}
			b.WriteString(t + "\n\n")
		}
	})
	return append(bytes.TrimRight(b.Bytes(), "\n"), '\n')
}

// HTML writes both columns next to each other as a page without scripts or outside parts.
func (d Doc) HTML() []byte {
	var b bytes.Buffer
	e := html.EscapeString
	b.WriteString(`<!doctype html><html lang="` + e(d.From) + `"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>` + e(d.Title) + `</title><style>body{font:17px/1.6 Georgia,"Noto Serif",serif;max-width:1100px;margin:32px auto;padding:0 20px;color:#1b1b1b}table{border-collapse:collapse;width:100%;table-layout:fixed}td,th{vertical-align:top;padding:8px 14px;border-bottom:1px solid #ddd;text-align:start;overflow-wrap:anywhere;unicode-bidi:isolate}col.n{width:3.2em}.n{color:#777;font:13px/2 sans-serif}.h1{font-size:1.5em;font-weight:700}.h2,.h3{font-size:1.2em;font-weight:700}.quote{font-style:italic}@media print{tr{break-inside:avoid}}</style></head><body><h1 dir="auto">` + e(d.Title) + `</h1><table><colgroup><col class="n"><col><col></colgroup><tr><th class="n">No.</th><th>` + e(LangName(d.From)) + `</th><th>` + e(d.Column) + `</th></tr>` + "\n")
	for _, l := range d.Lines {
		b.WriteString(`<tr id="p` + strconv.Itoa(l.No) + `"><td class="n">` + strconv.Itoa(l.No) + `</td><td class="` + e(l.Kind) + `" lang="` + e(d.From) + `" dir="` + Dir(d.From) + `">` + e(l.Source) + `</td><td class="` + e(l.Kind) + `" lang="` + e(d.To) + `" dir="` + Dir(d.To) + `">` + strings.ReplaceAll(e(l.Target), "\n", "<br>") + "</td></tr>\n")
	}
	b.WriteString("</table></body></html>\n")
	return b.Bytes()
}

// xmlText drops characters that XML cannot hold and escapes the rest.
func xmlText(s string) string {
	s = strings.Map(func(r rune) rune {
		if r < 0x20 && r != '\n' && r != '\t' || r == 0xfffe || r == 0xffff || r >= 0xd800 && r < 0xe000 {
			return -1
		}
		return r
	}, s)
	var b bytes.Buffer
	_ = xml.EscapeText(&b, []byte(s))
	return b.String()
}

var xliffState = map[string]string{"empty": "new", "draft": "needs-review-translation", "edited": "translated", "approved": "final"}

// XLIFF writes version 1.2, which nearly all translation tools read.
func (d Doc) XLIFF() []byte {
	var b bytes.Buffer
	b.WriteString(`<?xml version="1.0" encoding="UTF-8"?>` + "\n" + `<xliff version="1.2" xmlns="urn:oasis:names:tc:xliff:document:1.2"><file original="` + xmlText(d.Title) + `" source-language="` + xmlText(d.From) + `" target-language="` + xmlText(d.To) + `" datatype="plaintext"><body>` + "\n")
	for _, l := range d.Lines {
		b.WriteString(`<trans-unit id="` + strconv.FormatInt(l.ID, 10) + `" resname="` + strconv.Itoa(l.No) + `" restype="x-` + xmlText(l.Kind) + "-" + strconv.Itoa(l.Para) + `" xml:space="preserve"`)
		if l.State == "approved" {
			b.WriteString(` approved="yes"`)
		}
		b.WriteString(`><source xml:lang="` + xmlText(d.From) + `">` + xmlText(l.Source) + `</source><target xml:lang="` + xmlText(d.To) + `" state="` + xliffState[l.State] + `">` + xmlText(l.Target) + `</target>`)
		if l.Note != "" {
			b.WriteString(`<note>` + xmlText(l.Note) + `</note>`)
		}
		b.WriteString("</trans-unit>\n")
	}
	b.WriteString("</body></file></xliff>\n")
	return b.Bytes()
}

// TMX writes translation pairs, version 1.4.
func TMX(from, to string, lines []Line, made time.Time) []byte {
	var b bytes.Buffer
	b.WriteString(`<?xml version="1.0" encoding="UTF-8"?>` + "\n" + `<tmx version="1.4"><header creationtool="Loanword" creationtoolversion="1" segtype="sentence" o-tmf="Loanword" adminlang="en" srclang="` + xmlText(from) + `" datatype="plaintext" creationdate="` + made.UTC().Format("20060102T150405Z") + `"/><body>` + "\n")
	for _, l := range lines {
		if l.Source == "" || l.Target == "" {
			continue
		}
		b.WriteString(`<tu><tuv xml:lang="` + xmlText(from) + `"><seg>` + xmlText(l.Source) + `</seg></tuv><tuv xml:lang="` + xmlText(to) + `"><seg>` + xmlText(l.Target) + "</seg></tuv></tu>\n")
	}
	b.WriteString("</body></tmx>\n")
	return b.Bytes()
}

// Unit is a pair read from an exchange file.
type Unit struct {
	ID, Kind       string
	Para           int
	Source, Target string
	State          string
	From, To       string
}

const maxUnits = 50_000

func xmlErr(err error) error {
	var p Problem
	if errors.As(err, &p) {
		return p
	}
	return problem("This file is not well-formed XML. It was not read.")
}

// ReadXLIFF reads versions 1.2 and 2.x. Marks inside a sentence are kept as their text.
func ReadXLIFF(ctx context.Context, data []byte) (title string, units []Unit, err error) {
	x := newXML(&bounded{bytes.NewReader(data), maxXML, ctx})
	var from, to, root string
	var u *Unit
	var dst *strings.Builder
	var src, tgt strings.Builder
	in, skip, total := "", 0, 0
	unitID, segs := "", 0
	for {
		t, e := x.next()
		if e == io.EOF {
			break
		}
		if e != nil {
			return "", nil, xmlErr(e)
		}
		if skip > 0 {
			switch t.(type) {
			case xml.StartElement:
				skip++
			case xml.EndElement:
				skip--
			}
			continue
		}
		switch t := t.(type) {
		case xml.StartElement:
			n := t.Name.Local
			if root == "" {
				if root = n; n != "xliff" {
					return "", nil, problem("This is not an XLIFF file.")
				}
			}
			switch n {
			case "xliff":
				from, to = attr(t, "srcLang"), attr(t, "trgLang")
			case "file":
				if v := attr(t, "source-language"); v != "" {
					from, to = v, attr(t, "target-language")
				}
				if title == "" {
					title = Clean(attr(t, "original"))
				}
			case "trans-unit":
				u = &Unit{ID: attr(t, "id"), From: from, To: to}
				if p := strings.Split(strings.TrimPrefix(attr(t, "restype"), "x-"), "-"); len(p) == 2 {
					u.Kind = p[0]
					u.Para, _ = strconv.Atoi(p[1])
				}
				if attr(t, "approved") == "yes" {
					u.State = "approved"
				}
				src.Reset()
				tgt.Reset()
			case "unit":
				unitID, segs = attr(t, "id"), 0
			case "segment":
				segs++
				id := unitID
				if segs > 1 {
					id += "." + strconv.Itoa(segs)
				}
				u = &Unit{ID: id, From: from, To: to}
				if s := attr(t, "state"); s == "final" {
					u.State = "approved"
				}
				src.Reset()
				tgt.Reset()
			case "source", "target":
				if u != nil && dst == nil {
					in, dst = n, &src
					if n == "target" {
						dst = &tgt
						if s := attr(t, "state"); u.State == "" && (s == "final" || s == "signed-off") {
							u.State = "approved"
						} else if u.State == "" && strings.HasPrefix(s, "needs-") {
							u.State = "draft"
						}
					}
				}
			case "alt-trans", "seg-source", "notes", "note", "header", "matches", "skeleton":
				skip = 1 // offers from other tools and notes are not the translation
			}
		case xml.EndElement:
			switch n := t.Name.Local; n {
			case "source", "target":
				if n == in {
					in, dst = "", nil
				}
			case "trans-unit", "segment":
				if u != nil {
					u.Source, u.Target = Clean(src.String()), Clean(tgt.String())
					if u.Target != "" && u.State == "" {
						u.State = "edited"
					}
					if u.Source != "" {
						if len(units) >= maxUnits {
							return "", nil, problem("This file holds more than %d pairs.", maxUnits)
						}
						units = append(units, *u)
					}
				}
				u, in, dst = nil, "", nil
			}
		case xml.CharData:
			if dst != nil {
				if total += len(t); total > 16*MaxText {
					return "", nil, problem("This file holds more text than fits. Split it into parts.")
				}
				dst.Write(t)
			}
		}
	}
	if len(units) == 0 {
		return title, nil, problem("No passages were found in this file.")
	}
	return title, units, nil
}

// ReadTMX reads pairs for the memory. The first language of a unit that is not the source counts as the translation unless one is asked for.
func ReadTMX(ctx context.Context, data []byte) ([]Unit, error) {
	x := newXML(&bounded{bytes.NewReader(data), maxXML, ctx})
	var out []Unit
	main, root, lang := "", "", ""
	type seg struct{ lang, text string }
	var segs []seg
	var cur strings.Builder
	in, total := false, 0
	for {
		t, e := x.next()
		if e == io.EOF {
			break
		}
		if e != nil {
			return nil, xmlErr(e)
		}
		switch t := t.(type) {
		case xml.StartElement:
			if root == "" {
				if root = t.Name.Local; root != "tmx" {
					return nil, problem("This is not a TMX file.")
				}
			}
			switch t.Name.Local {
			case "header":
				main = attr(t, "srclang")
			case "tu":
				segs = nil
			case "tuv":
				lang = attr(t, "lang")
			case "seg":
				in = true
				cur.Reset()
			}
		case xml.EndElement:
			switch t.Name.Local {
			case "seg":
				in = false
				if s := Clean(cur.String()); s != "" && len(segs) < 60 {
					segs = append(segs, seg{lang, s})
				}
			case "tu":
				src := -1
				for i, s := range segs {
					if strings.EqualFold(s.lang, main) {
						src = i
						break
					}
				}
				if src < 0 && len(segs) > 0 {
					src = 0
				}
				for i, s := range segs {
					if i != src && s.lang != segs[src].lang {
						if len(out) >= maxUnits {
							return nil, problem("This file holds more than %d pairs.", maxUnits)
						}
						out = append(out, Unit{Source: segs[src].text, From: segs[src].lang, Target: s.text, To: s.lang})
					}
				}
				segs = nil
			}
		case xml.CharData:
			if in {
				if total += len(t); total > 16*MaxText {
					return nil, problem("This file holds more text than fits. Split it into parts.")
				}
				cur.Write(t)
			}
		}
	}
	if len(out) == 0 {
		return nil, problem("No pairs were found in this file.")
	}
	return out, nil
}
