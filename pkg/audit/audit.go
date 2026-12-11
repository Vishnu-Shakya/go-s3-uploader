// Package audit reads and writes envelopes compatible with the original Node app.
package audit

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

type Identity struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Email string `json:"email"`
}
type Record struct {
	Version   int      `json:"version"`
	ID        string   `json:"id"`
	Event     string   `json:"event"`
	Timestamp string   `json:"timestamp"`
	Provider  string   `json:"provider"`
	User      Identity `json:"user"`
}
type Envelope struct {
	Version int    `json:"version"`
	Format  string `json:"format"`
	IV      string `json:"iv"`
	Tag     string `json:"tag"`
	Data    string `json:"data"`
}

func NewRecord(event string, user Identity) (string, Record) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	b[6] = b[6]&15 | 64
	b[8] = b[8]&63 | 128
	id := fmt.Sprintf("%x-%x-%x-%x-%x", b[:4], b[4:6], b[6:8], b[8:10], b[10:])
	now := time.Now().UTC()
	return "uploads/.auth-events/" + now.Format("2006-01-02") + "/" + id + ".json", Record{1, id, event, now.Format("2006-01-02T15:04:05.000Z"), "google", user}
}
func gcm(secret string) (cipher.AEAD, error) {
	key, err := hex.DecodeString(secret)
	if err != nil || len(key) != 32 {
		return nil, errors.New("AUTH_AUDIT_ENCRYPTION_KEY must be 64 hexadecimal characters")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}
func Encrypt(value any, secret string) (Envelope, error) {
	a, err := gcm(secret)
	if err != nil {
		return Envelope{}, err
	}
	plain, err := json.Marshal(value)
	if err != nil {
		return Envelope{}, err
	}
	iv := make([]byte, a.NonceSize())
	if _, err = rand.Read(iv); err != nil {
		return Envelope{}, err
	}
	sealed := a.Seal(nil, iv, plain, nil)
	cut := len(sealed) - a.Overhead()
	enc := base64.StdEncoding.EncodeToString
	return Envelope{1, "cloudroom-audit-aes-256-gcm", enc(iv), enc(sealed[cut:]), enc(sealed[:cut])}, nil
}
func Decrypt(e Envelope, secret string) ([]byte, error) {
	if e.Version != 1 || e.Format != "cloudroom-audit-aes-256-gcm" {
		return nil, errors.New("unsupported audit format")
	}
	a, err := gcm(secret)
	if err != nil {
		return nil, err
	}
	iv, err := base64.StdEncoding.DecodeString(e.IV)
	if err != nil || len(iv) != a.NonceSize() {
		return nil, errors.New("invalid nonce")
	}
	tag, err := base64.StdEncoding.DecodeString(e.Tag)
	if err != nil || len(tag) != a.Overhead() {
		return nil, errors.New("invalid tag")
	}
	data, err := base64.StdEncoding.DecodeString(e.Data)
	if err != nil {
		return nil, err
	}
	return a.Open(nil, iv, append(data, tag...), nil)
}
