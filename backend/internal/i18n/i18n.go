// Package i18n translates the Czech texts the service sends (errors, labels, task results,
// audit lines) into English when the client asks for it.
//
// The code keeps writing Czech; translation happens once, where a JSON response leaves the
// service. The catalog maps Czech templates to English ones. A template is the Czech text as it
// appears in the source: a constant string, a fmt format string, or a "+" concatenation with %s
// for every non-constant part. Values that fill the placeholders are translated too when they are
// catalog entries themselves (e.g. "zapnuto"). TestCatalogComplete keeps the catalog in step with
// the source.
package i18n

import (
	"bytes"
	"encoding/json"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"
)

// EN is the only translation; Czech is the source language.
const EN = "en"

// FromRequest returns EN when the first language in Accept-Language is English, else "" (Czech).
func FromRequest(r *http.Request) string {
	al := r.Header.Get("Accept-Language")
	first, _, _ := strings.Cut(al, ",")
	first, _, _ = strings.Cut(first, ";")
	first = strings.ToLower(strings.TrimSpace(first))
	if first == "en" || strings.HasPrefix(first, "en-") {
		return EN
	}
	return ""
}

// verb matches one fmt verb, including an explicit argument index (%[2]s).
var verb = regexp.MustCompile(`%(?:\[(\d+)\])?[-+# 0]*\d*(?:\.\d+)?[a-zA-Z%]`)

type tmpl struct {
	re  *regexp.Regexp
	en  string
	adj []int // i where capture i is directly followed by capture i+1 ("%s%s")
}

type catalog struct {
	exact   map[string]string
	byStart map[string][]tmpl // keyed by the literal prefix before the first verb (first 3 bytes)
	leading []tmpl            // templates that start with a verb
}

const prefixLen = 3

var (
	once sync.Once
	cat  catalog
)

func load() { cat = build(enCatalog) }

func build(m map[string]string) catalog {
	cat := catalog{exact: map[string]string{}, byStart: map[string][]tmpl{}}
	for cz, en := range m {
		locs := verb.FindAllStringIndex(cz, -1)
		real := 0
		for _, l := range locs {
			if cz[l[1]-1] != '%' {
				real++
			}
		}
		if real == 0 {
			cat.exact[strings.ReplaceAll(cz, "%%", "%")] = strings.ReplaceAll(en, "%%", "%")
			continue
		}
		var b strings.Builder
		b.WriteString("^")
		last, group, prevEnd := 0, 0, -1
		var adj []int
		for _, l := range locs {
			if cz[l[1]-1] != '%' {
				if l[0] == prevEnd {
					adj = append(adj, group-1)
				}
				prevEnd = l[1]
				group++
			}
			b.WriteString(regexp.QuoteMeta(cz[last:l[0]]))
			if cz[l[1]-1] == '%' {
				b.WriteString("%")
			} else {
				b.WriteString("(.*?)")
			}
			last = l[1]
		}
		b.WriteString(regexp.QuoteMeta(cz[last:]))
		b.WriteString("$")
		t := tmpl{re: regexp.MustCompile("(?s)" + b.String()), en: en, adj: adj}
		if locs[0][0] == 0 {
			cat.leading = append(cat.leading, t)
			continue
		}
		lit := cz[:locs[0][0]]
		if len(lit) > prefixLen {
			lit = lit[:prefixLen]
		}
		cat.byStart[lit] = append(cat.byStart[lit], t)
	}
	return cat
}

// T translates one text; texts without a translation come back unchanged.
func T(lang, s string) string {
	if lang != EN || !needsLook(s) {
		return s
	}
	once.Do(load)
	return cat.translate(s, 0)
}

// needsLook skips plain ASCII: every catalog template has Czech letters in its fixed part.
func needsLook(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= utf8.RuneSelf {
			return true
		}
	}
	return false
}

func (cat *catalog) translate(s string, depth int) string {
	if en, ok := cat.exact[s]; ok {
		return en
	}
	if depth > 2 || !needsLook(s) {
		return s
	}
	var cands []tmpl
	for n := prefixLen; n >= 1; n-- {
		if len(s) >= n {
			cands = append(cands, cat.byStart[s[:n]]...)
		}
	}
	cands = append(cands, cat.leading...)
	for _, t := range cands {
		m := t.re.FindStringSubmatch(s)
		if m == nil {
			continue
		}
		args := m[1:]
		for _, i := range t.adj {
			args[i], args[i+1] = cat.split(args[i] + args[i+1])
		}
		for i, a := range args {
			args[i] = cat.translate(a, depth+1)
		}
		return fill(t.en, args)
	}
	return s
}

// split divides the text of two adjacent placeholders: the lazy match gives the first one
// nothing, so prefer the split where the second (else the first) part is a catalog text.
func (cat *catalog) split(c string) (string, string) {
	for k := 0; k < len(c); k++ {
		if utf8.RuneStart(c[k]) {
			if _, ok := cat.exact[c[k:]]; ok {
				return c[:k], c[k:]
			}
		}
	}
	for k := len(c); k > 0; k-- {
		if k == len(c) || utf8.RuneStart(c[k]) {
			if _, ok := cat.exact[c[:k]]; ok {
				return c[:k], c[k:]
			}
		}
	}
	return c, ""
}

// fill puts the captured values into the English template in order (or by %[n]).
func fill(en string, args []string) string {
	next := 0
	return verb.ReplaceAllStringFunc(en, func(v string) string {
		if strings.HasSuffix(v, "%") {
			return "%"
		}
		i := next
		if m := verb.FindStringSubmatch(v); m[1] != "" {
			n, _ := strconv.Atoi(m[1])
			i = n - 1
		} else {
			next++
		}
		if i < 0 || i >= len(args) {
			return ""
		}
		return args[i]
	})
}

// JSON translates every string value of an encoded JSON document (keys stay).
func JSON(lang string, data []byte) []byte {
	if lang != EN || !needsLook(string(data)) {
		return data
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return data
	}
	changed := false
	v = walk(lang, v, &changed)
	if !changed {
		return data
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	if err := enc.Encode(v); err != nil {
		return data
	}
	return buf.Bytes()
}

func walk(lang string, v any, changed *bool) any {
	switch x := v.(type) {
	case string:
		t := T(lang, x)
		*changed = *changed || t != x
		return t
	case []any:
		for i := range x {
			x[i] = walk(lang, x[i], changed)
		}
	case map[string]any:
		for k := range x {
			x[k] = walk(lang, x[k], changed)
		}
	}
	return v
}
