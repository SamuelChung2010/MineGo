package netx

import (
	"net/url"
	"strings"
)

// DefaultMCIMBase is the root of MCIM (mod.mcimirror.top), the mirror of
// Modrinth's and CurseForge's APIs and file CDNs.
const DefaultMCIMBase = "https://mod.mcimirror.top"

// MCIM is the Mirror for community content files (mods, resource packs,
// shaders, data packs) and project icons on Modrinth's and CurseForge's CDNs,
// following MCIM's integration guide (www.mcimirror.top/guide, checked
// 2026-12-11):
//
//   - cdn.modrinth.com/<path> → mod.mcimirror.top/<path>
//   - edge.forgecdn.net/<path> → mod.mcimirror.top/<path>
//   - mediafilez.forgecdn.net is never rewritten (the guide says not to).
//
// The guide advises trying the official source first and the mirror only when
// it fails, so unlike BMCLAPI the official URL comes first and the mirror
// second. MCIM answers file requests with a 302 to its file mirror; the HTTP
// client follows it.
var MCIM Mirror = NewMCIM(DefaultMCIMBase)

// mcimFileHosts are the CDN hosts MCIM mirrors at its root. Read-only package
// data; never mutated.
var mcimFileHosts = [...]string{"cdn.modrinth.com", "edge.forgecdn.net"}

type mcimMirror struct {
	scheme   string
	host     string
	basePath string
}

// NewMCIM returns the MCIM file Mirror rooted at base. If base is not a valid
// http/https URL with a host, NewMCIM returns Official.
func NewMCIM(base string) Mirror {
	u, err := url.Parse(strings.TrimSpace(base))
	if err != nil || u.Host == "" {
		return Official
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return Official
	}
	return mcimMirror{scheme: scheme, host: u.Host, basePath: strings.TrimRight(u.EscapedPath(), "/")}
}

func (m mcimMirror) Candidates(official string) []string {
	u, err := url.Parse(official)
	if err != nil || u.Host == "" || u.User != nil {
		return []string{official}
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return []string{official}
	}
	if port := u.Port(); port != "" && !((scheme == "http" && port == "80") || (scheme == "https" && port == "443")) {
		return []string{official}
	}
	host := strings.ToLower(u.Hostname())
	mirrored := false
	for _, h := range mcimFileHosts {
		if h == host {
			mirrored = true
			break
		}
	}
	if !mirrored {
		return []string{official}
	}
	var b strings.Builder
	b.WriteString(m.scheme)
	b.WriteString("://")
	b.WriteString(m.host)
	b.WriteString(m.basePath)
	path := u.EscapedPath()
	if !strings.HasPrefix(path, "/") {
		b.WriteByte('/')
	}
	b.WriteString(path)
	if u.RawQuery != "" || u.ForceQuery {
		b.WriteByte('?')
		b.WriteString(u.RawQuery)
	}
	rewritten := b.String()
	if rewritten == official {
		return []string{official}
	}
	return []string{official, rewritten}
}
