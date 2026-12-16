package account

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type memorySecrets map[string]string

func (s memorySecrets) Get(k string) (string, error) { return s[k], nil }
func (s memorySecrets) Set(k, v string) error        { s[k] = v; return nil }
func (s memorySecrets) Delete(k string) error        { delete(s, k); return nil }

type redirectToTest struct{ target *url.URL }

func (r redirectToTest) RoundTrip(req *http.Request) (*http.Response, error) {
	copy := req.Clone(req.Context())
	copy.Host = req.URL.Host
	copy.URL.Host = r.target.Host
	copy.URL.Scheme = r.target.Scheme
	return http.DefaultTransport.RoundTrip(copy)
}

func loginFixture(t *testing.T, fail string, status int, body string) (*Manager, memorySecrets, string) {
	t.Helper()
	pending := true
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		endpoint := "https://" + r.Host + r.URL.Path
		if endpoint == fail {
			w.WriteHeader(status)
			io.WriteString(w, body)
			return
		}
		check := func(ok bool) {
			if !ok {
				t.Errorf("unexpected request to %s", endpoint)
			}
		}
		switch endpoint {
		case deviceURL:
			check(r.FormValue("client_id") == "test-app" && r.FormValue("scope") == scope)
			io.WriteString(w, `{"device_code":"poll-private","user_code":"SHOW-ME","verification_uri":"https://microsoft.com/link","expires_in":900,"interval":1}`)
		case tokenURL:
			check(r.FormValue("client_id") == "test-app")
			if r.FormValue("grant_type") == "refresh_token" {
				check(r.FormValue("refresh_token") == "refresh-private")
				io.WriteString(w, `{"access_token":"ms-private","refresh_token":"rotated-private"}`)
				return
			}
			check(r.FormValue("device_code") == "poll-private")
			if pending {
				pending = false
				w.WriteHeader(400)
				io.WriteString(w, `{"error":"authorization_pending"}`)
				return
			}
			io.WriteString(w, `{"access_token":"ms-private","refresh_token":"refresh-private"}`)
		case userURL, xstsURL, loginURL:
			raw, _ := io.ReadAll(r.Body)
			switch endpoint {
			case userURL:
				check(strings.Contains(string(raw), "d=ms-private"))
				io.WriteString(w, `{"Token":"user-private"}`)
			case xstsURL:
				check(strings.Contains(string(raw), "user-private") && strings.Contains(string(raw), "rp://api.minecraftservices.com/"))
				io.WriteString(w, `{"Token":"sts-private","DisplayClaims":{"xui":[{"uhs":"42","xid":"123"}]}}`)
			case loginURL:
				check(strings.Contains(string(raw), "XBL3.0 x=42;sts-private"))
				io.WriteString(w, `{"access_token":"game-private","expires_in":86400}`)
			}
		case ownershipURL, profileURL:
			check(r.Header.Get("Authorization") == "Bearer game-private")
			if endpoint == ownershipURL {
				io.WriteString(w, `{"items":[{"name":"game_minecraft"}]}`)
			} else {
				io.WriteString(w, `{"id":"0123456789abcdef0123456789abcdef","name":"Alex"}`)
			}
		default:
			t.Errorf("unexpected endpoint %s", endpoint)
			w.WriteHeader(500)
		}
	}))
	t.Cleanup(srv.Close)
	target, _ := url.Parse(srv.URL)
	path := filepath.Join(t.TempDir(), "accounts.json")
	store, err := NewFileStore(path)
	if err != nil {
		t.Fatal(err)
	}
	secrets := memorySecrets{}
	m := NewManager(store, secrets, &http.Client{Transport: redirectToTest{target}}, "test-app", time.Now)
	m.auth.wait = func(ctx context.Context, _ time.Duration) error { return ctx.Err() }
	return m, secrets, path
}

