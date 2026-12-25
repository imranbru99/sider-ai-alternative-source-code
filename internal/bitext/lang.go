// Package bitext holds everything that works on a text and its second column without a database:
// reading files, cutting into passages, checks, similarity, versions and exchange formats.
package bitext

import "strings"

// Lang describes a language offered in the forms.
type Lang struct {
	Code, Name, Native string
	RTL                bool
}

// Langs is the list offered in the forms, sorted by English name.
var Langs = []Lang{
	{"am", "Amharic", "አማርኛ", false}, {"ar", "Arabic", "العربية", true}, {"hy", "Armenian", "Հայերեն", false}, {"bn", "Bengali", "বাংলা", false},
	{"bg", "Bulgarian", "Български", false}, {"my", "Burmese", "မြန်မာ", false}, {"ca", "Catalan", "Català", false}, {"zh", "Chinese (simplified)", "简体中文", false},
	{"zh-Hant", "Chinese (traditional)", "繁體中文", false}, {"hr", "Croatian", "Hrvatski", false}, {"cs", "Czech", "Čeština", false}, {"da", "Danish", "Dansk", false},
	{"nl", "Dutch", "Nederlands", false}, {"en", "English", "English", false}, {"et", "Estonian", "Eesti", false}, {"fi", "Finnish", "Suomi", false},
	{"fr", "French", "Français", false}, {"ka", "Georgian", "ქართული", false}, {"de", "German", "Deutsch", false}, {"el", "Greek", "Ελληνικά", false},
	{"he", "Hebrew", "עברית", true}, {"hi", "Hindi", "हिन्दी", false}, {"hu", "Hungarian", "Magyar", false}, {"id", "Indonesian", "Bahasa Indonesia", false},
	{"it", "Italian", "Italiano", false}, {"ja", "Japanese", "日本語", false}, {"km", "Khmer", "ខ្មែរ", false}, {"ko", "Korean", "한국어", false},
	{"lo", "Lao", "ລາວ", false}, {"lv", "Latvian", "Latviešu", false}, {"lt", "Lithuanian", "Lietuvių", false}, {"ms", "Malay", "Bahasa Melayu", false},
	{"mr", "Marathi", "मराठी", false}, {"ne", "Nepali", "नेपाली", false}, {"no", "Norwegian", "Norsk", false}, {"ps", "Pashto", "پښتو", true},
	{"fa", "Persian", "فارسی", true}, {"pl", "Polish", "Polski", false}, {"pt", "Portuguese", "Português", false}, {"pa", "Punjabi", "ਪੰਜਾਬੀ", false},
	{"ro", "Romanian", "Română", false}, {"ru", "Russian", "Русский", false}, {"sr", "Serbian", "Српски", false}, {"si", "Sinhala", "සිංහල", false},
	{"sk", "Slovak", "Slovenčina", false}, {"sl", "Slovenian", "Slovenščina", false}, {"es", "Spanish", "Español", false}, {"sw", "Swahili", "Kiswahili", false},
	{"sv", "Swedish", "Svenska", false}, {"ta", "Tamil", "தமிழ்", false}, {"te", "Telugu", "తెలుగు", false}, {"th", "Thai", "ไทย", false},
	{"tr", "Turkish", "Türkçe", false}, {"uk", "Ukrainian", "Українська", false}, {"ur", "Urdu", "اردو", true}, {"vi", "Vietnamese", "Tiếng Việt", false},
}

var byCode = func() map[string]Lang {
	m := map[string]Lang{}
	for _, l := range Langs {
		m[l.Code] = l
	}
	return m
}()

// FindLang returns a listed language. Region tags such as en-GB fall back to the language itself.
func FindLang(code string) (Lang, bool) {
	code = strings.ReplaceAll(strings.TrimSpace(code), "_", "-")
	if l, ok := byCode[code]; ok {
		return l, true
	}
	low := strings.ToLower(code)
	switch {
	case strings.HasPrefix(low, "zh-hant"), low == "zh-tw", low == "zh-hk", low == "zh-mo":
		return byCode["zh-Hant"], true
	case low == "nb", low == "nn", strings.HasPrefix(low, "nb-"), strings.HasPrefix(low, "nn-"):
		return byCode["no"], true
	case low == "iw":
		return byCode["he"], true
	}
	base, _, _ := strings.Cut(low, "-")
	l, ok := byCode[base]
	return l, ok
}

// Dir returns the writing direction for HTML.
func Dir(code string) string {
	if l, ok := FindLang(code); ok && l.RTL {
		return "rtl"
	}
	return "ltr"
}

// LangName returns the English name, or the code itself.
func LangName(code string) string {
	if l, ok := FindLang(code); ok {
		return l.Name
	}
	return code
}

// unspaced reports whether sentences follow each other without a space.
func unspaced(code string) bool {
	l, _ := FindLang(code)
	switch l.Code {
	case "zh", "zh-Hant", "ja":
		return true
	}
	return false
}

// Joiner returns what stands between two passages of one paragraph.
func Joiner(code string) string {
	if unspaced(code) {
		return ""
	}
	return " "
}
