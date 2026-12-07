package vault

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

type Credentials struct {
	Account            string `json:"account"`
	LoginPassword      string `json:"loginPassword"`
	PayPassword        string `json:"payPassword"`
	AutoLoginFailCount int    `json:"autoLoginFailCount"`
}

type Status struct {
	HasLoginCredentials bool `json:"hasLoginCredentials"`
	HasPayPassword      bool `json:"hasPayPassword"`
	AutoLoginFailCount  int  `json:"autoLoginFailCount"`
}

type encryptedEnvelope struct {
	Version    int    `json:"version"`
	Nonce      string `json:"nonce"`
	Ciphertext string `json:"ciphertext"`
}

type Store struct {
	mu        sync.RWMutex
	dir       string
	vaultPath string
	keyPath   string
}

func NewStore(dir string) *Store {
	return &Store{
		dir:       dir,
		vaultPath: filepath.Join(dir, "vault.json"),
		keyPath:   filepath.Join(dir, "vault.key"),
	}
}

func isValidSixDigitPIN(s string) bool {
	if len(s) != 6 {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func (s *Store) loadLocked() (Credentials, error) {
	raw, err := os.ReadFile(s.vaultPath)
	if err != nil {
		if os.IsNotExist(err) {
			return Credentials{}, nil
		}
		return Credentials{}, err
	}
	var env encryptedEnvelope
	if err := json.Unmarshal(raw, &env); err != nil {
		return Credentials{}, nil
	}
	nonce, err := base64.StdEncoding.DecodeString(env.Nonce)
	if err != nil || len(nonce) == 0 {
		return Credentials{}, nil
	}
	ct, err := base64.StdEncoding.DecodeString(env.Ciphertext)
	if err != nil || len(ct) == 0 {
		return Credentials{}, nil
	}
	key, err := s.readExistingKeyLocked()
	if err != nil {
		return Credentials{}, nil
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return Credentials{}, nil
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil || len(nonce) != gcm.NonceSize() {
		return Credentials{}, nil
	}
	plain, err := gcm.Open(nil, nonce, ct, []byte("xjtu-venue-genius-vault-v1"))
	if err != nil {
		return Credentials{}, nil
	}
	var creds Credentials
	if err := json.Unmarshal(plain, &creds); err != nil {
		return Credentials{}, nil
	}
	return creds, nil
}

func (s *Store) saveLocked(creds Credentials) error {
	if err := os.MkdirAll(s.dir, 0700); err != nil {
		return err
	}
	key, err := s.loadOrCreateKeyLocked()
	if err != nil {
		return err
	}
	plain, err := json.Marshal(creds)
	if err != nil {
		return err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return err
	}
	ct := gcm.Seal(nil, nonce, plain, []byte("xjtu-venue-genius-vault-v1"))
	env := encryptedEnvelope{
		Version:    1,
		Nonce:      base64.StdEncoding.EncodeToString(nonce),
		Ciphertext: base64.StdEncoding.EncodeToString(ct),
	}
	out, err := json.MarshalIndent(env, "", "  ")
	if err != nil {
		return err
	}
	return atomicWrite0600(s.vaultPath, out)
}

func (s *Store) readExistingKeyLocked() ([]byte, error) {
	blob, err := os.ReadFile(s.keyPath)
	if err != nil {
		return nil, err
	}
	key, err := unwrapMasterKey(blob)
	if err != nil {
		return nil, err
	}
	if len(key) != 32 {
		return nil, errors.New("invalid unwrapped key length")
	}
	return key, nil
}

func (s *Store) loadOrCreateKeyLocked() ([]byte, error) {
	if key, err := s.readExistingKeyLocked(); err == nil {
		return key, nil
	}
	rawKey := make([]byte, 32)
	if _, err := io.ReadFull(rand.Reader, rawKey); err != nil {
		return nil, err
	}
	wrapped, err := wrapMasterKey(rawKey)
	if err != nil {
		return nil, err
	}
	if err := atomicWrite0600(s.keyPath, wrapped); err != nil {
		return nil, err
	}
	unwrapped, err := unwrapMasterKey(wrapped)
	if err != nil {
		return nil, err
	}
	return unwrapped, nil
}

func atomicWrite0600(path string, data []byte) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func (s *Store) Load() (Credentials, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.loadLocked()
}

func (s *Store) Status() Status {
	s.mu.RLock()
	defer s.mu.RUnlock()
	c, err := s.loadLocked()
	if err != nil {
		return Status{}
	}
	return Status{
		HasLoginCredentials: strings.TrimSpace(c.Account) != "" && c.LoginPassword != "",
		HasPayPassword:      isValidSixDigitPIN(c.PayPassword),
		AutoLoginFailCount:  c.AutoLoginFailCount,
	}
}

func (s *Store) SaveAuth(account, loginPassword string) error {
	account = strings.TrimSpace(account)
	if account == "" || loginPassword == "" {
		return fmt.Errorf("账号与登录密码不能为空")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	cur, _ := s.loadLocked()
	if cur.Account != "" && cur.Account != account {
		cur.PayPassword = ""
	}
	cur.Account = account
	cur.LoginPassword = loginPassword
	cur.AutoLoginFailCount = 0
	return s.saveLocked(cur)
}

func (s *Store) SetPayPassword(payPassword string) error {
	payPassword = strings.TrimSpace(payPassword)
	if payPassword != "" && !isValidSixDigitPIN(payPassword) {
		return fmt.Errorf("校园卡支付密码必须为 6 位数字")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	cur, _ := s.loadLocked()
	cur.PayPassword = payPassword
	return s.saveLocked(cur)
}

func (s *Store) IncrementAutoLoginFail() (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	cur, _ := s.loadLocked()
	cur.AutoLoginFailCount++
	if err := s.saveLocked(cur); err != nil {
		return cur.AutoLoginFailCount, err
	}
	return cur.AutoLoginFailCount, nil
}

func (s *Store) ResetAutoLoginFail() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	cur, _ := s.loadLocked()
	if cur.AutoLoginFailCount == 0 {
		return nil
	}
	cur.AutoLoginFailCount = 0
	return s.saveLocked(cur)
}

func (s *Store) ClearAll() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := os.Remove(s.vaultPath); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}