func TestMicrosoftLoginAndRefresh(t *testing.T) {
	m, secrets, path := loginFixture(t, "", 0, "")
	ctx := t.Context()
	shown := false
	if err := m.Login(ctx, func(code DeviceCode) { shown = code.Code == "SHOW-ME" && code.URL == "https://microsoft.com/link" }); err != nil || !shown {
		t.Fatalf("login: %v", err)
	}
	list, err := m.List(ctx)
	if err != nil || len(list) != 1 || !list[0].Verified || list[0].AccessToken != "" || list[0].Name != "Alex" || list[0].XUID != "123" || list[0].UUID != "01234567-89ab-cdef-0123-456789abcdef" {
		t.Fatal("missing verified profile")
	}
	id := list[0].ID
	player, err := m.microsoft(ctx, id)
	if err != nil || player.AccessToken != "game-private" {
		t.Fatal("missing launch token")
	}
	m.auth.now = func() time.Time { return list[0].ExpiresAt }
	player, err = m.microsoft(ctx, id)
	if err != nil || !player.ExpiresAt.After(list[0].ExpiresAt) || !strings.Contains(secrets[m.key(id)], "rotated-private") {
		t.Fatalf("renewal: %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil || strings.Contains(string(data), "-private") || strings.Contains(string(data), "SHOW-ME") {
		t.Fatal("public account metadata contained credentials or was unreadable")
	}
	if err := m.Remove(ctx, id); err != nil || len(secrets) != 0 {
		t.Fatal("session retained after removal")
	}
}

func TestMicrosoftFailures(t *testing.T) {
	for _, tc := range []struct {
		endpoint string
		status   int
		body     string
		want     error
		xerr     int64
	}{
		{loginURL, 403, "ms-private", ErrAppNotAuthorized, 0},
		{loginURL, 400, "Invalid app registration", ErrAppNotAuthorized, 0},
		{ownershipURL, 200, `{"items":[{"name":"game_minecraft_bedrock"}]}`, ErrNotOwned, 0},
		{profileURL, 404, "", ErrNoProfile, 0},
		{profileURL, 200, `{}`, ErrNoProfile, 0},
		{xstsURL, 401, `{"XErr":2148916233}`, nil, 2148916233},
		{xstsURL, 401, `{"XErr":2148916238}`, nil, 2148916238},
		{tokenURL, 400, `{"error":"invalid_grant","error_description":"refresh-private"}`, ErrInvalidRefresh, 0},
		{deviceURL, 200, `{"verification_uri":"https://evil.invalid/link"}`, errInvalidResponse, 0},
	} {
		t.Run(fmt.Sprintf("%s-%d", tc.endpoint, tc.status), func(t *testing.T) {
			m, secrets, _ := loginFixture(t, tc.endpoint, tc.status, tc.body)
			var err error
			if tc.endpoint == tokenURL {
				_, err = m.auth.refresh(t.Context(), "refresh-private")
			} else {
				err = m.Login(t.Context(), func(DeviceCode) {})
			}
			if err == nil || strings.Contains(err.Error(), "-private") || len(secrets) != 0 {
				t.Fatal("unsafe error or saved credentials")
			}
			if tc.xerr != 0 {
				var xe *XboxError
				if !errors.As(err, &xe) || xe.Code != tc.xerr {
					t.Errorf("wrong XErr: %v", err)
				}
			} else if !errors.Is(err, tc.want) {
				t.Errorf("got %v, want %v", err, tc.want)
			}
		})
	}
}

func TestCancelPolling(t *testing.T) {
	m, s, _ := loginFixture(t, "", 0, "")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	if err := m.Login(ctx, func(DeviceCode) { cancel() }); !errors.Is(err, context.Canceled) || len(s) != 0 {
		t.Fatalf("cancel: %v", err)
	}
}

func TestOfflineGate(t *testing.T) {
	m, secrets, path := loginFixture(t, "", 0, "")
	ctx := t.Context()
	check := func(verified bool) {
		t.Helper()
		player, err := m.Player(ctx, "", "Steve")
		if verified {
			if err != nil || player.Kind != Offline {
				t.Fatalf("offline launch: %v", err)
			}
		} else if !errors.Is(err, ErrOwnershipRequired) {
			t.Fatalf("expected ownership error, got %v", err)
		}
	}
	check(false)
	if err := os.WriteFile(path, []byte(`{"schema":1,"accounts":[{"kind":"microsoft","id":"msa:00000000-0000-4000-8000-000000000001","uuid":"00000000-0000-4000-8000-000000000001","name":"Fake","verified":true}]}`), 0600); err != nil {
		t.Fatal(err)
	}
	check(false)
	if err := m.Login(ctx, func(DeviceCode) {}); err != nil {
		t.Fatal(err)
	}
	check(false) // An old settings name alone is not a binding.
	list, err := m.List(ctx)
	if err != nil || len(list) != 2 || list[0].Verified || !list[1].Verified {
		t.Fatal("verification state incorrect")
	}
	if err := m.BindOffline(ctx, "Steve", list[1].ID); err != nil {
		t.Fatal(err)
	}
	check(true)
	if err := m.Remove(ctx, list[1].ID); err != nil || secrets[m.key(list[1].ID)] != "" {
		t.Fatal("failed to remove owner")
	}
	check(false)
}

func TestRefreshRevocationLocksOffline(t *testing.T) {
	ctx := t.Context()
	m, secrets, _ := loginFixture(t, "", 0, "")
	if err := m.Login(ctx, func(DeviceCode) {}); err != nil {
		t.Fatal(err)
	}
	list, err := m.List(ctx)
	if err != nil || len(list) != 1 {
		t.Fatal("missing profile")
	}
	if err := m.BindOffline(ctx, "Steve", list[0].ID); err != nil {
		t.Fatal(err)
	}
	revoked, _, _ := loginFixture(t, tokenURL, 400, `{"error":"invalid_grant","error_description":"refresh-private"}`)
	m.auth.http = revoked.auth.http
	m.auth.now = func() time.Time { return list[0].ExpiresAt }
	_, err = m.Player(ctx, list[0].ID, "Steve")
	if !errors.Is(err, ErrInvalidRefresh) || secrets[m.key(list[0].ID)] != "" || strings.Contains(err.Error(), "-private") {
		t.Fatal("refresh failure retained or exposed a credential")
	}
	if _, err = m.Player(ctx, "", "Steve"); !errors.Is(err, ErrOwnershipRequired) {
		t.Fatalf("offline after revocation: %v", err)
	}
}

func TestOfflineBinding(t *testing.T) {
	ctx := t.Context()
	m, secrets, path := loginFixture(t, "", 0, "")
	const name = "LocalPlayer"
	if err := m.BindOffline(ctx, name, "missing"); !errors.Is(err, ErrOwnershipRequired) {
		t.Fatalf("unverified owner: %v", err)
	}
	if err := m.Login(ctx, func(DeviceCode) {}); err != nil {
		t.Fatal(err)
	}
	list, err := m.List(ctx)
	if err != nil || len(list) != 1 {
		t.Fatal("missing owner")
	}
	a := list[0]
	b := a
	b.UUID = "00000000-0000-4000-8000-000000000002"
	b.ID = "msa:" + b.UUID
	b.Name = "Other"
	b.AccessToken = "other-private"
	if err := m.save(ctx, b, "other-refresh"); err != nil {
		t.Fatal(err)
	}
	if err := m.BindOffline(ctx, name, a.ID); err != nil {
		t.Fatal(err)
	}
	if err := m.BindOffline(ctx, name, b.ID); !errors.Is(err, ErrOwnershipRequired) {
		t.Fatalf("rebind: %v", err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Error("offline launch made a request") }))
	defer srv.Close()
	target, _ := url.Parse(srv.URL)
	m.auth.http = &http.Client{Transport: redirectToTest{target}}
	m.auth.now = func() time.Time { return a.ExpiresAt }
	check := func(allowed bool) {
		t.Helper()
		p, err := m.Player(ctx, "", name)
		if allowed {
			if err != nil || p.Owner != a.ID || p.AccessToken != "" {
				t.Fatalf("bound player: %v", err)
			}
		} else if !errors.Is(err, ErrOwnershipRequired) {
			t.Fatalf("expected denial, got %v", err)
		}
	}
	check(true)
	key := m.key(a.ID)
	raw := secrets[key]
	for _, bad := range []string{"", "{", strings.Replace(raw, "true", "false", 1), secrets[m.key(b.ID)]} {
		secrets[key] = bad
		check(false)
	}
	secrets[key] = raw
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	edited := strings.Replace(string(data), `"owner": "`+a.ID+`"`, `"owner": "`+b.ID+`","verified":true`, 1)
	if edited == string(data) {
		t.Fatal("owner missing")
	}
	if err := os.WriteFile(path, []byte(edited), 0600); err != nil {
		t.Fatal(err)
	}
	check(false)
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	if err := m.Remove(ctx, a.ID); err != nil {
		t.Fatal(err)
	}
	check(false)
	if err := m.store.Delete(ctx, "offline:"+OfflineUUID(name)); err != nil {
		t.Fatal(err)
	}
	if err := m.BindOffline(ctx, name, b.ID); !errors.Is(err, ErrOwnershipRequired) {
		t.Fatalf("rebind after deleting public record: %v", err)
	}
}

