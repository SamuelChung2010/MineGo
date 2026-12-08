package netx

import (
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

func TestUserAgent(t *testing.T) {
	var got string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Header.Get("User-Agent")
	}))
	defer srv.Close()
	c, err := NewClient(Config{ProxyMode: ProxyNone}, nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := c.Get(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if got != DefaultUserAgent {
		t.Errorf("User-Agent %q, want %q", got, DefaultUserAgent)
	}
}

func TestOfficialMirror(t *testing.T) {
	u := "https://libraries.minecraft.net/a/b.jar"
	if got := Official.Candidates(u); len(got) != 1 || got[0] != u {
		t.Errorf("Official.Candidates = %v", got)
	}
}
