// White-box verification tests for package mcl.
//
// This file is NOT part of the evaluated repository. It is compiled into the
// package with `go test -overlay`, so the clone on disk stays untouched.
// It swaps the transport of the package-level httpClient for canned
// responses that model the documented answers of the Microsoft, Xbox and
// Minecraft services, and checks which typed errors the library returns.
package mcl

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"
)

type cannedResponse struct {
	status int
	body   string
}

type recordedRequest struct {
	Method string
	URL    string
	Header http.Header
	Body   string
}

type fakeTransport struct {
	mu        sync.Mutex
	responses map[string]cannedResponse // key: METHOD host+path
	requests  []recordedRequest
}

func (f *fakeTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	var body []byte
	if r.Body != nil {
		body, _ = io.ReadAll(r.Body)
	}
	f.mu.Lock()
	f.requests = append(f.requests, recordedRequest{r.Method, r.URL.String(), r.Header.Clone(), string(body)})
	f.mu.Unlock()
	key := r.Method + " " + r.URL.Host + r.URL.Path
	resp, ok := f.responses[key]
	if !ok {
		resp = cannedResponse{404, `{"error":"no canned response for ` + key + `"}`}
	}
	return &http.Response{
		StatusCode: resp.status,
		Status:     http.StatusText(resp.status),
		Header:     http.Header{"Content-Type": {"application/json"}},
		Body:       io.NopCloser(bytes.NewBufferString(resp.body)),
		Request:    r,
	}, nil
}

const (
	keyToken   = "POST login.microsoftonline.com/consumers/oauth2/v2.0/token"
	keyRefresh = "POST login.live.com/oauth20_token.srf"
	keyXBL     = "POST user.auth.xboxlive.com/user/authenticate"
	keyXSTS    = "POST xsts.auth.xboxlive.com/xsts/authorize"
	keyMCLogin = "POST api.minecraftservices.com/authentication/login_with_xbox"
	keyProfile = "GET api.minecraftservices.com/minecraft/profile"
)

func happyResponses() map[string]cannedResponse {
	return map[string]cannedResponse{
		keyToken:   {200, `{"token_type":"bearer","scope":"XboxLive.signin offline_access","expires_in":3600,"access_token":"MS_AT","refresh_token":"MS_RT"}`},
		keyRefresh: {200, `{"token_type":"bearer","scope":"XboxLive.signin offline_access","expires_in":3600,"access_token":"MS_AT2","refresh_token":"MS_RT2"}`},
		keyXBL:     {200, `{"IssueInstant":"2026-01-01T00:00:00Z","NotAfter":"2026-01-15T00:00:00Z","Token":"XBL_TOKEN","DisplayClaims":{"xui":[{"uhs":"UHS123"}]}}`},
		keyXSTS:    {200, `{"IssueInstant":"2026-01-01T00:00:00Z","NotAfter":"2026-01-02T00:00:00Z","Token":"XSTS_TOKEN","DisplayClaims":{"xui":[{"uhs":"UHS123"}]}}`},
		keyMCLogin: {200, `{"username":"00000000-0000-0000-0000-000000000000","roles":[],"access_token":"MC_AT","token_type":"Bearer","expires_in":86400}`},
		keyProfile: {200, `{"id":"0123456789abcdef0123456789abcdef","name":"TestPlayer","skins":[{"id":"s1","state":"ACTIVE","url":"http://textures.minecraft.net/texture/x","variant":"CLASSIC"}],"capes":[]}`},
	}
}

func installFake(t *testing.T, responses map[string]cannedResponse) *fakeTransport {
	t.Helper()
	fake := &fakeTransport{responses: responses}
	original := httpClient.Transport
	httpClient.Transport = fake
	t.Cleanup(func() { httpClient.Transport = original })
	return fake
}

