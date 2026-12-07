//go:build !windows

package vault

import (
	"crypto/hmac"
	"crypto/sha256"
	"fmt"
	"os"
	"os/user"
)

func hostUserSalt() []byte {
	host, _ := os.Hostname()
	uid := ""
	if u, err := user.Current(); err == nil && u != nil {
		uid = u.Uid + ":" + u.Username
	}
	return []byte("xjtu-venue-genius-vault-posix-v1|" + host + "|" + uid)
}

func derivePosixKey(seed []byte) ([]byte, error) {
	if len(seed) != 32 {
		return nil, fmt.Errorf("invalid seed length %d", len(seed))
	}
	prkMac := hmac.New(sha256.New, hostUserSalt())
	prkMac.Write(seed)
	prk := prkMac.Sum(nil)

	okmMac := hmac.New(sha256.New, prk)
	okmMac.Write([]byte("xjtu-venue-genius-aes256-gcm\x01"))
	return okmMac.Sum(nil), nil
}

func wrapMasterKey(raw []byte) ([]byte, error) {
	if len(raw) != 32 {
		return nil, fmt.Errorf("invalid raw key length %d", len(raw))
	}
	cp := make([]byte, len(raw))
	copy(cp, raw)
	return cp, nil
}

func unwrapMasterKey(blob []byte) ([]byte, error) {
	return derivePosixKey(blob)
}
