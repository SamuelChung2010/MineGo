package netx

import (
	"net/url"
	"strings"
)

// DefaultBMCLAPIBase is the official BMCLAPI v2 mirror root URL.
const DefaultBMCLAPIBase = "https://bmclapi2.bangbang93.com"

// BMCLAPI is a Mirror that rewrites Mojang and common modloader URLs to
// BMCLAPI (bmclapi2.bangbang93.com) and falls back to the official URL.
var BMCLAPI Mirror = NewBMCLAPI(DefaultBMCLAPIBase)

type bmclapiRule struct {
	host         string
	stripPrefix  string
	targetPrefix string
}

// bmclapiRules maps official hosts (and optional path prefixes) to BMCLAPI
// path prefixes, following bmclapidoc.bangbang93.com (checked 2026-12-10).
// Read-only package data; never mutated.
var bmclapiRules = [...]bmclapiRule{
	// Mojang game manifests, version JSONs, client jars and Java runtimes.
	{host: "launchermeta.mojang.com"},
	{host: "launcher.mojang.com"},
	{host: "piston-meta.mojang.com"},
	{host: "piston-data.mojang.com"},
	// Mojang assets and libraries.
	{host: "resources.download.minecraft.net", targetPrefix: "/assets"},
	{host: "libraries.minecraft.net", targetPrefix: "/maven"},
	// Modloaders (Fabric, Forge, NeoForge, Quilt).
	{host: "meta.fabricmc.net", targetPrefix: "/fabric-meta"},
	{host: "maven.fabricmc.net", targetPrefix: "/maven"},
	{host: "files.minecraftforge.net", stripPrefix: "/maven", targetPrefix: "/maven"},
	{host: "maven.minecraftforge.net", targetPrefix: "/maven"},
	{host: "maven.neoforged.net", stripPrefix: "/releases", targetPrefix: "/maven"},
	{host: "meta.quiltmc.org", targetPrefix: "/quilt-meta"},
	{host: "maven.quiltmc.org", stripPrefix: "/repository/release", targetPrefix: "/maven"},
}

type bmclapiMirror struct {
	scheme   string
	host     string
	basePath string
}

// NewBMCLAPI returns a Mirror that rewrites supported official URLs onto base,
// with the official URL always appended last as fallback. If base is empty or
// is not a valid http/https URL with a host, NewBMCLAPI returns Official.
func NewBMCLAPI(base string) Mirror {
	u, err := url.Parse(strings.TrimSpace(base))
	if err != nil || u.Host == "" {
		return Official
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return Official
	}
	return bmclapiMirror{
		scheme:   scheme,
		host:     u.Host,
		basePath: strings.TrimRight(u.EscapedPath(), "/"),
	}
}

func (m bmclapiMirror) Candidates(official string) []string {
	u, err := url.Parse(official)
	if err != nil || u.Host == "" {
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
	rawPath := u.EscapedPath()

	for _, rule := range bmclapiRules {
		if rule.host != host {
			continue
		}
		var rest string
		if rule.stripPrefix != "" {
			if rawPath != rule.stripPrefix && !strings.HasPrefix(rawPath, rule.stripPrefix+"/") {
				continue
			}
			rest = strings.TrimPrefix(rawPath, rule.stripPrefix)
		} else {
			rest = rawPath
		}
		newPath := m.basePath + rule.targetPrefix + rest
		if newPath != "" && !strings.HasPrefix(newPath, "/") {
			newPath = "/" + newPath
		}

		var b strings.Builder
		b.WriteString(m.scheme)
		b.WriteString("://")
		b.WriteString(m.host)
		b.WriteString(newPath)
		if u.RawQuery != "" || u.ForceQuery {
			b.WriteByte('?')
			b.WriteString(u.RawQuery)
		}
		if u.Fragment != "" {
			b.WriteByte('#')
			b.WriteString(u.EscapedFragment())
		}
		rewritten := b.String()
		if rewritten == official {
			return []string{official}
		}
		return []string{rewritten, official}
	}
	return []string{official}
}
