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
		for _, r := range ownIcons {
			if r.re.MatchString(s) {
				return r.code
			}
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

// IconFor is IconCode with the MAC address: a few prefixes have their own icon, for
// makers whose registry name doesn't say who they are now (Apex, Inc. is Vertiv's).
func IconFor(mac, org, vendor string) string {
	k := strings.ToLower(strings.NewReplacer(":", "", "-", "", ".", "").Replace(mac))
	if len(k) >= 6 {
		if code, ok := prefixIcons[k[:6]]; ok {
			return code
		}
	}
	if len(k) >= 6 && cameraPrefixes[strings.ToUpper(k[:6])] != "" {
		return "" // the registry has the name of the company that bought the maker
	}
	return IconCode(org, vendor)
}

// Songololo's own icons (vendoricons/oui), by OUI prefix.
var prefixIcons = map[string]string{
	"a41437": "hikvision",
	"c056e3": "hikvision",
	"08eded": "dahua",
	"bc325f": "dahua",
	"00112d": "ipulse",
	"000299": "vertiv", // Apex, Inc.: Avocent, now Vertiv
	"008067": "apc",    // Square D: Schneider Electric, like APC
	"000bdc": "akcp",   // AKCP sensorProbe and SecurityProbe
}

// Songololo's own icons by maker name, checked before NeDi's rules and their skips.
var ownIcons = []struct {
	re   *regexp.Regexp
	code string
}{
	{regexp.MustCompile(`(?i)\bhikvision\b`), "hikvision"},
	{regexp.MustCompile(`(?i)\bdahua\b`), "dahua"},
	{regexp.MustCompile(`(?i)\bipulse\b`), "ipulse"},
	{regexp.MustCompile(`(?i)\bvertiv\b`), "vertiv"},
	{regexp.MustCompile(`(?i)\bakcp\b`), "akcp"},
}

// Makers whose names trip a broader NeDi rule ("Hangzhou Hikvision" is not HP).
var iconSkip = []*regexp.Regexp{regexp.MustCompile(`(?i)hikvision|dahua|uniview|milesight|samsung techwin`)}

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
