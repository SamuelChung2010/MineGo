package launch

import (
	"slices"
	"strings"
	"testing"
	"time"
)

func TestRedactPatterns(t *testing.T) {
	// Fake tokens for unit tests; marked for devflow check-repo where needed.
	const (
		fakeJWT = "eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiJzdGV2ZSJ9.signature_payload_123456" // devflow:allow-secret
		fakeMS  = "M.C501_BAY.0.U.fakeRefreshTokenPayloadForUnitTesting0123456789"     // devflow:allow-secret
	)

	cases := []struct {
		name string
		in   string
		want string
	}{
		{
			name: "empty",
			in:   "",
			want: "",
		},
		{
			name: "normal minecraft log untouched",
			in:   "[12:34:56] [Render thread/INFO]: Setting user: Steve",
			want: "[12:34:56] [Render thread/INFO]: Setting user: Steve",
		},
		{
			name: "accessToken space separated",
			in:   "java -cp game.jar Main --username Steve --accessToken secret-tok-123 --version 1.20.1",
			want: "java -cp game.jar Main --username Steve --accessToken *** --version 1.20.1",
		},
		{
			name: "accessToken equals separated",
			in:   "java Main --accessToken=secret-tok-456 --version 26.3",
			want: "java Main --accessToken=*** --version 26.3",
		},
		{
			name: "accessToken double quoted",
			in:   `java Main --accessToken "tok with spaces" --version 26.3`,
			want: `java Main --accessToken "***" --version 26.3`,
		},
		{
			name: "accessToken single quoted",
			in:   `java Main --accessToken 'tok with spaces' --version 26.3`,
			want: `java Main --accessToken '***' --version 26.3`,
		},
		{
			name: "jvm property accessToken and password",
			in:   "java -Dminecraft.accessToken=abc123 -Dproxy.password=hunter2 Main",
			want: "java -Dminecraft.accessToken=*** -Dproxy.password=*** Main",
		},
		{
			name: "refreshToken flag",
			in:   "login --refresh-token rt-value-999",
			want: "login --refresh-token ***",
		},
		{
			name: "json access_token and refresh_token",
			in:   `{"access_token": "tok_abc_123", "refresh_token":"ref_xyz_456", "user":"Steve"}`,
			want: `{"access_token": "***", "refresh_token":"***", "user":"Steve"}`,
		},
		{
			name: "query string access_token",
			in:   "https://example.invalid/cb?access_token=abc12345&state=ok",
			want: "https://example.invalid/cb?access_token=***&state=ok",
		},
		{
			name: "bearer header",
			in:   "Authorization: Bearer abcdef1234567890",
			want: "Authorization: Bearer ***",
		},
		{
			name: "standalone jwt",
			in:   "token was " + fakeJWT + " in response",
			want: "token was *** in response",
		},
		{
			name: "standalone microsoft refresh token",
			in:   "refresh=" + fakeMS + " done",
			want: "refresh=*** done",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := Redact(tc.in); got != tc.want {
				t.Errorf("Redact(%q)\n got: %q\nwant: %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestRedactExplicitSecrets(t *testing.T) {
	// Longer secret must be matched before its prefix so no tail leaks.
	got := Redact(
		"leaked=secret-token-full and short=secret-token",
		"secret-token",
		"secret-token-full",
		"",
	)
	want := "leaked=*** and short=***"
	if got != want {
		t.Errorf("Redact explicit secrets:\n got: %q\nwant: %q", got, want)
	}
}

func TestRedactArgsAndCommand(t *testing.T) {
	orig := []string{
		"-Xmx2G",
		"-Dauth.accessToken=jvm-secret",
		"net.minecraft.client.main.Main",
		"--username", "Steve",
		"--accessToken", "0",
		"--refreshToken", "token with spaces",
		"--password=my-pass",
	}
	snapshot := slices.Clone(orig)

	redacted := RedactArgs(orig)
	if !slices.Equal(orig, snapshot) {
		t.Fatalf("RedactArgs mutated input slice: got %q, want %q", orig, snapshot)
	}
	wantArgs := []string{
		"-Xmx2G",
		"-Dauth.accessToken=***",
		"net.minecraft.client.main.Main",
		"--username", "Steve",
		"--accessToken", "***",
		"--refreshToken", "***",
		"--password=***",
	}
	if !slices.Equal(redacted, wantArgs) {
		t.Errorf("RedactArgs:\n got: %q\nwant: %q", redacted, wantArgs)
	}

	if got := RedactCommand(nil); got != "" {
		t.Errorf("RedactCommand(nil) = %q, want empty", got)
	}

	cmd := &Command{
		Path: `/Program Files/Java/bin/javaw.exe`,
		Args: []string{
			"--username", "Steve",
			"--accessToken", "super secret token",
			"--gameDir", "/tmp/my game",
		},
	}
	gotCmd := RedactCommand(cmd)
	if strings.Contains(gotCmd, "super") || strings.Contains(gotCmd, "secret") {
		t.Errorf("RedactCommand leaked secret: %q", gotCmd)
	}
	wantCmd := `"/Program Files/Java/bin/javaw.exe" --username Steve --accessToken *** --gameDir "/tmp/my game"`
	if gotCmd != wantCmd {
		t.Errorf("RedactCommand:\n got: %q\nwant: %q", gotCmd, wantCmd)
	}
}

func TestExtractSecrets(t *testing.T) {
	if got := extractSecrets(nil); len(got) != 0 {
		t.Errorf("extractSecrets(nil) = %q, want empty", got)
	}

	cmd := &Command{
		Path: "java",
		Args: []string{
			"--accessToken", "0",
			"--refreshToken", "null",
			"--authToken", "${auth_access_token}",
			"--password", "real pass with spaces",
			"--accessToken=real-token-xyz",
			"-Dapp.clientSecret=cs-999",
		},
	}
	got := extractSecrets(cmd)
	want := []string{"real pass with spaces", "real-token-xyz", "cs-999"}
	if !slices.Equal(got, want) {
		t.Errorf("extractSecrets:\n got: %q\nwant: %q", got, want)
	}
}

func TestSplitSafeRedactionCutLinearTimeOnSpaces(t *testing.T) {
	// 24 KiB of consecutive spaces must scan in O(n) time without rescanning
	// the preceding whitespace on every space.
	spaces := "prefix " + strings.Repeat(" ", 24*1024) + "suffix"
	start := time.Now()
	cut, ok := splitSafeRedactionCut(spaces, 64, len(spaces)-6)
	elapsed := time.Since(start)
	if !ok || cut != len(spaces)-6 {
		t.Fatalf("splitSafeRedactionCut(spaces) = (%d, %v), want (%d, true)", cut, ok, len(spaces)-6)
	}
	if elapsed > 50*time.Millisecond {
		t.Fatalf("splitSafeRedactionCut on 24 KiB spaces took %v (expected O(n))", elapsed)
	}

	// Spaces immediately after a sensitive flag or JSON key must NOT be chosen
	// as safe cut points even across multiple spaces.
	flagSpaces := "ok --accessToken" + strings.Repeat(" ", 100) + "secret"
	if cut, ok := splitSafeRedactionCut(flagSpaces, 1, len(flagSpaces)-6); !ok || flagSpaces[:cut] != "ok " {
		t.Errorf("flagSpaces cut = %q (ok=%v), want %q", flagSpaces[:cut], ok, "ok ")
	}
	jsonSpaces := `ok {"access_token":` + strings.Repeat(" ", 100) + `"secret"}`
	if cut, ok := splitSafeRedactionCut(jsonSpaces, 1, len(jsonSpaces)-9); !ok || jsonSpaces[:cut] != "ok " {
		t.Errorf("jsonSpaces cut = %q (ok=%v), want %q", jsonSpaces[:cut], ok, "ok ")
	}
	quoted := `ok --password "my secret, \"escaped\" with spaces"`
	if cut, ok := splitSafeRedactionCut(quoted, 1, len(quoted)-2); !ok || quoted[:cut] != "ok " {
		t.Errorf("quoted cut = %q (ok=%v), want %q", quoted[:cut], ok, "ok ")
	}
}