func TestRefreshDoesNotBlockLocalAccounts(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	m, secrets, _ := loginFixture(t, "", 0, "")
	if err := m.Login(ctx, func(DeviceCode) {}); err != nil {
		t.Fatal(err)
	}
	list, err := m.List(ctx)
	if err != nil || len(list) != 1 {
		t.Fatal("missing account")
	}
	id := list[0].ID
	if err := m.BindOffline(ctx, "Steve", id); err != nil {
		t.Fatal(err)
	}
	m.auth.now = func() time.Time { return list[0].ExpiresAt }
	started, release := make(chan struct{}), make(chan struct{})
	downstream := m.auth.http.Transport
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(started)
		select {
		case <-release:
		case <-ctx.Done():
			return
		}
		io.WriteString(w, `{"access_token":"ms-private","refresh_token":"rotated-private"}`)
	}))
	t.Cleanup(srv.Close)
	target, _ := url.Parse(srv.URL)
	m.auth.http.Transport = authTransport(func(r *http.Request) (*http.Response, error) {
		if r.URL.String() == tokenURL {
			return redirectToTest{target}.RoundTrip(r)
		}
		return downstream.RoundTrip(r)
	})
	result := make(chan error, 1)
	go func() { _, err := m.microsoft(ctx, id); result <- err }()
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if _, err := m.List(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Player(ctx, "", "Steve"); err != nil {
		t.Fatal(err)
	}
	if err := m.Remove(ctx, id); err != nil {
		t.Fatal(err)
	}
	close(release)
	if err := <-result; err == nil || strings.Contains(err.Error(), "-private") {
		t.Fatal("stale refresh accepted or credential leaked")
	}
	list, err = m.List(ctx)
	if err != nil || len(list) != 1 || list[0].Kind != Offline || list[0].Verified || secrets[m.key(id)] != "" {
		t.Fatal("removed profile restored")
	}
}

