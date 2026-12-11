package netx

import (
	"cmp"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
)

// proxyOf returns the proxy the client's transport picks for u.
func proxyOf(t *testing.T, c *http.Client, u string) *url.URL {
	t.Helper()
	tr := c.Transport.(userAgent).next.(*http.Transport)
	if tr.Proxy == nil {
		return nil
	}
	req, _ := http.NewRequest("GET", u, nil)
	p, err := tr.Proxy(req)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestProxyModes(t *testing.T) {
	injected, _ := url.Parse("http://127.0.0.1:7897")
	system := func(*http.Request) (*url.URL, error) { return injected, nil }

	c, err := NewClient(Config{}, system)
	if err != nil {
		t.Fatal(err)
	}
	if p := proxyOf(t, c, "https://piston-meta.mojang.com/"); p == nil || p.String() != injected.String() {
		t.Errorf("system mode used %v, want the injected %v", p, injected)
	}

	c, _ = NewClient(Config{ProxyMode: ProxyNone}, system)
	if p := proxyOf(t, c, "https://piston-meta.mojang.com/"); p != nil {
		t.Errorf("none mode used proxy %v", p)
	}

	c, err = NewClient(Config{ProxyMode: ProxyManual, ProxyURL: "socks5://127.0.0.1:1080"}, system)
	if err != nil {
		t.Fatal(err)
	}
	if p := proxyOf(t, c, "https://piston-meta.mojang.com/"); p == nil || p.Scheme != "socks5" {
		t.Errorf("manual mode used %v", p)
	}

	for _, bad := range []Config{
		{ProxyMode: ProxyManual},
		{ProxyMode: ProxyManual, ProxyURL: "ftp://x"},
		{ProxyMode: "weird"},
	} {
		if _, err := NewClient(bad, nil); err == nil {
			t.Errorf("NewClient(%+v) returned no error", bad)
		}
	}
}

// The User-Agent is the one registered with MCIM (ADR 0009), unless the
// settings name another.
func TestUserAgent(t *testing.T) {
	for version, want := range map[string]string{"0.1.0-alpha.1": "MineGo/0.1.0-alpha.1", "": "MineGo/0.0.0-dev"} {
		if got := UserAgent(version); got != want {
			t.Errorf("UserAgent(%q) = %q, want %q", version, got, want)
		}
	}
	for _, setting := range []string{"", "Custom/1.0"} {
		var got string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			got = r.Header.Get("User-Agent")
		}))
		c, err := NewClient(Config{ProxyMode: ProxyNone, UserAgent: setting}, nil)
		if err != nil {
			t.Fatal(err)
		}
		resp, err := c.Get(srv.URL)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		srv.Close() // waits for the handler
		if want := cmp.Or(setting, "MineGo/0.0.0-dev"); got != want {
			t.Errorf("with UserAgent %q in the settings, sent %q, want %q", setting, got, want)
		}
	}
}

func TestOfficialMirror(t *testing.T) {
	u := "https://libraries.minecraft.net/a/b.jar"
	if got := Official.Candidates(u); len(got) != 1 || got[0] != u {
		t.Errorf("Official.Candidates = %v", got)
	}
}