func TestVerifyMSAHappyPathRequestShapes(t *testing.T) {
	fake := installFake(t, happyResponses())
	account, err := CompleteLogin(context.Background(), "CLIENT_ID", "", "http://localhost:8080/cb", "AUTH_CODE", "VERIFIER")
	if err != nil {
		t.Fatalf("CompleteLogin: %v", err)
	}
	if account.Name != "TestPlayer" || account.AccessToken != "MC_AT" || account.RefreshToken != "MS_RT" {
		t.Fatalf("unexpected account: %+v", account)
	}
	for _, r := range fake.requests {
		t.Logf("%s %s", r.Method, r.URL)
		switch {
		case strings.Contains(r.URL, "oauth2/v2.0/token"):
			form, _ := url.ParseQuery(r.Body)
			t.Logf("  token form: grant_type=%s code=%s code_verifier=%s redirect_uri=%s scope=%q",
				form.Get("grant_type"), form.Get("code"), form.Get("code_verifier"), form.Get("redirect_uri"), form.Get("scope"))
		case strings.Contains(r.URL, "user.auth.xboxlive.com"):
			var body map[string]any
			_ = json.Unmarshal([]byte(r.Body), &body)
			t.Logf("  XBL RpsTicket=%v", body["Properties"].(map[string]any)["RpsTicket"])
		case strings.Contains(r.URL, "login_with_xbox"):
			t.Logf("  identityToken body=%s", r.Body)
		case strings.Contains(r.URL, "minecraft/profile"):
			t.Logf("  Authorization=%s", r.Header.Get("Authorization"))
		}
	}
}

// The Python reference maps these answers to typed exceptions because it
// inspects the JSON body regardless of the HTTP status. The cases below
// check whether the Go port returns the matching sentinel errors.
func TestVerifyMSATypedErrors(t *testing.T) {
	cases := []struct {
		name     string
		override map[string]cannedResponse
		refresh  bool
		want     error
	}{
		{
			name: "azure app not permitted (403 from login_with_xbox)",
			override: map[string]cannedResponse{
				keyMCLogin: {403, `{"path":"/authentication/login_with_xbox","errorMessage":"Invalid app registration, see https://aka.ms/AppRegInfo for more information"}`},
			},
			want: ErrAzureAppNotPermitted,
		},
		{
			name: "account does not own Minecraft (404 from profile)",
			override: map[string]cannedResponse{
				keyProfile: {404, `{"path":"/minecraft/profile","errorType":"NOT_FOUND","error":"NOT_FOUND","errorMessage":"The server has not found anything matching the request URI","developerMessage":"The server has not found anything matching the request URI"}`},
			},
			want: ErrAccountNotOwnMinecraft,
		},
		{
			name:    "invalid refresh token (400 invalid_grant)",
			refresh: true,
			override: map[string]cannedResponse{
				keyRefresh: {400, `{"error":"invalid_grant","error_description":"The provided value for the 'refresh_token' argument is not valid."}`},
			},
			want: ErrInvalidRefreshToken,
		},
		{
			name: "account without Xbox profile (401 XErr 2148916233 from XSTS)",
			override: map[string]cannedResponse{
				keyXSTS: {401, `{"Identity":"0","XErr":2148916233,"Message":"","Redirect":"https://start.ui.xboxlive.com/CreateAccount"}`},
			},
			want: nil, // no sentinel exists in either library; only the message is inspected
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			responses := happyResponses()
			for k, v := range c.override {
				responses[k] = v
			}
			installFake(t, responses)
			var err error
			if c.refresh {
				_, err = CompleteRefresh(context.Background(), "CLIENT_ID", "", "OLD_REFRESH_TOKEN")
			} else {
				_, err = CompleteLogin(context.Background(), "CLIENT_ID", "", "http://localhost:8080/cb", "AUTH_CODE", "")
			}
			t.Logf("returned error: %v", err)
			if err == nil {
				t.Fatalf("expected an error")
			}
			if c.want == nil {
				return
			}
			if errors.Is(err, c.want) {
				t.Logf("RESULT: errors.Is(err, %v) == true", c.want)
			} else {
				t.Errorf("RESULT: errors.Is(err, %v) == false -> a launcher cannot detect this case by type", c.want)
			}
		})
	}
}