type authTransport func(*http.Request) (*http.Response, error)

func (f authTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestDevicePollRetriesTransientFailures(t *testing.T) {
	m, _, _ := loginFixture(t, "", 0, "")
	downstream := m.auth.http.Transport
	polls, waits := 0, 0
	m.auth.wait = func(ctx context.Context, d time.Duration) error {
		waits++
		if waits > 5 || d != time.Second {
			t.Fatal("unexpected poll interval or retries")
		}
		return ctx.Err()
	}
	m.auth.http.Transport = authTransport(func(r *http.Request) (*http.Response, error) {
		if r.URL.String() == tokenURL {
			polls++
			switch polls {
			case 1:
				return nil, errors.New("connection reset poll-private")
			case 2:
				return nil, context.DeadlineExceeded
			case 3:
				return &http.Response{StatusCode: 503, Body: io.NopCloser(strings.NewReader("poll-private"))}, nil
			}
		}
		return downstream.RoundTrip(r)
	})
	// The fixture returns pending, then success.
	if err := m.Login(t.Context(), func(DeviceCode) {}); err != nil || polls != 5 || waits != 5 {
		t.Fatal("polling did not recover")
	}
}

func TestDevicePollStopsAtExplicitFailure(t *testing.T) {
	for _, code := range []string{"authorization_declined", "access_denied", "expired_token", "bad_verification_code"} {
		t.Run(code, func(t *testing.T) {
			m, _, _ := loginFixture(t, tokenURL, 400, fmt.Sprintf(`{"error":%q,"error_description":"poll-private"}`, code))
			waits := 0
			m.auth.wait = func(ctx context.Context, _ time.Duration) error {
				waits++
				if waits > 1 {
					t.Fatal("retried explicit rejection")
				}
				return ctx.Err()
			}
			err := m.Login(t.Context(), func(DeviceCode) {})
			if err == nil || waits != 1 || strings.Contains(err.Error(), "-private") {
				t.Fatal("expected sanitized rejection")
			}
		})
	}
}

func TestRemoveOfflineRequiresOriginalOwner(t *testing.T) {
	ctx := t.Context()
	m, secrets, _ := loginFixture(t, "", 0, "")
	owner, err := m.LoginID(ctx, func(DeviceCode) {})
	if err != nil {
		t.Fatal(err)
	}
	const uuid = "00000000-0000-4000-8000-000000000002"
	other := Account{ID: "msa:" + uuid, UUID: uuid, Kind: Microsoft, Name: "Other", Verified: true, AccessToken: "other-private"}
	if err := m.save(ctx, other, "refresh-private"); err != nil {
		t.Fatal(err)
	}
	const name = "Steve"
	id := "offline:" + OfflineUUID(name)
	if err := m.BindOffline(ctx, name, owner); err != nil {
		t.Fatal(err)
	}
	if err := m.Remove(ctx, id); !errors.Is(err, ErrNotFound) {
		t.Fatal("generic remove bypassed ownership")
	}
	if err := m.RemoveOffline(ctx, name, other.ID); !errors.Is(err, ErrOwnershipRequired) {
		t.Fatal("another owner removed the name")
	}
	if err := m.Remove(ctx, owner); err != nil {
		t.Fatal(err)
	}
	if err := m.RemoveOffline(ctx, name, owner); !errors.Is(err, ErrOwnershipRequired) {
		t.Fatal("signed-out owner removed name")
	}
	if secrets[m.key(id)] != owner {
		t.Fatal("binding lost")
	}
	if err := m.Login(ctx, func(DeviceCode) {}); err != nil {
		t.Fatal(err)
	}
	if err := m.RemoveOffline(ctx, name, owner); err != nil {
		t.Fatal(err)
	}
	list, err := m.List(ctx)
	if err != nil || len(list) != 2 || secrets[m.key(id)] != "" {
		t.Fatal("incomplete removal")
	}
	if err := m.BindOffline(ctx, name, other.ID); err != nil {
		t.Fatal(err)
	}
	if err := m.RemoveOffline(ctx, name, owner); !errors.Is(err, ErrOwnershipRequired) {
		t.Fatal("stale removal succeeded")
	}
	if a, err := m.Player(ctx, "", name); err != nil || a.Owner != other.ID {
		t.Fatal("rebinding failed")
	}
}
