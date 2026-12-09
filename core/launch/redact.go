package launch

import (
	"cmp"
	"regexp"
	"slices"
	"strings"
)

// Redacted replaces access tokens, refresh tokens and passwords in logs,
// events and recorded launch commands.
const Redacted = "***"

var (
	// sensitiveFlagNames are CLI flags whose values must never appear in logs
	// or recorded commands (matched case-insensitively without leading dashes).
	sensitiveFlagNames = []string{
		"accesstoken",
		"access_token",
		"access-token",
		"refreshtoken",
		"refresh_token",
		"refresh-token",
		"authtoken",
		"auth_token",
		"auth-token",
		"clientsecret",
		"client_secret",
		"client-secret",
		"password",
	}

	// reFlagSpace matches "--accessToken <val>" (with optional quotes).
	reFlagSpace = regexp.MustCompile(`(?i)((?:^|[\s"'(\[{,;])-{1,2}(?:access[-_]?token|refresh[-_]?token|auth[-_]?token|client[-_]?secret|password)\s+)("(?:[^"\\]|\\.)*"|'(?:[^'\\]|\\.)*'|\S+)`)

	// reFlagEq matches "--accessToken=<val>" and "-D...accessToken=<val>".
	reFlagEq = regexp.MustCompile(`(?i)((?:^|[\s"'(\[{,;])(?:--?|-D[^\s=]*)(?:access[-_]?token|refresh[-_]?token|auth[-_]?token|client[-_]?secret|password)=)("(?:[^"\\]|\\.)*"|'(?:[^'\\]|\\.)*'|[^\s&,;}\])"']+)`)

	// reJSONKV matches JSON-formatted token fields such as "access_token": "...".
	reJSONKV = regexp.MustCompile(`(?i)("(?:access[-_]?token|refresh[-_]?token|auth[-_]?token|client[-_]?secret|password)"\s*:\s*")((?:[^"\\]|\\.)*)(")`)

	// reKV matches unquoted key=value or key: value forms in log output.
	reKV = regexp.MustCompile(`(?i)(\b(?:access[-_]?token|refresh[-_]?token|auth[-_]?token|client[-_]?secret|password)\s*[=:]\s*)("(?:[^"\\]|\\.)*"|'(?:[^'\\]|\\.)*'|[^\s&,;}\])"']+)`)

	// reBearer matches Authorization-style "Bearer <token>" strings.
	reBearer = regexp.MustCompile(`(?i)(\bBearer\s+)([A-Za-z0-9._~+/=-]{8,})`)

	// reJWT matches standalone JSON Web Tokens (used by Mojang MSA tokens).
	reJWT = regexp.MustCompile(`\beyJ[A-Za-z0-9_-]{10,}\.eyJ[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}\b`)

	// reMSRefresh matches Microsoft OAuth refresh tokens.
	reMSRefresh = regexp.MustCompile(`\bM\.C\d{3}_[A-Za-z0-9!*$_.-]{20,}`)

	// reOversizedHeader matches a sensitive flag/key whose value continues to
	// the end of a long non-whitespace buffer without a closing delimiter.
	reOversizedHeader = regexp.MustCompile(`(?i)^(.*?(?:(?:--?|-D[^\s=]*)?(?:access[-_]?token|refresh[-_]?token|auth[-_]?token|client[-_]?secret|password)(?:["']?\s*[=:]\s*["']?|\s+["']?)|\bBearer\s+))([^\s&,;}\])"']+)$`)
)

// Redact replaces access tokens, refresh tokens, passwords and any non-empty
// explicit secrets in text with Redacted ("***"). Use it before logging or
// publishing launch commands and game output (AGENTS.md §7).
func Redact(text string, secrets ...string) string {
	if text == "" {
		return ""
	}
	if len(secrets) > 0 {
		if r := buildSecretReplacer(secrets); r != nil {
			text = r.Replace(text)
		}
	}
	return redactPatterns(text)
}

// RedactArgs returns a copy of args with sensitive flag values (including
// --accessToken) and embedded secrets replaced by Redacted ("***"). The input
// slice is not modified.
func RedactArgs(args []string) []string {
	if len(args) == 0 {
		return nil
	}
	out := make([]string, len(args))
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if isSensitiveFlag(arg) {
			out[i] = arg
			if i+1 < len(args) {
				out[i+1] = Redacted
				i++
			}
			continue
		}
		if prefix, _, ok := splitSensitiveFlagEq(arg); ok {
			out[i] = prefix + Redacted
			continue
		}
		out[i] = redactPatterns(arg)
	}
	return out
}

