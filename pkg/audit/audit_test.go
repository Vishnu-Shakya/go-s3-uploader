package audit

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

func TestEncryptionAndTampering(t *testing.T) {
	key := strings.Repeat("ab", 32)
	path, record := NewRecord("sign_in", Identity{ID: "id", Email: "test@example.com"})
	if !strings.HasPrefix(path, "uploads/.auth-events/") {
		t.Fatal("invalid path")
	}
	envelope, err := Encrypt(record, key)
	if err != nil {
		t.Fatal(err)
	}
	data, _ := json.Marshal(envelope)
	if strings.Contains(string(data), record.User.Email) {
		t.Fatal("plaintext identity")
	}
	plain, err := Decrypt(envelope, key)
	if err != nil {
		t.Fatal(err)
	}
	var got Record
	if json.Unmarshal(plain, &got) != nil || got.User.Email != record.User.Email {
		t.Fatal("roundtrip failed")
	}
	if _, err := Decrypt(envelope, strings.Repeat("cd", 32)); err == nil {
		t.Fatal("wrong key accepted")
	}
	envelope.Tag = "AAAAAAAAAAAAAAAAAAAAAA=="
	if _, err := Decrypt(envelope, key); err == nil {
		t.Fatal("tampered tag accepted")
	}
	for _, secret := range []string{"", "invalid", strings.Repeat("z", 64)} {
		if _, err := Encrypt(record, secret); err == nil {
			t.Fatal("invalid key accepted")
		}
	}
}

func TestOriginalNodeEnvelope(t *testing.T) {
	data, err := os.ReadFile("node-fixture.json")
	if err != nil {
		t.Fatal(err)
	}
	var envelope Envelope
	if err := json.Unmarshal(data, &envelope); err != nil {
		t.Fatal(err)
	}
	plain, err := Decrypt(envelope, strings.Repeat("ab", 32))
	if err != nil {
		t.Fatal(err)
	}
	if string(plain) != `{"event":"sign_in","user":{"email":"old@example.com"}}` {
		t.Fatalf("incompatible original envelope: %s", plain)
	}
}
