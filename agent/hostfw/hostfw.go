// Package hostfw looks at the firewall of the agent's host, and lets the performance test
// through it (fork addition). On Linux the agent has no rights to change it, so there the
// installer does; it sets FIREWALL=false when it is told to leave the firewall alone.
package hostfw

import (
	"regexp"
	"strconv"
	"strings"

	"github.com/henrygd/beszel/agent/utils"
)

// RuleName is how the rule for the performance test is called.
const RuleName = "Songololo performance test"

// HandsOff reports whether the firewall is to be left alone.
func HandsOff() bool {
	v, _ := utils.GetEnv("FIREWALL")
	return strings.EqualFold(v, "false") || v == "0"
}

var dport = regexp.MustCompile(`\btcp dport (\{[^}]*\}|\S+)`)

// accepts reports whether a ruleset, as nft lists it, has a rule that lets in a TCP port.
func accepts(ruleset string, port int) bool {
	for line := range strings.Lines(ruleset) {
		line = strings.TrimSpace(line)
		line, _, _ = strings.Cut(line, ` comment "`)
		m := dport.FindStringSubmatchIndex(line)
		if m == nil || !strings.HasSuffix(strings.TrimSpace(line), "accept") {
			continue
		}
		for _, p := range strings.Split(strings.Trim(line[m[2]:m[3]], "{} "), ",") {
			from, to, isRange := strings.Cut(strings.TrimSpace(p), "-")
			a, err := strconv.Atoi(from)
			if err != nil {
				continue
			}
			b := a
			if isRange {
				if b, err = strconv.Atoi(to); err != nil {
					continue
				}
			}
			if a <= port && port <= b {
				return true
			}
		}
	}
	return false
}

// blocks reports whether a ruleset has a chain for incoming traffic that drops or rejects by
// default: by its policy, or with its last rule.
func blocks(ruleset string) bool {
	input, last := false, ""
	for line := range strings.Lines(ruleset) {
		line = strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(line, "chain "):
			input, last = false, ""
		case strings.Contains(line, "hook input") && strings.HasPrefix(line, "type filter"):
			input = true
			if strings.Contains(line, "policy drop") {
				return true
			}
		case line == "}":
			if input && refuses(last) {
				return true
			}
			input = false
		case line != "":
			last = line
		}
	}
	return false
}

var decoration = regexp.MustCompile(`^(counter( packets \d+ bytes \d+)?|log( prefix "[^"]*")?( level \w+)?( flags \w+)?)\s*`)

// refuses is for a rule that drops or rejects without a condition.
func refuses(rule string) bool {
	for {
		short := decoration.ReplaceAllString(rule, "")
		if short == rule {
			break
		}
		rule = short
	}
	return rule == "drop" || strings.HasPrefix(rule, "drop ") || rule == "reject" || strings.HasPrefix(rule, "reject ")
}

// isRule reads a rule as Windows keeps it in the registry:
// v2.31|Action=Allow|Active=TRUE|Dir=In|Protocol=6|LPort=45877|App=C:\...|Name=...|
func isRule(v string, port int, program string) bool {
	have := map[string]string{}
	for _, part := range strings.Split(v, "|") {
		if k, val, ok := strings.Cut(part, "="); ok {
			have[k] = val
		}
	}
	return have["Name"] == RuleName && have["Action"] == "Allow" && have["Active"] == "TRUE" && have["Dir"] == "In" &&
		have["LPort"] == strconv.Itoa(port) && strings.EqualFold(have["App"], program)
}
