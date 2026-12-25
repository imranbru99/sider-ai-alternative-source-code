package bitext

import (
	"bytes"
	"context"
	"encoding/binary"
	"path"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

// Decode turns the bytes of a text file into a string. UTF-8 and UTF-16 with a mark are certain; Western Windows text is accepted with a note.
func Decode(b []byte, declared string) (string, string, error) {
	switch {
	case bytes.HasPrefix(b, []byte{0xef, 0xbb, 0xbf}):
		b = b[3:]
	case bytes.HasPrefix(b, []byte{0xff, 0xfe}), bytes.HasPrefix(b, []byte{0xfe, 0xff}):
		var o binary.ByteOrder = binary.LittleEndian
		if b[0] == 0xfe {
			o = binary.BigEndian
		}
		b = b[2:]
		u := make([]uint16, len(b)/2)
		for i := range u {
			u[i] = o.Uint16(b[2*i:])
		}
		return string(utf16.Decode(u)), "", nil
	}
	if bytes.IndexByte(b, 0) >= 0 {
		return "", "", problem("This is not a text file.")
	}
	if utf8.Valid(b) {
		return string(b), "", nil
	}
	declared = strings.ToLower(strings.TrimSpace(declared))
	switch declared {
	case "", "utf-8", "utf8", "iso-8859-1", "latin1", "windows-1252", "cp1252", "iso-8859-15", "us-ascii":
	default:
		return "", "", problem("The letters are stored as %s, which is not supported. Save the text as UTF-8 and try again.", Clean(declared[:min(len(declared), 30)]))
	}
	odd := 0
	for _, c := range b {
		if c >= 0x80 {
			odd++
		}
	}
	if odd*2 > len(b) {
		return "", "", problem("The letters of this file are stored in an unknown way. Save it as UTF-8 and try again.")
	}
	rs := make([]rune, len(b))
	for i, c := range b {
		rs[i] = rune(c)
		if c >= 0x80 && c < 0xa0 {
			if rs[i] = winAnsi[c]; rs[i] == 0 {
				rs[i] = ' '
			}
		}
	}
	return string(rs), "This text is not stored as UTF-8. It was read as Western European. Check accents and quotation marks.", nil
}

// File reads an uploaded file by its content and name.
func File(ctx context.Context, name string, data []byte) (Page, error) {
	ext := strings.ToLower(path.Ext(strings.ReplaceAll(name, "\\", "/")))
	switch {
	case len(data) == 0:
		return Page{}, problem("This file is empty.")
	case bytes.Contains(data[:min(len(data), 1024)], []byte("%PDF-")):
		return PDF(ctx, data)
	case bytes.HasPrefix(data, []byte("PK")):
		return DOCX(ctx, data)
	case bytes.HasPrefix(data, []byte{0xd0, 0xcf, 0x11, 0xe0}):
		return Page{}, problem("This is an old .doc file or one that is protected with a password. Save it as .docx without a password.")
	}
	switch ext {
	case ".txt", ".md", ".markdown", ".html", ".htm", ".text", "":
	default:
		return Page{}, problem("This kind of file cannot be read here. Use txt, md, html, docx or pdf.")
	}
	s, note, err := Decode(data, "")
	if err != nil {
		return Page{}, err
	}
	pg := Page{}
	switch ext {
	case ".html", ".htm":
		pg = HTML(s)
	case ".md", ".markdown":
		pg.Blocks = Markdown(s)
	default:
		pg.Blocks = Plain(s)
	}
	if note != "" {
		pg.Notes = append(pg.Notes, note)
	}
	return pg, nil
}
