package account

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const (
	authority    = "https://login.microsoftonline.com/consumers/oauth2/v2.0/"
	deviceURL    = authority + "devicecode"
	tokenURL     = authority + "token"
	scope        = "XboxLive.signin offline_access"
	userURL      = "https://user.auth.xboxlive.com/user/authenticate"
	xstsURL      = "https://xsts.auth.xboxlive.com/xsts/authorize"
	minecraft    = "https://api.minecraftservices.com"
	loginURL     = minecraft + "/authentication/login_with_xbox"
	ownershipURL = minecraft + "/entitlements/mcstore"
	profileURL   = minecraft + "/minecraft/profile"
)

// Login failures are safe to surface in task events. Never forward a response
// body, transport error or error_description (all may contain credentials).
var (
	ErrAppNotAuthorized = errors.New("应用尚未获得 Minecraft API 授权，请等待 MineGo 获批后重试")
	ErrNotOwned         = errors.New("该账户未拥有 Minecraft: Java 版，请切换到拥有游戏的微软账户")
	ErrNoProfile        = errors.New("未找到 Minecraft 游戏档案，请先在官方启动器中创建 Java 版档案")
	ErrInvalidRefresh   = errors.New("微软登录已失效，请重新登录微软账户")
	ErrClientID         = errors.New("MineGo 尚未配置微软应用 Client ID，请等待配置完成后再登录")
	errExpired          = errors.New("设备代码已过期，请重新登录")
	errInvalidResponse  = errors.New("登录服务返回的数据不完整，请稍后重试")
	errNetwork          = errors.New("无法连接登录服务，请检查网络或代理后重试")
	errUnavailable      = errors.New("微软登录服务暂时不可用，请稍后重试")
	errPending          = errors.New("等待微软授权")
	errSlowDown         = errors.New("需要降低轮询频率")
)

// XboxError exposes the numeric XErr without disclosing the response body.
type XboxError struct{ Code int64 }

func (e *XboxError) Error() string {
	switch e.Code {
	case 2148916233:
		return "此微软账户没有 Xbox 档案，请先在 xbox.com 创建档案"
	case 2148916235:
		return "此地区无法使用 Xbox Live，请检查账户地区"
	case 2148916236, 2148916237:
		return "请先在 Xbox 官方页面完成年龄验证"
	case 2148916238:
		return "未成年账户需要家长同意，请让家长将账户加入微软家庭组"
	}
	return fmt.Sprintf("Xbox 授权失败（XErr %d），请检查账户设置", e.Code)
}

// DeviceCode is for the sign-in dialog only. The polling credential stays in Core.
type DeviceCode struct {
	Code string
	URL  string
}

type oauth struct {
	Access  string `json:"access_token"`
	Refresh string `json:"refresh_token"`
	Expires int    `json:"expires_in"`
}

type xbox struct {
	Token         string
	DisplayClaims struct{ XUI []struct{ UHS, XID string } }
}

type authClient struct {
	http     *http.Client
	clientID string
	now      func() time.Time
	wait     func(context.Context, time.Duration) error
}

