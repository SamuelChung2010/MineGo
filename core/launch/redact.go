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

	// reOversizedQuotedHeader matches a sensitive flag/key followed by an
	// opening quote whose value may span spaces, commas and backslash escapes.
	reOversizedQuotedHeader = regexp.MustCompile(`(?i)((?:--?|-D[^\s=]*)?(?:access[-_]?token|refresh[-_]?token|auth[-_]?token|client[-_]?secret|password)(?:["']?\s*[=:]\s*|\s+))(["'])`)

	// reOversizedHeader matches a sensitive flag/key whose unquoted value
	// continues to the end of a long non-whitespace buffer without a delimiter.
	reOversizedHeader = regexp.MustCompile(`(?i)^(.*?(?:(?:--?|-D[^\s=]*)?(?:access[-_]?token|refresh[-_]?token|auth[-_]?token|client[-_]?secret|password)(?:["']?\s*[=:]\s*|\s+)|\bBearer\s+))([^\s&,;}\])"']+)$`)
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
	return Redact(strings.Join(parts, " "), cmd.accessToken)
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

// tokenRedactState tracks an oversized sensitive token value whose header was
// already emitted as "***", so remaining bytes are suppressed across chunks
// until the value closes (respecting quotes and backslash escapes).
type tokenRedactState struct {
	active  bool
	quote   byte // 0 for unquoted token; '"' or '\'' for quoted value
	escaped bool
}

// consume discards bytes belonging to the active oversized secret value in
// chunk. When the token closes, it clears active and returns the remaining
// suffix of chunk and true.
func (st *tokenRedactState) consume(chunk string) (string, bool) {
	if !st.active {
		return chunk, true
	}
	if st.quote != 0 {
		for i := 0; i < len(chunk); i++ {
			c := chunk[i]
			if st.escaped {
				st.escaped = false
				continue
			}
			if c == '\\' {
				st.escaped = true
				continue
			}
			if c == st.quote {
				st.active = false
				st.quote = 0
				st.escaped = false
				// The closing quote was emitted when entering active state so
				// output quotes stay balanced even on EOF.
				return chunk[i+1:], true
			}
		}
		return "", false
	}
	for i := 0; i < len(chunk); i++ {
		if isTokenDelimiter(chunk[i]) {
			st.active = false
			return chunk[i:], true
		}
	}
	return "", false
}

// splitSafeRedactionCut finds the last delimiter boundary in [minCut, maxCut]
// outside quoted strings (tracking backslash escapes) that does not split
// immediately after a sensitive flag or key. It runs in O(n) time without
// rescanning runs of consecutive whitespace.
func splitSafeRedactionCut(s string, minCut, maxCut int) (int, bool) {
	if maxCut > len(s) {
		maxCut = len(s)
	}
	if minCut < 1 {
		minCut = 1
	}
	var quote byte
	escaped := false
	lastSafe := -1
	wordStart := -1
	prevWordSensitive := false

	finishWord := func(end int) {
		if wordStart >= 0 {
			word := strings.TrimRight(s[wordStart:end], "=:\"'")
			prevWordSensitive = hasSensitiveCue(word)
			wordStart = -1
		}
	}

	for i := 0; i < maxCut; i++ {
		c := s[i]
		if quote != 0 {
			if escaped {
				escaped = false
				continue
			}
			if c == '\\' {
				escaped = true
				continue
			}
			if c == quote {
				quote = 0
				if wordStart >= 0 {
					finishWord(i)
				}
			}
			continue
		}
		if c == '"' {
			quote = '"'
			if wordStart < 0 {
				wordStart = i + 1
			}
			continue
		}
		if c == '\'' && (i == 0 || isQuoteOpenPrev(s[i-1])) {
			quote = '\''
			if wordStart < 0 {
				wordStart = i + 1
			}
			continue
		}
		switch c {
		case ' ', '\t', ',', ';', '&':
			finishWord(i)
			if i >= minCut && !prevWordSensitive {
				lastSafe = i + 1
			}
		case '=', ':':
			if wordStart >= 0 {
				finishWord(i)
			}
		case '{', '}', '[', ']', '(', ')':
			finishWord(i)
			prevWordSensitive = false
		default:
			if wordStart < 0 {
				wordStart = i
			}
		}
	}
	if lastSafe > 0 {
		return lastSafe, true
	}
	return 0, false
}

func isQuoteOpenPrev(b byte) bool {
	switch b {
	case ' ', '\t', '=', ':', ',', ';', '&', '(', '[', '{':
		return true
	}
	return false
}

// findOversizedSensitiveValue detects when a long buffer without a safe
// delimiter ends inside a sensitive token value (quoted with spaces/escapes,
// or unquoted such as --accessToken=<huge>), returning the prefix up to the
// value start and the streaming suppression state.
func findOversizedSensitiveValue(s string) (string, tokenRedactState, bool) {
	if !hasSensitiveCue(s) {
		return "", tokenRedactState{}, false
	}
	for _, m := range reOversizedQuotedHeader.FindAllStringSubmatchIndex(s, -1) {
		q := s[m[4]]
		closed := false
		escaped := false
		for k := m[5]; k < len(s); k++ {
			c := s[k]
			if escaped {
				escaped = false
				continue
			}
			if c == '\\' {
				escaped = true
				continue
			}
			if c == q {
				closed = true
				break
			}
		}
		if !closed {
			return s[:m[5]], tokenRedactState{active: true, quote: q, escaped: escaped}, true
		}
	}
	sub := reOversizedHeader.FindStringSubmatch(s)
	if sub == nil {
		return "", tokenRedactState{}, false
	}
	return sub[1], tokenRedactState{active: true}, true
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
	if !isPlaceholderSecret(cmd.accessToken) {
		secrets = append(secrets, cmd.accessToken)
	}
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