// RedactCommand formats cmd as a single command-line string safe for logging,
// with sensitive flag values and tokens replaced by Redacted ("***").
func RedactCommand(cmd *Command) string {
	if cmd == nil {
		return ""
	}
	parts := make([]string, 0, 1+len(cmd.Args))
	if cmd.Path != "" {
		parts = append(parts, quoteCommandArg(cmd.Path))
	}
	for _, a := range RedactArgs(cmd.Args) {
		parts = append(parts, quoteCommandArg(a))
	}
	return strings.Join(parts, " ")
}

// lineRedactor applies precompiled per-process secret replacement and pattern
// redaction without per-line replacer allocations.
type lineRedactor struct {
	replacer     *strings.Replacer
	maxSecretLen int
}

func newLineRedactor(secrets []string) lineRedactor {
	maxLen := 0
	for _, s := range secrets {
		if s != "" && s != Redacted && len(s) > maxLen {
			maxLen = len(s)
		}
	}
	return lineRedactor{
		replacer:     buildSecretReplacer(secrets),
		maxSecretLen: maxLen,
	}
}

func (r lineRedactor) redact(line string) string {
	if line == "" {
		return ""
	}
	if r.replacer != nil {
		line = r.replacer.Replace(line)
	}
	return redactPatterns(line)
}

// splitSafeRedactionCut finds a delimiter boundary in [minCut, maxCut] that
// does not split inside or immediately after a sensitive flag/key, so the
// prefix can be redacted and emitted without losing context for the next chunk.
func splitSafeRedactionCut(s string, minCut, maxCut int) (int, bool) {
	if maxCut > len(s) {
		maxCut = len(s)
	}
	if minCut < 1 {
		minCut = 1
	}
	for i := maxCut - 1; i >= minCut; i-- {
		switch s[i] {
		case ' ', '\t', ',', ';', '&':
			if !endsWithSensitivePrefix(s[:i]) {
				return i + 1, true
			}
		}
	}
	return 0, false
}

// endsWithSensitivePrefix reports whether s ends with a flag, JSON key, or
// keyword (such as --accessToken, "access_token":, or Bearer) whose secret
// value immediately follows.
func endsWithSensitivePrefix(s string) bool {
	trimmed := strings.TrimRight(s, " \t=:\"'")
	if trimmed == "" {
		return false
	}
	start := strings.LastIndexAny(trimmed, " \t,;{}[]()\"'")
	word := trimmed[start+1:]
	return hasSensitiveCue(word)
}

// findOversizedSensitiveValue detects when a long buffer without a safe
// delimiter ends inside a sensitive token value (e.g. --accessToken=<huge>),
// returning the redacted header prefix so the caller can drop the remaining
// token bytes until the next delimiter.
func findOversizedSensitiveValue(s string) (string, bool) {
	if !hasSensitiveCue(s) {
		return "", false
	}
	sub := reOversizedHeader.FindStringSubmatch(s)
	if sub == nil {
		return "", false
	}
	return sub[1], true
}

func isTokenDelimiter(b byte) bool {
	switch b {
	case ' ', '\t', ',', ';', '&', '}', ']', ')', '"', '\'', '\r', '\n':
		return true
	}
	return false
}

// extractSecrets pulls real token values from cmd.Args so the runner can redact
// bare occurrences even when the game prints a token without its flag name.
// Offline placeholders such as "0", "null" and "${...}" are ignored so they do
// not corrupt ordinary game logs (timestamps, coordinates, exit codes).
func extractSecrets(cmd *Command) []string {
	if cmd == nil || len(cmd.Args) == 0 {
		return nil
	}
	var secrets []string
	for i := 0; i < len(cmd.Args); i++ {
		arg := cmd.Args[i]
		if isSensitiveFlag(arg) {
			if i+1 < len(cmd.Args) {
				if val := cmd.Args[i+1]; !isPlaceholderSecret(val) {
					secrets = append(secrets, val)
				}
				i++
			}
			continue
		}
		if _, val, ok := splitSensitiveFlagEq(arg); ok {
			if !isPlaceholderSecret(val) {
				secrets = append(secrets, val)
			}
		}
	}
	return secrets
}

func isPlaceholderSecret(v string) bool {
	s := strings.TrimSpace(v)
	if s == "" || s == Redacted {
		return true
	}
	switch strings.ToLower(s) {
	case "0", "null", "none", "false", "true":
		return true
	}
	return strings.HasPrefix(s, "${") && strings.HasSuffix(s, "}")
}

