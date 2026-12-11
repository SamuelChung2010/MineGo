// Package netx builds the HTTP clients Core uses and routes URLs to mirrors.
//
// There is no package-level client anywhere in Core: every component that
// talks to the network receives an *http.Client (reuse checklist C1). This
// fixes the evaluated library's global client that ignored proxies (T09).
//
// Core never imports the UI framework. The app injects the system proxy
// resolver (github.com/egoist/mygo/netproxy, through internal/mygoadapter)
// as a ProxyFunc; without one, Core falls back to the environment
// (HTTP_PROXY, HTTPS_PROXY, NO_PROXY).
//
// Owner: shared contract for Config/ProxyFunc/Mirror. Mirror tables
// (BMCLAPI, ...) belong to the task "mirrors and download sources".
package netx

import (
	"cmp"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"time"
)

// ProxyMode chooses how requests find their proxy.
type ProxyMode string

// Proxy modes.
const (
	// ProxySystem follows the system's settings through the injected
	// ProxyFunc, or the environment when none is injected. The default.
	ProxySystem ProxyMode = "system"
	// ProxyNone connects directly.
	ProxyNone ProxyMode = "none"
	// ProxyManual uses Config.ProxyURL for every request.
	ProxyManual ProxyMode = "manual"
)

// ProxyFunc returns the proxy for a request, or nil to connect directly, as
// http.Transport.Proxy does.
type ProxyFunc func(*http.Request) (*url.URL, error)

// Config is the network part of MineGo's settings.
type Config struct {
	UserAgent string    `json:"userAgent,omitempty"`
	ProxyMode ProxyMode `json:"proxyMode,omitempty"`
	// ProxyURL is used with ProxyManual: http://, https:// or socks5://.
	ProxyURL string `json:"proxyUrl,omitempty"`
	// DialTimeout bounds connecting and the TLS handshake. Zero means 15s.
	DialTimeout time.Duration `json:"dialTimeout,omitempty"`
	// ResponseHeaderTimeout bounds waiting for response headers. Zero means
	// 30s. Stalled bodies are the download engine's job (stall detection),
	// not the client's: a whole-request timeout would kill large downloads.
	ResponseHeaderTimeout time.Duration `json:"responseHeaderTimeout,omitempty"`
}

// UserAgent returns the User-Agent that identifies MineGo to servers unless
// the settings name another: "MineGo/<version>", the name and form
// registered with MCIM (ADR 0009). version is the app's version
// (core.Deps.LauncherVersion); empty means a development build, "0.0.0-dev".
func UserAgent(version string) string {
	return "MineGo/" + cmp.Or(version, "0.0.0-dev")
}

// NewClient returns a client configured by cfg. system resolves the system
// proxy for ProxySystem and may be nil. The client sends cfg.UserAgent, or
// UserAgent("") when it is empty (Core fills in the app's version first),
// on requests that set none.
func NewClient(cfg Config, system ProxyFunc) (*http.Client, error) {
	proxy, err := proxyFor(cfg, system)
	if err != nil {
		return nil, err
	}
	dial := cfg.DialTimeout
	if dial == 0 {
		dial = 15 * time.Second
	}
	header := cfg.ResponseHeaderTimeout
	if header == 0 {
		header = 30 * time.Second
	}
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.Proxy = proxy
	t.DialContext = (&net.Dialer{Timeout: dial, KeepAlive: 30 * time.Second}).DialContext
	t.TLSHandshakeTimeout = dial
	t.ResponseHeaderTimeout = header
	t.MaxIdleConnsPerHost = 16
	ua := cfg.UserAgent
	if ua == "" {
		ua = UserAgent("")
	}
	return &http.Client{Transport: userAgent{ua: ua, next: t}}, nil
}

func proxyFor(cfg Config, system ProxyFunc) (ProxyFunc, error) {
	switch cfg.ProxyMode {
	case "", ProxySystem:
		if system != nil {
			return system, nil
		}
		return http.ProxyFromEnvironment, nil
	case ProxyNone:
		return nil, nil
	case ProxyManual:
		if cfg.ProxyURL == "" {
			return nil, errors.New("netx: manual proxy without a proxy URL")
		}
		u, err := url.Parse(cfg.ProxyURL)
		if err != nil {
			return nil, fmt.Errorf("netx: proxy URL: %w", err)
		}
		switch u.Scheme {
		case "http", "https", "socks5", "socks5h":
		default:
			return nil, fmt.Errorf("netx: unsupported proxy scheme %q", u.Scheme)
		}
		return http.ProxyURL(u), nil
	}
	return nil, fmt.Errorf("netx: unknown proxy mode %q", cfg.ProxyMode)
}

// userAgent sets the User-Agent header of requests that have none.
type userAgent struct {
	ua   string
	next http.RoundTripper
}

func (u userAgent) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.Header.Get("User-Agent") == "" {
		r = r.Clone(r.Context())
		r.Header.Set("User-Agent", u.ua)
	}
	return u.next.RoundTrip(r)
}

// Mirror turns an official URL into the URLs to try, in order. The official
// URL is normally the last candidate, so a mirror failure falls back to it.
type Mirror interface {
	Candidates(official string) []string
}

// Official is the Mirror that only uses official URLs.
var Official Mirror = official{}

type official struct{}

func (official) Candidates(u string) []string { return []string{u} }
