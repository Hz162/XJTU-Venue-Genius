package auth

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"fmt"
	"sync"
)

var (
	pubKeyMu     sync.RWMutex
	cachedPubKey *rsa.PublicKey
)

func SetPubKey(pemText string) error {
	block, _ := pem.Decode([]byte(pemText))
	if block == nil {
		return fmt.Errorf("invalid PEM public key")
	}
	pub, err := x509.ParsePKIXPublicKey(block.Bytes)
	if err != nil {
		return err
	}
	rsaPub, ok := pub.(*rsa.PublicKey)
	if !ok {
		return fmt.Errorf("expected RSA public key")
	}
	pubKeyMu.Lock()
	cachedPubKey = rsaPub
	pubKeyMu.Unlock()
	return nil
}

func EncryptPassword(plaintext string) (string, error) {
	pubKeyMu.RLock()
	pub := cachedPubKey
	pubKeyMu.RUnlock()
	if pub == nil {
		return "", fmt.Errorf("RSA public key not loaded")
	}
	ct, err := rsa.EncryptPKCS1v15(rand.Reader, pub, []byte(plaintext))
	if err != nil {
		return "", err
	}
	return "__RSA__" + base64.StdEncoding.EncodeToString(ct), nil
}