func buildSecretReplacer(secrets []string) *strings.Replacer {
	clean := make([]string, 0, len(secrets))
	for _, s := range secrets {
		if s != "" && s != Redacted {
			clean = append(clean, s)
		}
	}
	if len(clean) == 0 {
		return nil
	}
	// Sort longest-first so shorter secrets do not partially match longer ones.
	slices.SortFunc(clean, func(a, b string) int {
		if c := cmp.Compare(len(b), len(a)); c != 0 {
			return c
		}
		return cmp.Compare(a, b)
	})
	clean = slices.Compact(clean)
	pairs := make([]string, 0, len(clean)*2)
	for _, s := range clean {
		pairs = append(pairs, s, Redacted)
	}
	return strings.NewReplacer(pairs...)
}

func redactPatterns(text string) string {
	if !hasSensitiveCue(text) {
		return text
	}
	text = reFlagSpace.ReplaceAllStringFunc(text, func(m string) string {
		sub := reFlagSpace.FindStringSubmatch(m)
		return sub[1] + replacePreservingQuotes(sub[2])
	})
	text = reFlagEq.ReplaceAllStringFunc(text, func(m string) string {
		sub := reFlagEq.FindStringSubmatch(m)
		return sub[1] + replacePreservingQuotes(sub[2])
	})
	text = reJSONKV.ReplaceAllString(text, "${1}"+Redacted+"${3}")
	text = reKV.ReplaceAllStringFunc(text, func(m string) string {
		sub := reKV.FindStringSubmatch(m)
		return sub[1] + replacePreservingQuotes(sub[2])
	})
	text = reBearer.ReplaceAllString(text, "${1}"+Redacted)
	text = reJWT.ReplaceAllString(text, Redacted)
	text = reMSRefresh.ReplaceAllString(text, Redacted)
	return text
}

func replacePreservingQuotes(val string) string {
	if len(val) >= 2 && ((val[0] == '"' && val[len(val)-1] == '"') || (val[0] == '\'' && val[len(val)-1] == '\'')) {
		return val[:1] + Redacted + val[len(val)-1:]
	}
	return Redacted
}

// hasSensitiveCue performs a cheap ASCII case-insensitive scan for any cue
// required by the redaction regexes so normal game log lines skip regex work.
func hasSensitiveCue(s string) bool {
	n := len(s)
	for i := 0; i < n; i++ {
		switch lowerASCII(s[i]) {
		case 't':
			if hasASCIIPrefixFold(s[i:], "token") {
				return true
			}
		case 's':
			if hasASCIIPrefixFold(s[i:], "secret") {
				return true
			}
		case 'p':
			if hasASCIIPrefixFold(s[i:], "password") {
				return true
			}
		case 'b':
			if hasASCIIPrefixFold(s[i:], "bearer") {
				return true
			}
		case 'e':
			if hasASCIIPrefixFold(s[i:], "eyj") {
				return true
			}
		case 'm':
			if hasASCIIPrefixFold(s[i:], "m.c") {
				return true
			}
		}
	}
	return false
}

func lowerASCII(b byte) byte {
	if b >= 'A' && b <= 'Z' {
		return b + ('a' - 'A')
	}
	return b
}

// hasASCIIPrefixFold reports whether s starts with lower (which must be ASCII lowercase).
func hasASCIIPrefixFold(s, lower string) bool {
	if len(s) < len(lower) {
		return false
	}
	for i := 0; i < len(lower); i++ {
		if lowerASCII(s[i]) != lower[i] {
			return false
		}
	}
	return true
}

func isSensitiveFlag(arg string) bool {
	var name string
	switch {
	case strings.HasPrefix(arg, "--"):
		name = arg[2:]
	case strings.HasPrefix(arg, "-"):
		name = arg[1:]
	default:
		return false
	}
	return isSensitiveName(name)
}

func splitSensitiveFlagEq(arg string) (prefix, val string, ok bool) {
	eq := strings.IndexByte(arg, '=')
	if eq <= 0 {
		return "", "", false
	}
	key := arg[:eq]
	val = arg[eq+1:]
	switch {
	case strings.HasPrefix(key, "--"):
		if isSensitiveName(key[2:]) {
			return key + "=", val, true
		}
	case strings.HasPrefix(key, "-D"):
		prop := key[2:]
		if dot := strings.LastIndexByte(prop, '.'); dot >= 0 {
			prop = prop[dot+1:]
		}
		if isSensitiveName(prop) {
			return key + "=", val, true
		}
	case strings.HasPrefix(key, "-"):
		if isSensitiveName(key[1:]) {
			return key + "=", val, true
		}
	}
	return "", "", false
}

func isSensitiveName(name string) bool {
	lower := strings.ToLower(name)
	return slices.Contains(sensitiveFlagNames, lower)
}

func quoteCommandArg(a string) string {
	if a == "" {
		return `""`
	}
	if !strings.ContainsAny(a, " \t\r\n\"'") {
		return a
	}
	return `"` + strings.ReplaceAll(a, `"`, `\"`) + `"`
}
