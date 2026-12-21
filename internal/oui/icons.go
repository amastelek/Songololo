package oui

import (
	"regexp"
	"strings"
	"sync"
)

// IconCode returns NeDi's vendor icon name (img/oui/<code>.png) for an organisation,
// or "" when NeDi has none. org is the registry name ("Ubiquiti Inc"); the short
// vendor name is tried too.
func IconCode(org, vendor string) string {
	iconOnce.Do(compileIcons)
	for _, s := range []string{org, vendor} {
		if s == "" {
			continue
		}
		for _, x := range iconSkip {
			if x.MatchString(s) {
				return ""
			}
		}
		for _, r := range iconCompiled {
			if r.re.MatchString(s) {
				return r.code
			}
		}
	}
	return ""
}

// Makers whose names trip a broader NeDi rule ("Hangzhou Hikvision" is not HP).
var iconSkip = []*regexp.Regexp{regexp.MustCompile(`(?i)hikvision|dahua|uniview`)}

var (
	iconOnce     sync.Once
	iconCompiled []struct {
		re   *regexp.Regexp
		code string
	}
)

// compileIcons turns NeDi's substring rules into word-start matches, so short names
// like NEC or ZTE don't match inside other words ("Connection", "Aztec").
func compileIcons() {
	for _, r := range iconRules {
		var rx string
		if r.kind == "s" {
			rx = `(?i)(^|[^\pL\pN])` + regexp.QuoteMeta(strings.TrimSpace(r.pat))
		} else {
			flags := "(?i)"
			if r.pat == `^RIM$|Research In Motion` {
				flags = "" // case-sensitive in NeDi
			}
			rx = flags + `(^|[^\pL\pN])(?:` + r.pat + `)`
		}
		re, err := regexp.Compile(rx)
		if err != nil {
			continue
		}
		iconCompiled = append(iconCompiled, struct {
			re   *regexp.Regexp
			code string
		}{re, r.code})
	}
}
