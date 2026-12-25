package bitext

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"strings"
)

const (
	maxEntries = 3000
	maxXML     = 24 << 20 // unpacked size of one document
	maxDepth   = 150
)

// Problem is a reason for refusing a file, written for the person who uploaded it.
type Problem string

func (p Problem) Error() string { return string(p) }

func problem(format string, args ...any) error { return Problem(fmt.Sprintf(format, args...)) }

// bounded returns an error instead of more than max bytes, whatever the archive claims about its size.
type bounded struct {
	r    io.Reader
	left int64
	ctx  context.Context
}

var errTooBig = Problem("This file unpacks to far more than a text needs. It was not read any further.")

func (b *bounded) Read(p []byte) (int, error) {
	if b.ctx.Err() != nil {
		return 0, Problem("Reading this file took too long. Save it again as plain text or split it.")
	}
	n, err := b.r.Read(p)
	if b.left -= int64(n); b.left < 0 {
		return 0, errTooBig
	}
	return n, err
}

// DOCX reads the paragraphs of a Word file. Only the main document part is opened: pictures, macros, links to templates and embedded files are never touched.
func DOCX(ctx context.Context, data []byte) (Page, error) {
	pg := Page{}
	z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return pg, problem("This is not a readable Word file. Save it again as .docx and try once more.")
	}
	if len(z.File) > maxEntries {
		return pg, problem("This file holds more than %d parts. It was not read.", maxEntries)
	}
	var doc *zip.File
	has := map[string]bool{}
	for _, f := range z.File {
		n := strings.TrimPrefix(strings.ReplaceAll(f.Name, "\\", "/"), "/")
		if n == "word/document.xml" {
			if doc != nil {
				return pg, problem("This file holds its main text twice. It was not read.")
			}
			doc = f
		}
		has[n] = true
	}
	if doc == nil {
		if has["EncryptedPackage"] {
			return pg, problem("This file is protected with a password.")
		}
		return pg, problem("This file has no Word text in it.")
	}
	rc, err := doc.Open()
	if err != nil {
		return pg, problem("The text of this file cannot be unpacked. It may be damaged or protected.")
	}
	defer rc.Close()
	pg.Blocks, pg.Notes, err = wordXML(&bounded{rc, maxXML, ctx})
	if err != nil {
		var p Problem
		if errors.As(err, &p) {
			return pg, p
		}
		return pg, problem("The text of this file is damaged and could not be read to its end.")
	}
	for name, note := range map[string]string{"word/footnotes.xml": "footnotes", "word/endnotes.xml": "endnotes", "word/comments.xml": "comments"} {
		if has[name] {
			pg.Notes = append(pg.Notes, "The file has "+note+". They were not taken over.")
		}
	}
	return pg, nil
}

// xmlReader refuses entity declarations and deep nesting. The decoder itself never loads anything from outside.
type xmlReader struct {
	*xml.Decoder
	depth int
}

func newXML(r io.Reader) *xmlReader {
	d := xml.NewDecoder(r)
	d.Strict = true
	d.CharsetReader = func(cs string, in io.Reader) (io.Reader, error) {
		switch strings.ToLower(cs) {
		case "utf-8", "utf8", "us-ascii", "ascii":
			return in, nil
		}
		return nil, Problem("This file is not written in UTF-8. Save it as UTF-8 and try again.")
	}
	return &xmlReader{Decoder: d}
}

func (x *xmlReader) next() (xml.Token, error) {
	t, err := x.RawTokenSafe()
	switch t := t.(type) {
	case xml.StartElement:
		if x.depth++; x.depth > maxDepth {
			return nil, Problem("This file is nested too deeply. It was not read.")
		}
		if len(t.Attr) > 200 {
			return nil, Problem("This file has an element with too many attributes. It was not read.")
		}
	case xml.EndElement:
		x.depth--
	case xml.Directive:
		if s := strings.ToUpper(string(t)); strings.Contains(s, "ENTITY") || strings.HasPrefix(strings.TrimSpace(s), "DOCTYPE") && strings.Contains(s, "[") {
			return nil, Problem("This file declares its own entities. Such files are refused.")
		}
	}
	return t, err
}

// RawTokenSafe returns the next token with matched end tags.
func (x *xmlReader) RawTokenSafe() (xml.Token, error) { return x.Decoder.Token() }

func attr(e xml.StartElement, name string) string {
	for _, a := range e.Attr {
		if a.Name.Local == name {
			return a.Value
		}
	}
	return ""
}

func wordXML(r io.Reader) ([]Block, []string, error) {
	x := newXML(r)
	var out []Block
	type para struct {
		b    strings.Builder
		kind string
	}
	var open []*para
	total, skip, pics, inText := 0, 0, 0, false
	for {
		t, err := x.next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, nil, err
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
		var cur *para
		if len(open) > 0 {
			cur = open[len(open)-1]
		}
		switch t := t.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "p":
				if strings.Contains(t.Name.Space, "wordprocessingml") {
					open = append(open, &para{kind: "p"})
				}
			case "del", "moveFrom", "Fallback", "instrText", "delText": // removed text, doubles and field codes
				skip = 1
			case "t":
				inText = strings.Contains(t.Name.Space, "wordprocessingml")
			case "tab", "br", "cr":
				if cur != nil && strings.Contains(t.Name.Space, "wordprocessingml") {
					cur.b.WriteByte(' ')
				}
			case "noBreakHyphen":
				if cur != nil {
					cur.b.WriteRune('\u2011')
				}
			case "drawing", "pict":
				pics++
			case "pStyle":
				if cur != nil {
					v := strings.ToLower(attr(t, "val"))
					switch {
					case v == "title" || strings.HasSuffix(v, "1") && isHeading(v):
						cur.kind = "h1"
					case strings.HasSuffix(v, "2") && isHeading(v) || v == "subtitle":
						cur.kind = "h2"
					case isHeading(v):
						cur.kind = "h3"
					case strings.Contains(v, "quote"):
						cur.kind = "quote"
					case strings.HasPrefix(v, "list"):
						cur.kind = "li"
					}
				}
			case "numPr":
				if cur != nil && cur.kind == "p" {
					cur.kind = "li"
				}
			}
		case xml.EndElement:
			switch t.Name.Local {
			case "t":
				inText = false
			case "p":
				if cur != nil && strings.Contains(t.Name.Space, "wordprocessingml") {
					open = open[:len(open)-1]
					if s := Clean(cur.b.String()); s != "" {
						out = append(out, Block{cur.kind, s})
					}
				}
			}
		case xml.CharData:
			if inText && cur != nil {
				if total += len(t); total > 4*MaxText {
					return nil, nil, problem("This text is longer than %d characters. Split it into parts.", MaxText)
				}
				cur.b.Write(t)
			}
		}
	}
	var notes []string
	if pics > 0 {
		notes = append(notes, fmt.Sprintf("%d pictures or drawings were left out. Text inside pictures cannot be read.", pics))
	}
	return out, notes, nil
}

func isHeading(v string) bool {
	for _, p := range []string{"heading", "berschrift", "titre", "ttulo", "titolo", "kop", "rubrik", "overskrift"} {
		if strings.Contains(v, p) {
			return true
		}
	}
	return false
}
