package account

import (
	"crypto/md5"
	"errors"
	"fmt"
)

const (
	minPlayerNameLen = 3
	maxPlayerNameLen = 16
)

// ErrInvalidName is wrapped by errors returned when an offline player name
// violates Minecraft's naming rules (3-16 ASCII letters, digits, underscores).
var ErrInvalidName = errors.New("account: invalid player name")

// ValidateOfflineName checks whether name is a valid Minecraft player name:
// 3 to 16 characters consisting only of ASCII letters (a-z, A-Z), digits (0-9),
// and underscores (_).
func ValidateOfflineName(name string) error {
	if len(name) == 0 {
		return fmt.Errorf("%w: name is empty", ErrInvalidName)
	}
	if len(name) < minPlayerNameLen {
		return fmt.Errorf("%w: %q is too short (minimum %d characters)", ErrInvalidName, name, minPlayerNameLen)
	}
	if len(name) > maxPlayerNameLen {
		return fmt.Errorf("%w: %q is too long (maximum %d characters)", ErrInvalidName, name, maxPlayerNameLen)
	}
	for i := 0; i < len(name); i++ {
		c := name[i]
		if !isPlayerNameByte(c) {
			return fmt.Errorf("%w: %q contains invalid character %q (only A-Z, a-z, 0-9, _ are allowed)", ErrInvalidName, name, c)
		}
	}
	return nil
}

func isPlayerNameByte(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_'
}

// OfflineUUID returns Minecraft Java Edition's official offline-mode UUID for
// name: an RFC 4122 version 3 (MD5) UUID derived from "OfflinePlayer:" + name
// (reuse checklist A4, test T34).
func OfflineUUID(name string) string {
	sum := md5.Sum([]byte("OfflinePlayer:" + name))
	sum[6] = (sum[6] & 0x0f) | 0x30 // UUID version 3
	sum[8] = (sum[8] & 0x3f) | 0x80 // RFC 4122 variant
	return fmt.Sprintf("%08x-%04x-%04x-%04x-%012x",
		sum[0:4], sum[4:6], sum[6:8], sum[8:10], sum[10:16])
}

// NewOffline validates name and builds an offline Account with its official
// offline UUID and a deterministic stable ID ("offline:" + uuid).
func NewOffline(name string) (Account, error) {
	if err := ValidateOfflineName(name); err != nil {
		return Account{}, err
	}
	uuid := OfflineUUID(name)
	return Account{
		ID:   "offline:" + uuid,
		Kind: Offline,
		Name: name,
		UUID: uuid,
	}, nil
}
