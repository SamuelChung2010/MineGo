package account

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image"
	"image/draw"
	"image/png"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

const skinLimit = 1 << 20

// SkinProfile describes the active skin and all capes owned by a player.
// An empty URL represents the default appearance.
type SkinProfile struct {
	URL, Variant string
	Capes        []Cape
}

// Cape is an owned cape, identified by its Minecraft Services ID.
type Cape struct {
	ID, Alias, URL string
	Active         bool
}

// SkinProfile loads the current appearance without exposing the session.
func (m *Manager) SkinProfile(ctx context.Context, id string) (SkinProfile, error) {
	raw, err := m.profileRequest(ctx, id, http.MethodGet, "", "", nil)
	if err != nil {
		return SkinProfile{}, err
	}
	var data struct {
		Skins []struct{ State, URL, Variant string }
		Capes []struct{ ID, Alias, URL, State string }
	}
	if json.Unmarshal(raw, &data) != nil {
		return SkinProfile{}, errors.New("无法解析 Minecraft 外观资料")
	}
	var p SkinProfile
	for _, s := range data.Skins {
		if s.State == "ACTIVE" {
			p.URL, p.Variant = s.URL, s.Variant
			break
		}
	}
	for _, c := range data.Capes {
		p.Capes = append(p.Capes, Cape{ID: c.ID, Alias: c.Alias, URL: c.URL, Active: c.State == "ACTIVE"})
	}
	return p, nil
}

// UploadSkin validates the selected local file before even refreshing credentials.
func (m *Manager) UploadSkin(ctx context.Context, id, path, variant string) error {
	variant = strings.ToLower(variant)
	if variant != "classic" && variant != "slim" {
		return errors.New("请选择经典或纤细模型")
	}
	f, err := os.Open(path)
	if err != nil {
		return errors.New("无法打开皮肤文件")
	}
	raw, err := io.ReadAll(io.LimitReader(f, skinLimit+1))
	f.Close()
	if err != nil {
		return errors.New("无法读取皮肤文件")
	}
	if _, err = decodeSkin(raw); err != nil {
		return err
	}
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	if err := form.WriteField("variant", variant); err != nil {
		return err
	}
	file, err := form.CreateFormFile("file", "skin.png")
	if err != nil {
		return err
	}
	if _, err = file.Write(raw); err != nil {
		return err
	}
	if err = form.Close(); err != nil {
		return err
	}
	_, err = m.profileRequest(ctx, id, http.MethodPost, "/skins", form.FormDataContentType(), body.Bytes())
	return err
}

// ResetSkin restores the default skin.
func (m *Manager) ResetSkin(ctx context.Context, id string) error {
	_, err := m.profileRequest(ctx, id, http.MethodDelete, "/skins/active", "", nil)
	return err
}

// SetCape equips an owned cape or hides the current cape for an empty capeID.
func (m *Manager) SetCape(ctx context.Context, id, capeID string) error {
	const path = "/capes/active"
	if capeID == "" {
		_, err := m.profileRequest(ctx, id, http.MethodDelete, path, "", nil)
		return err
	}
	body, err := json.Marshal(map[string]string{"capeId": capeID})
	if err != nil {
		return err
	}
	_, err = m.profileRequest(ctx, id, http.MethodPut, path, "application/json", body)
	return err
}

func (m *Manager) profileRequest(ctx context.Context, id, method, path, media string, body []byte) ([]byte, error) {
	player, err := m.microsoft(ctx, id)
	if err != nil {
		return nil, err
	}
	return m.skinRequest(ctx, method, profileURL+path, media, body, player.AccessToken)
}

// SkinAvatar downloads only official textures, always without a bearer token.
func (m *Manager) SkinAvatar(ctx context.Context, rawURL string) (*image.RGBA, error) {
	u, err := url.Parse(rawURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host != "textures.minecraft.net" || u.User != nil {
		return nil, errors.New("只允许读取 Minecraft 官方贴图")
	}
	u.Scheme = "https"
	raw, err := m.skinRequest(ctx, http.MethodGet, u.String(), "", nil, "")
	if err != nil {
		return nil, err
	}
	return skinAvatar(raw)
}

func (m *Manager) skinRequest(ctx context.Context, method, endpoint, media string, body []byte, token string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, method, endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, errors.New("无法创建外观请求")
	}
	if media != "" {
		req.Header.Set("Content-Type", media)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	client := *m.auth.http
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	res, err := client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, errors.Join(errors.New("外观请求超时或已取消"), ctx.Err())
		}
		return nil, errors.New("无法连接 Minecraft 外观服务，请检查网络或代理后重试")
	}
	defer res.Body.Close()
	switch res.StatusCode {
	case http.StatusUnauthorized:
		return nil, errors.New("登录已失效，请重新登录")
	case http.StatusTooManyRequests:
		return nil, errors.New("请求过于频繁，请稍后重试")
	}
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return nil, errors.New("Minecraft 外观服务请求失败，请稍后重试")
	}
	if method != http.MethodGet {
		return nil, nil
	}
	raw, err := io.ReadAll(io.LimitReader(res.Body, skinLimit+1))
	if err != nil {
		return nil, errors.New("无法读取外观数据，请检查网络后重试")
	}
	if len(raw) > skinLimit {
		return nil, errors.New("外观数据超过 1 MiB")
	}
	return raw, nil
}

func decodeSkin(raw []byte) (image.Image, error) {
	if len(raw) > skinLimit {
		return nil, errors.New("皮肤文件不能超过 1 MiB")
	}
	config, err := png.DecodeConfig(bytes.NewReader(raw))
	if err != nil {
		return nil, errors.New("请选择有效的 PNG 图片")
	}
	if config.Width != 64 || (config.Height != 64 && config.Height != 32) {
		return nil, errors.New("皮肤尺寸必须为 64×64 或 64×32 像素")
	}
	img, err := png.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil, errors.New("PNG 图片损坏，无法解码")
	}
	return img, nil
}

func skinAvatar(raw []byte) (*image.RGBA, error) {
	skin, err := decodeSkin(raw)
	if err != nil {
		return nil, err
	}
	face := image.NewRGBA(image.Rect(0, 0, 8, 8))
	draw.Draw(face, face.Bounds(), skin, image.Pt(8, 8), draw.Src)
	draw.Draw(face, face.Bounds(), skin, image.Pt(40, 8), draw.Over)
	const scale = 16
	avatar := image.NewRGBA(image.Rect(0, 0, 8*scale, 8*scale))
	for y := range avatar.Rect.Dy() {
		for x := range avatar.Rect.Dx() {
			avatar.SetRGBA(x, y, face.RGBAAt(x/scale, y/scale))
		}
	}
	return avatar, nil
}
