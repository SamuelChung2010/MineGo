package account

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"image/png"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func testSkinPNG(t *testing.T, h int) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, 64, h))
	img.SetNRGBA(8, 8, color.NRGBA{R: 255, A: 255})
	img.SetNRGBA(9, 8, color.NRGBA{R: 255, A: 255})
	img.SetNRGBA(41, 8, color.NRGBA{B: 255, A: 128})
	img.SetNRGBA(15, 15, color.NRGBA{G: 255, A: 255})
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestSkinAvatar(t *testing.T) {
	for _, h := range []int{32, 64} {
		img, err := skinAvatar(testSkinPNG(t, h))
		if err != nil {
			t.Fatal(err)
		}
		if img.RGBAAt(15, 15) != (color.RGBA{R: 255, A: 255}) || img.RGBAAt(16, 0) != (color.RGBA{R: 127, B: 128, A: 255}) || img.RGBAAt(127, 127) != (color.RGBA{G: 255, A: 255}) {
			t.Errorf("wrong crop, scaling or overlay at height %d", h)
		}
	}
}

func skinLogin(t *testing.T) (*Manager, memorySecrets, Account) {
	t.Helper()
	m, secrets, _ := loginFixture(t, "", 0, "")
	if err := m.Login(t.Context(), func(DeviceCode) {}); err != nil {
		t.Fatal(err)
	}
	list, err := m.List(t.Context())
	if err != nil || len(list) != 1 {
		t.Fatal("missing test account")
	}
	return m, secrets, list[0]
}

type skinTransport func(*http.Request) (*http.Response, error)

