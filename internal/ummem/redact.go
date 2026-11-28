package ummem

import "regexp"

// redactRule replaces secret-looking spans before anything is stored, so the
// raw secret never reaches traces, units, FTS or embeddings.
type redactRule struct {
	re   *regexp.Regexp
	repl string
}

var redactRules = []redactRule{
	{regexp.MustCompile(`(?s)-----BEGIN [A-Z ]*PRIVATE KEY-----.*?-----END [A-Z ]*PRIVATE KEY-----`), `[REDACTED:privatekey]`},
	{regexp.MustCompile(`(?i)(bearer\s+)[A-Za-z0-9._~+/=-]{8,}`), `${1}[REDACTED:bearer]`},
	{regexp.MustCompile(`\bsk-[A-Za-z0-9_-]{16,}`), `[REDACTED:apikey]`},
	{regexp.MustCompile(`\bgh[pousr]_[A-Za-z0-9]{20,}`), `[REDACTED:apikey]`},
	{regexp.MustCompile(`\bxox[baprs]-[A-Za-z0-9-]{10,}`), `[REDACTED:apikey]`},
	{regexp.MustCompile(`\bAKIA[0-9A-Z]{16}\b`), `[REDACTED:apikey]`},
	{regexp.MustCompile(`(?i)(["']?(?:password|passwd|pwd|secret|token|api[_-]?key|apikey)["']?\s*[:=]\s*["']?)([^\s"',;]+)`), `${1}[REDACTED:credential]`},
}

// redact returns text with secrets replaced, and whether anything changed.
func redact(text string) (string, bool) {
	out := text
	for _, r := range redactRules {
		out = r.re.ReplaceAllString(out, r.repl)
	}
	return out, out != text
}
