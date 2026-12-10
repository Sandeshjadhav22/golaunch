package seal

import (
	"bytes"
	"testing"
)

func TestEncryptDecrypt(t *testing.T) {
	b, err := New("a-long-enough-server-key")
	if err != nil {
		t.Fatal(err)
	}
	sealed, _ := b.Encrypt([]byte("hunter2"))
	if bytes.Contains(sealed, []byte("hunter2")) {
		t.Fatal("plaintext visible in sealed value")
	}
	again, _ := b.Encrypt([]byte("hunter2"))
	if bytes.Equal(sealed, again) {
		t.Fatal("same plaintext should seal differently each time")
	}
	got, err := b.Decrypt(sealed)
	if err != nil || string(got) != "hunter2" {
		t.Fatalf("decrypt = %q, %v", got, err)
	}
	sealed[len(sealed)-1] ^= 1
	if _, err := b.Decrypt(sealed); err == nil {
		t.Fatal("tampered value should not decrypt")
	}
	other, _ := New("a-different-server-key!!")
	if _, err := other.Decrypt(again); err == nil {
		t.Fatal("another key should not decrypt")
	}
}

func TestSignVerify(t *testing.T) {
	b, _ := New("a-long-enough-server-key")
	sig := b.Sign("user:1")
	if !b.Verify("user:1", sig) || b.Verify("user:2", sig) {
		t.Fatal("signature check wrong")
	}
	if _, err := New("short"); err == nil {
		t.Fatal("short key should be rejected")
	}
}
