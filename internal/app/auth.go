package app

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"strings"
	"time"

	"golang.org/x/oauth2"
	"next-s3-uploader/pkg/audit"
)

type session struct {
	User    audit.Identity `json:"user"`
	Expires int64          `json:"expires"`
}
type flow struct {
	State    string `json:"state"`
	Verifier string `json:"verifier"`
	Expires  int64  `json:"expires"`
}

func (s *Server) oauth() *oauth2.Config {
	return &oauth2.Config{ClientID: s.cfg.GoogleID, ClientSecret: s.cfg.GoogleSecret, RedirectURL: s.cfg.Origin + "/api/auth/callback/google", Scopes: []string{"openid", "email", "profile"}, Endpoint: oauth2.Endpoint{AuthURL: "https://accounts.google.com/o/oauth2/v2/auth", TokenURL: "https://oauth2.googleapis.com/token"}}
}
func (s *Server) crypt() cipher.AEAD {
	key := sha256.Sum256([]byte(s.cfg.SessionSecret))
	b, _ := aes.NewCipher(key[:])
	a, _ := cipher.NewGCM(b)
	return a
}
func (s *Server) seal(purpose string, value any) (string, error) {
	data, err := json.Marshal(value)
	if err != nil {
		return "", err
	}
	a := s.crypt()
	nonce := make([]byte, a.NonceSize())
	if _, err = rand.Read(nonce); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(a.Seal(nonce, nonce, data, []byte(purpose))), nil
}
func (s *Server) unseal(purpose, value string, out any) error {
	data, err := base64.RawURLEncoding.DecodeString(value)
	a := s.crypt()
	if err != nil || len(data) < a.NonceSize()+a.Overhead() {
		return errors.New("invalid token")
	}
	plain, err := a.Open(nil, data[:a.NonceSize()], data[a.NonceSize():], []byte(purpose))
	if err != nil {
		return err
	}
	return json.Unmarshal(plain, out)
}
func (s *Server) cookie(w http.ResponseWriter, name, value string, age int) {
	expires := time.Now().Add(time.Duration(age) * time.Second)
	http.SetCookie(w, &http.Cookie{Name: name, Value: value, Path: "/", HttpOnly: true, Secure: strings.HasPrefix(s.cfg.Origin, "https://"), SameSite: http.SameSiteLaxMode, MaxAge: age, Expires: expires})
}
func (s *Server) user(r *http.Request) (audit.Identity, bool) {
	c, err := r.Cookie("cloudroom_session")
	if err != nil {
		return audit.Identity{}, false
	}
	var value session
	if s.unseal("session", c.Value, &value) != nil || value.Expires <= time.Now().Unix() || strings.TrimSpace(value.User.Email) == "" || value.User.ID == "" {
		return audit.Identity{}, false
	}
	return value.User, true
}
func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	state := oauth2.GenerateVerifier()
	verifier := oauth2.GenerateVerifier()
	value, err := s.seal("oauth", flow{state, verifier, time.Now().Add(10 * time.Minute).Unix()})
	if err != nil {
		fail(w, 500, "Could not begin sign-in.")
		return
	}
	s.cookie(w, "cloudroom_oauth", value, 600)
	http.Redirect(w, r, s.oauth().AuthCodeURL(state, oauth2.S256ChallengeOption(verifier), oauth2.SetAuthURLParam("prompt", "select_account")), http.StatusFound)
}
func (s *Server) callback(w http.ResponseWriter, r *http.Request) {
	reject := func() { http.Redirect(w, r, "/login?error=signin", http.StatusFound) }
	c, err := r.Cookie("cloudroom_oauth")
	s.cookie(w, "cloudroom_oauth", "", -1)
	var f flow
	if err != nil || s.unseal("oauth", c.Value, &f) != nil || f.Expires <= time.Now().Unix() || subtle.ConstantTimeCompare([]byte(f.State), []byte(r.URL.Query().Get("state"))) != 1 || r.URL.Query().Get("code") == "" {
		reject()
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	token, err := s.oauth().Exchange(ctx, r.URL.Query().Get("code"), oauth2.VerifierOption(f.Verifier))
	if err != nil {
		reject()
		return
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://openidconnect.googleapis.com/v1/userinfo", nil)
	if err != nil {
		reject()
		return
	}
	res, err := s.oauth().Client(ctx, token).Do(req)
	if err != nil {
		reject()
		return
	}
	defer res.Body.Close()
	var profile struct {
		ID       string `json:"sub"`
		Name     string `json:"name"`
		Email    string `json:"email"`
		Verified bool   `json:"email_verified"`
	}
	if res.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(res.Body, 65536)).Decode(&profile) != nil || !profile.Verified || strings.TrimSpace(profile.Email) == "" || profile.ID == "" {
		reject()
		return
	}
	user := audit.Identity{ID: profile.ID, Name: profile.Name, Email: profile.Email}
	value, err := s.seal("session", session{user, time.Now().Add(24 * time.Hour).Unix()})
	if err != nil {
		reject()
		return
	}
	s.cookie(w, "cloudroom_session", value, 86400)
	s.record(r.Context(), "sign_in", user)
	http.Redirect(w, r, "/", http.StatusFound)
}
func (s *Server) logout(w http.ResponseWriter, r *http.Request) {
	if user, ok := s.user(r); ok {
		s.record(r.Context(), "sign_out", user)
	}
	s.cookie(w, "cloudroom_session", "", -1)
	respond(w, 200, map[string]bool{"ok": true})
}
func (s *Server) record(ctx context.Context, event string, user audit.Identity) {
	key, record := audit.NewRecord(event, user)
	envelope, err := audit.Encrypt(record, s.cfg.AuditKey)
	if err == nil {
		data, _ := json.Marshal(envelope)
		bounded, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		err = s.store.WriteJSON(bounded, key, bytes.NewReader(data))
	}
	if err != nil {
		log.Printf("Auth audit write failed: event=%s key=%s", event, key)
	}
}