func (f skinTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func serveSkins(t *testing.T, m *Manager, handler http.HandlerFunc) {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	target, _ := url.Parse(srv.URL)
	m.auth.http.Transport = skinTransport(func(r *http.Request) (*http.Response, error) {
		if r.URL.Scheme != "https" {
			t.Error("insecure request")
		}
		return redirectToTest{target}.RoundTrip(r)
	})
}

func TestSkinRefresh(t *testing.T) {
	m, secrets, a := skinLogin(t)
	m.auth.now = func() time.Time { return a.ExpiresAt }
	p, err := m.SkinProfile(t.Context(), a.ID)
	if err != nil || p.URL != "" || len(p.Capes) != 0 || !strings.Contains(secrets[m.key(a.ID)], "rotated-private") {
		t.Fatal("expected renewed session and default appearance", err)
	}
}

func TestSkinRequests(t *testing.T) {
	m, _, a := skinLogin(t)
	ctx := t.Context()
	raw := testSkinPNG(t, 64)
	path := filepath.Join(t.TempDir(), "test.png")
	if err := os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	calls := make(chan string, 8)
	serveSkins(t, m, func(w http.ResponseWriter, r *http.Request) {
		if r.Host != "api.minecraftservices.com" || r.Header.Get("Authorization") != "Bearer game-private" {
			t.Error("incorrect host or authorization")
		}
		call := r.Method + " " + r.URL.Path
		calls <- call
		switch call {
		case "GET /minecraft/profile":
			io.WriteString(w, `{"skins":[{"state":"INACTIVE"},{"state":"ACTIVE","variant":"SLIM","url":"http://textures.minecraft.net/a"}],"capes":[{"id":"1","alias":"A","state":"ACTIVE","url":"cape"},{"id":"2","state":"INACTIVE"}]}`)
			return
		case "POST /minecraft/profile/skins":
			file, _, err := r.FormFile("file")
			if err != nil {
				t.Error(err)
				return
			}
			defer file.Close()
			data, err := io.ReadAll(file)
			if err != nil || !bytes.Equal(raw, data) || r.FormValue("variant") != "slim" {
				t.Error("wrong skin form")
			}
		case "PUT /minecraft/profile/capes/active":
			data, _ := io.ReadAll(r.Body)
			if string(data) != `{"capeId":"2"}` || r.Header.Get("Content-Type") != "application/json" {
				t.Error("wrong cape selection")
			}
		}
		w.WriteHeader(204)
	})
	p, err := m.SkinProfile(ctx, a.ID)
	if err != nil || p.URL != "http://textures.minecraft.net/a" || p.Variant != "SLIM" || len(p.Capes) != 2 || p.Capes[0] != (Cape{"1", "A", "cape", true}) || p.Capes[1].Active {
		t.Fatal("wrong appearance", err)
	}
	for _, err := range []error{m.UploadSkin(ctx, a.ID, path, "SLIM"), m.ResetSkin(ctx, a.ID), m.SetCape(ctx, a.ID, "2"), m.SetCape(ctx, a.ID, "")} {
		if err != nil {
			t.Fatal(err)
		}
	}
	for _, want := range []string{"GET /minecraft/profile", "POST /minecraft/profile/skins", "DELETE /minecraft/profile/skins/active", "PUT /minecraft/profile/capes/active", "DELETE /minecraft/profile/capes/active"} {
		select {
		case got := <-calls:
			if got != want {
				t.Errorf("got %s, want %s", got, want)
			}
		default:
			t.Fatal("missing", want)
		}
	}
}

func TestSkinValidationBeforeRefresh(t *testing.T) {
	m, _, a := skinLogin(t)
	m.auth.now = func() time.Time { return a.ExpiresAt }
	m.auth.http.Transport = skinTransport(func(*http.Request) (*http.Response, error) { t.Fatal("unexpected network request"); return nil, nil })
	path := filepath.Join(t.TempDir(), "bad.png")
	good := testSkinPNG(t, 32)
	for _, raw := range [][]byte{testSkinPNG(t, 48), []byte("text"), good[:len(good)-12], make([]byte, skinLimit+1)} {
		if err := os.WriteFile(path, raw, 0600); err != nil {
			t.Fatal(err)
		}
		if err := m.UploadSkin(t.Context(), a.ID, path, "classic"); err == nil {
			t.Error("accepted invalid skin")
		}
	}
	for _, u := range []string{"https://textures.minecraft.net.invalid/a", "https://textures.minecraft.net@evil.invalid/", "file://textures.minecraft.net/a", "https://textures.minecraft.net:80/a", "https://evil@textures.minecraft.net/a"} {
		if _, err := m.SkinAvatar(t.Context(), u); err == nil {
			t.Error("unsafe URL accepted")
		}
	}
}

func TestSkinTextures(t *testing.T) {
	m, _, _ := skinLogin(t)
	raw := testSkinPNG(t, 32)
	serveSkins(t, m, func(w http.ResponseWriter, r *http.Request) {
		if r.Host != "textures.minecraft.net" || r.Header.Get("Authorization") != "" {
			t.Error("unsafe texture request")
		}
		switch r.URL.Path {
		case "/ok":
			w.Write(raw)
		case "/large":
			w.Write(append(raw, make([]byte, skinLimit)...))
		case "/redirect":
			http.Redirect(w, r, "/ok", 302)
		}
	})
	for _, path := range []string{"/ok", "/large", "/redirect"} {
		_, err := m.SkinAvatar(t.Context(), "http://textures.minecraft.net"+path)
		if (err == nil) != (path == "/ok") {
			t.Error(path, err)
		}
	}
}

func TestSkinErrors(t *testing.T) {
	m, _, a := skinLogin(t)
	var logs bytes.Buffer
	prev := log.Writer()
	log.SetOutput(&logs)
	defer log.SetOutput(prev)
	for status, hint := range map[int]string{401: "重新登录", 429: "频繁", 500: "失败", 0: "网络"} {
		if status == 0 {
			m.auth.http.Transport = skinTransport(func(*http.Request) (*http.Response, error) { return nil, errors.New("game-private") })
		} else {
			serveSkins(t, m, func(w http.ResponseWriter, r *http.Request) { http.Error(w, "game-private", status) })
		}
		err := m.ResetSkin(t.Context(), a.ID)
		if err == nil || !strings.Contains(err.Error(), hint) || strings.Contains(err.Error(), "-private") || strings.Contains(logs.String(), "-private") {
			t.Errorf("unsafe or missing error for status %d", status)
		}
	}
}
