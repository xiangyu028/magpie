package redact

import (
	"strings"
	"unicode"
)

// parseWordEntry splits a Masked words entry of the form "word => alias" into
// the word to find and the stand-in to send instead of a {{TERM_…}}
// placeholder. An entry without a valid stand-in (too short, identical to the
// word, containing placeholder braces or characters that need JSON escaping)
// is treated as a plain word.
func parseWordEntry(entry string) (word, alias string) {
	entry = strings.TrimSpace(entry)
	w, a, ok := strings.Cut(entry, "=>")
	if !ok {
		return entry, ""
	}
	w, a = strings.TrimSpace(w), strings.TrimSpace(a)
	if len(w) < 2 || len(a) < 2 || a == w {
		return entry, ""
	}
	if strings.Contains(a, "{{") || strings.Contains(a, "}}") || strings.ContainsAny(a, "\"\\\r\n\t") {
		return entry, ""
	}
	return w, a
}

type wordAliasEntry struct {
	word  string
	alias string
}

type wordAliasTable struct {
	anyCase     bool
	exact       map[string]string
	lower       map[string]wordAliasEntry
	activeAlias map[string]string // alias -> first word claiming it
}

func buildWordAliases(o Options) *wordAliasTable {
	var t *wordAliasTable
	for _, raw := range o.Words {
		w, a := parseWordEntry(raw)
		if a == "" {
			continue
		}
		if t == nil {
			t = &wordAliasTable{
				anyCase:     o.WordsAnyCase,
				exact:       map[string]string{},
				activeAlias: map[string]string{},
			}
			if o.WordsAnyCase {
				t.lower = map[string]wordAliasEntry{}
			}
		}
		// One stand-in can only map back to one word: if a second distinct word
		// asks for an alias already claimed by another word in this config,
		// ignore the colliding alias so it falls back to a unique placeholder.
		if owner, taken := t.activeAlias[a]; taken && owner != w {
			continue
		}
		if _, exists := t.exact[w]; !exists {
			t.exact[w] = a
			t.activeAlias[a] = w
		}
		if o.WordsAnyCase {
			lw := strings.ToLower(w)
			if _, exists := t.lower[lw]; !exists {
				t.lower[lw] = wordAliasEntry{word: w, alias: a}
			}
		}
	}
	return t
}

func (t *wordAliasTable) lookup(v string) (string, bool) {
	if t == nil {
		return "", false
	}
	if a, ok := t.exact[v]; ok {
		return a, true
	}
	if !t.anyCase {
		return "", false
	}
	e, ok := t.lower[strings.ToLower(v)]
	if !ok {
		return "", false
	}
	a := adaptAliasCase(v, e.alias)
	if a == "" || a == v {
		return "", false
	}
	if owner, taken := t.activeAlias[a]; taken && owner != v {
		return "", false
	}
	return a, true
}

func (t *wordAliasTable) ownsAlias(alias, word string) bool {
	if t == nil {
		return false
	}
	if owner, ok := t.activeAlias[alias]; ok && owner == word {
		return true
	}
	if !t.anyCase {
		return false
	}
	if a, ok := t.lookup(word); ok && a == alias {
		return true
	}
	return false
}

// adaptAliasCase adapts alias's ASCII casing to match a WordsAnyCase hit v
// (ALL UPPER -> ALL UPPER, Titlecase -> Titlecase, all lower -> lower).
func adaptAliasCase(v, alias string) string {
	hasLetter, allUpper, allLower := false, true, true
	firstUpper, restLower := false, true
	for _, r := range v {
		if !unicode.IsLetter(r) {
			continue
		}
		if !hasLetter {
			firstUpper = unicode.IsUpper(r)
			hasLetter = true
		} else if !unicode.IsLower(r) {
			restLower = false
		}
		if !unicode.IsUpper(r) {
			allUpper = false
		}
		if !unicode.IsLower(r) {
			allLower = false
		}
	}
	if !hasLetter {
		return alias
	}
	switch {
	case allUpper:
		return strings.ToUpper(alias)
	case allLower:
		return strings.ToLower(alias)
	case firstUpper && restLower:
		rs := []rune(strings.ToLower(alias))
		for i, r := range rs {
			if unicode.IsLetter(r) {
				rs[i] = unicode.ToUpper(r)
				break
			}
		}
		return string(rs)
	default:
		return alias
	}
}

// wordStandIn registers alias as the stand-in for a TERM word v so Restore and
// the streaming Writer put v back wherever the vendor writes alias. Returns ""
// if alias collides with an active value of another kind or another word.
func wordStandIn(v, alias string, wa *wordAliasTable) string {
	if alias == "" || alias == v {
		return ""
	}
	mu.Lock()
	defer mu.Unlock()
	have, taken := values[alias]
	if taken && have != v {
		// Allow updating a stale TERM alias after the user edited settings,
		// as long as the previous word is no longer mapped to this alias.
		if shapes[alias] != "TERM" || wa.ownsAlias(alias, have) {
			return ""
		}
		vc := strings.Clone(v)
		values[alias] = vc
		kinds["TERM"] = true
		shapes[alias] = "TERM"
		touch(alias)
		return alias
	}
	if !taken {
		makeRoom()
		vc := strings.Clone(v)
		values[alias] = vc
		kinds["TERM"] = true
		shapes[alias] = "TERM"
	}
	touch(alias)
	return alias
}

// withWordStandIns wraps put so TERM words with an explicit "word => alias"
// entry go to the vendor as their alias instead of a {{TERM_…}} placeholder.
func withWordStandIns(o Options, put func(kind, v string) string) func(kind, v string) string {
	wa := buildWordAliases(o)
	if wa == nil {
		return put
	}
	return func(kind, v string) string {
		if kind == "TERM" {
			if alias, ok := wa.lookup(v); ok {
				if f := wordStandIn(v, alias, wa); f != "" {
					return f
				}
			}
		}
		return put(kind, v)
	}
}
