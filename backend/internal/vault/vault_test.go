package vault

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestStore_SaveLoadAndCiphertextAtRest(t *testing.T) {
	dir := t.TempDir()
	s := NewStore(dir)

	st := s.Status()
	if st.HasLoginCredentials || st.HasPayPassword || st.AutoLoginFailCount != 0 {
		t.Fatalf("unexpected initial status: %+v", st)
	}

	if err := s.SaveAuth("2213000001", "s3cr3t-login-pwd"); err != nil {
		t.Fatalf("SaveAuth failed: %v", err)
	}
	if err := s.SetPayPassword("123456"); err != nil {
		t.Fatalf("SetPayPassword failed: %v", err)
	}

	raw, err := os.ReadFile(filepath.Join(dir, "vault.json"))
	if err != nil {
		t.Fatalf("read vault.json: %v", err)
	}
	diskStr := string(raw)
	for _, secret := range []string{"2213000001", "s3cr3t-login-pwd", "123456"} {
		if strings.Contains(diskStr, secret) {
			t.Fatalf("vault.json leaked plaintext %q: %s", secret, diskStr)
		}
	}

	s2 := NewStore(dir)
	creds, err := s2.Load()
	if err != nil {
		t.Fatalf("Load from second store failed: %v", err)
	}
	if creds.Account != "2213000001" || creds.LoginPassword != "s3cr3t-login-pwd" || creds.PayPassword != "123456" {
		t.Fatalf("decrypted credentials mismatch: %+v", creds)
	}
	st2 := s2.Status()
	if !st2.HasLoginCredentials || !st2.HasPayPassword {
		t.Fatalf("expected HasLoginCredentials && HasPayPassword, got %+v", st2)
	}
}

func TestStore_AccountSwitchClearsOldPayPassword(t *testing.T) {
	dir := t.TempDir()
	s := NewStore(dir)

	if err := s.SaveAuth("userA", "pwdA"); err != nil {
		t.Fatalf("SaveAuth userA: %v", err)
	}
	if err := s.SetPayPassword("654321"); err != nil {
		t.Fatalf("SetPayPassword: %v", err)
	}

	// Re-saving same account preserves PayPassword.
	if err := s.SaveAuth("userA", "pwdA-updated"); err != nil {
		t.Fatalf("SaveAuth same userA: %v", err)
	}
	cSame, err := s.Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cSame.PayPassword != "654321" || cSame.LoginPassword != "pwdA-updated" {
		t.Fatalf("expected PayPassword preserved on same account, got %+v", cSame)
	}

	// Switching to userB must clear userA's PayPassword.
	if err := s.SaveAuth("userB", "pwdB"); err != nil {
		t.Fatalf("SaveAuth userB: %v", err)
	}
	cDiff, err := s.Load()
	if err != nil {
		t.Fatalf("Load after switch: %v", err)
	}
	if cDiff.Account != "userB" || cDiff.LoginPassword != "pwdB" || cDiff.PayPassword != "" {
		t.Fatalf("expected PayPassword cleared on account switch, got %+v", cDiff)
	}
}

func TestStore_PayPasswordValidationAndFailCountAndClear(t *testing.T) {
	dir := t.TempDir()
	s := NewStore(dir)

	if err := s.SetPayPassword("12ab56"); err == nil {
		t.Fatal("expected error for non-digit payPassword")
	}
	if err := s.SetPayPassword("12345"); err == nil {
		t.Fatal("expected error for 5-digit payPassword")
	}
	if err := s.SetPayPassword("246810"); err != nil {
		t.Fatalf("valid 6-digit payPassword rejected: %v", err)
	}

	if err := s.SaveAuth("userA", "pwdA"); err != nil {
		t.Fatalf("SaveAuth: %v", err)
	}
	for want := 1; want <= 3; want++ {
		got, err := s.IncrementAutoLoginFail()
		if err != nil || got != want {
			t.Fatalf("IncrementAutoLoginFail = (%d, %v), want (%d, nil)", got, err, want)
		}
	}
	if err := s.ResetAutoLoginFail(); err != nil {
		t.Fatalf("ResetAutoLoginFail: %v", err)
	}
	if s.Status().AutoLoginFailCount != 0 {
		t.Fatalf("expected AutoLoginFailCount=0 after reset")
	}

	// Clearing pay password with empty string works.
	if err := s.SetPayPassword(""); err != nil {
		t.Fatalf("clear SetPayPassword: %v", err)
	}
	if s.Status().HasPayPassword {
		t.Fatal("expected HasPayPassword=false after empty SetPayPassword")
	}

	// ClearAll removes vault.json and wipes everything.
	if err := s.SetPayPassword("135790"); err != nil {
		t.Fatalf("SetPayPassword: %v", err)
	}
	if err := s.ClearAll(); err != nil {
		t.Fatalf("ClearAll: %v", err)
	}
	if st := s.Status(); st.HasLoginCredentials || st.HasPayPassword || st.AutoLoginFailCount != 0 {
		t.Fatalf("expected empty status after ClearAll, got %+v", st)
	}
	if _, err := os.Stat(filepath.Join(dir, "vault.json")); !os.IsNotExist(err) {
		t.Fatalf("expected vault.json removed after ClearAll, stat err=%v", err)
	}
}

func TestStore_CorruptedVaultGracefulDegrade(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "vault.json"), []byte("{broken-json"), 0600); err != nil {
		t.Fatalf("write corrupt vault.json: %v", err)
	}
	s := NewStore(dir)
	creds, err := s.Load()
	if err != nil {
		t.Fatalf("expected graceful degrade on corrupt vault.json, got err=%v", err)
	}
	if creds.Account != "" || creds.LoginPassword != "" || creds.PayPassword != "" {
		t.Fatalf("expected empty credentials on corrupt vault, got %+v", creds)
	}
	// Saving new credentials over corrupted vault must succeed cleanly.
	if err := s.SaveAuth("recovered", "pwd"); err != nil {
		t.Fatalf("SaveAuth recovery failed: %v", err)
	}
	creds2, err := s.Load()
	if err != nil || creds2.Account != "recovered" {
		t.Fatalf("expected recovered account, got (%+v, %v)", creds2, err)
	}
}