func waitForPoll(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func (a authClient) device(ctx context.Context, show func(DeviceCode)) (oauth, error) {
	if a.clientID == "" {
		return oauth{}, ErrClientID
	}
	var d struct {
		User     string `json:"user_code"`
		Device   string `json:"device_code"`
		URI      string `json:"verification_uri"`
		Expires  int    `json:"expires_in"`
		Interval int
	}
	form := url.Values{"client_id": {a.clientID}, "scope": {scope}}
	if err := a.request(ctx, deviceURL, form, "", &d); err != nil {
		return oauth{}, err
	}
	switch strings.TrimSuffix(d.URI, "/") {
	case "https://microsoft.com/link", "https://www.microsoft.com/link", "https://microsoft.com/devicelogin", "https://www.microsoft.com/devicelogin":
	default:
		return oauth{}, errInvalidResponse
	}
	if d.Device == "" || d.User == "" || d.Expires <= 0 || d.Expires > 3600 || d.Interval < 0 || d.Interval > 60 {
		return oauth{}, errInvalidResponse
	}
	ctx, cancel := context.WithTimeout(ctx, time.Duration(d.Expires)*time.Second)
	defer cancel()
	show(DeviceCode{d.User, d.URI})
	if d.Interval == 0 {
		d.Interval = 5
	}
	values := url.Values{"client_id": {a.clientID}, "grant_type": {"urn:ietf:params:oauth:grant-type:device_code"}, "device_code": {d.Device}}
	for {
		err := a.wait(ctx, time.Duration(d.Interval)*time.Second)
		var result oauth
		if err == nil {
			err = a.request(ctx, tokenURL, values, "", &result)
		}
		if ctx.Err() == context.DeadlineExceeded {
			return oauth{}, errExpired
		}
		if ctx.Err() != nil {
			return oauth{}, ctx.Err()
		}
		switch {
		case err == errPending, err == errNetwork, err == errUnavailable, errors.Is(err, context.DeadlineExceeded):
			continue
		case err == errSlowDown:
			d.Interval += 5
		default:
			return result, err
		}
	}
}

func (a authClient) refresh(ctx context.Context, refresh string) (oauth, error) {
	form := url.Values{"client_id": {a.clientID}, "scope": {scope}, "grant_type": {"refresh_token"}, "refresh_token": {refresh}}
	var result oauth
	err := a.request(ctx, tokenURL, form, "", &result)
	if result.Refresh == "" {
		result.Refresh = refresh
	}
	return result, err
}

func (a authClient) exchange(ctx context.Context, ms oauth) (Account, error) {
	if ms.Access == "" || ms.Refresh == "" {
		return Account{}, errInvalidResponse
	}
	var user, sts xbox
	body := map[string]any{
		"Properties":   map[string]string{"AuthMethod": "RPS", "SiteName": "user.auth.xboxlive.com", "RpsTicket": "d=" + ms.Access},
		"RelyingParty": "http://auth.xboxlive.com", "TokenType": "JWT",
	}
	if err := a.request(ctx, userURL, body, "", &user); err != nil {
		return Account{}, err
	}
	if user.Token == "" {
		return Account{}, errInvalidResponse
	}
	body["Properties"] = map[string]any{"SandboxId": "RETAIL", "UserTokens": []string{user.Token}}
	body["RelyingParty"] = "rp://api.minecraftservices.com/"
	if err := a.request(ctx, xstsURL, body, "", &sts); err != nil {
		return Account{}, err
	}
	if sts.Token == "" || len(sts.DisplayClaims.XUI) == 0 || sts.DisplayClaims.XUI[0].UHS == "" {
		return Account{}, errInvalidResponse
	}
	claim := sts.DisplayClaims.XUI[0]
	login := map[string]string{"identityToken": "XBL3.0 x=" + claim.UHS + ";" + sts.Token}
	var mc oauth
	issued := a.now()
	if err := a.request(ctx, loginURL, login, "", &mc); err != nil {
		return Account{}, err
	}
	if mc.Access == "" || mc.Expires <= 0 || mc.Expires > 7*86400 {
		return Account{}, errInvalidResponse
	}
	var grants struct{ Items []struct{ Name string } }
	if err := a.request(ctx, ownershipURL, nil, mc.Access, &grants); err != nil {
		return Account{}, err
	}
	owned := false
	for _, item := range grants.Items {
		if item.Name == "game_minecraft" || item.Name == "product_minecraft" {
			owned = true
			break
		}
	}
	if !owned {
		return Account{}, ErrNotOwned
	}
	var profile struct{ ID, Name string }
	if err := a.request(ctx, profileURL, nil, mc.Access, &profile); err != nil {
		return Account{}, err
	}
	if profile.ID == "" || profile.Name == "" {
		return Account{}, ErrNoProfile
	}
	id := strings.ToLower(profile.ID)
	if len(id) != 32 || ValidateOfflineName(profile.Name) != nil {
		return Account{}, errInvalidResponse
	}
	if _, err := hex.DecodeString(id); err != nil {
		return Account{}, errInvalidResponse
	}
	uuid := id[:8] + "-" + id[8:12] + "-" + id[12:16] + "-" + id[16:20] + "-" + id[20:]
	return Account{
		Kind: Microsoft, ID: "msa:" + uuid, Name: profile.Name, UUID: uuid,
		XUID: claim.XID, Verified: true, AccessToken: mc.Access,
		ExpiresAt: issued.Add(time.Duration(mc.Expires) * time.Second),
	}, nil
}

func (a authClient) request(ctx context.Context, endpoint string, data any, bearer string, out any) error {
	method, media, body := http.MethodGet, "", ""
	switch v := data.(type) {
	case nil:
	case url.Values:
		method, media, body = http.MethodPost, "application/x-www-form-urlencoded", v.Encode()
	default:
		raw, err := json.Marshal(v)
		if err != nil {
			return errInvalidResponse
		}
		method, media, body = http.MethodPost, "application/json", string(raw)
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, method, endpoint, strings.NewReader(body))
	if err != nil {
		return errInvalidResponse
	}
	if media != "" {
		req.Header.Set("Content-Type", media)
	}
	req.Header.Set("Accept", "application/json")
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	// Never follow redirects with a device code, RPS ticket or refresh token.
	client := *a.http
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	res, err := client.Do(req)
	if err != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return fmt.Errorf("登录服务连接超时，请检查网络后重试：%w", ctx.Err())
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return errNetwork
	}
	defer res.Body.Close()
	if endpoint == tokenURL && res.StatusCode >= 500 && res.StatusCode < 600 {
		return errUnavailable
	}
	raw, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return errNetwork
	}
	if res.StatusCode != http.StatusOK {
		return responseError(endpoint, res.StatusCode, raw)
	}
	if json.Unmarshal(raw, out) != nil {
		return errInvalidResponse
	}
	return nil
}

func responseError(endpoint string, status int, raw []byte) error {
	var failure struct {
		Error string
		XErr  int64
	}
	_ = json.Unmarshal(raw, &failure)
	switch endpoint {
	case deviceURL, tokenURL:
		switch failure.Error {
		case "authorization_pending":
			return errPending
		case "slow_down":
			return errSlowDown
		case "expired_token", "bad_verification_code":
			return errExpired
		case "authorization_declined", "access_denied":
			return errors.New("已拒绝微软授权，请重新登录并允许访问")
		case "invalid_grant":
			return ErrInvalidRefresh
		case "invalid_client", "unauthorized_client":
			return ErrClientID
		}
	case userURL, xstsURL:
		if failure.XErr != 0 {
			return &XboxError{failure.XErr}
		}
	case loginURL:
		if status == 403 || strings.Contains(strings.ToLower(string(raw)), "invalid app registration") {
			return ErrAppNotAuthorized
		}
	case ownershipURL:
		if status == 404 {
			return ErrNotOwned
		}
	case profileURL:
		if status == 404 {
			return ErrNoProfile
		}
	}
	return fmt.Errorf("登录服务请求失败（HTTP %d），请稍后重试", status)
}
