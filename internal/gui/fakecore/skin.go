package fakecore

import (
	"context"
	"errors"
	"image"

	"github.com/SamuelChung2010/MineGo/core/account"
)

// SkinProfile simulates the appearance API without network access.
func (f *FakeCore) SkinProfile(ctx context.Context, id string) (account.SkinProfile, error) {
	return account.SkinProfile{}, nil
}

// SkinAvatar simulates the appearance API without network access.
func (f *FakeCore) SkinAvatar(ctx context.Context, url string) (*image.RGBA, error) {
	return nil, errors.New("无演示贴图")
}

// UploadSkin simulates the appearance API without network access.
func (f *FakeCore) UploadSkin(ctx context.Context, id, path, variant string) error {
	return nil
}

// ResetSkin simulates the appearance API without network access.
func (f *FakeCore) ResetSkin(ctx context.Context, id string) error {
	return nil
}

// SetCape simulates the appearance API without network access.
func (f *FakeCore) SetCape(ctx context.Context, id, capeID string) error {
	return nil
}
