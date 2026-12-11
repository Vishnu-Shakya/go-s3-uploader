package app

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/service/s3/types"
	"next-s3-uploader/pkg/audit"
	"next-s3-uploader/pkg/storage"
)

type fakeStorage struct {
	called int
	key    string
	parts  []types.CompletedPart
	body   []byte
}

func (f *fakeStorage) List(context.Context, string) (storage.Page, error) {
	f.called++
	return storage.Page{Files: []storage.File{}}, nil
}
func (f *fakeStorage) SignUpload(_ context.Context, key string, _ bool) (storage.SignedURL, error) {
	f.called++
	f.key = key
	return storage.SignedURL{Key: key, PutURL: "https://bucket.test/put", ObjectURL: "https://bucket.test/read"}, nil
}
func (f *fakeStorage) ReadURL(_ context.Context, key, content string, download bool) (string, error) {
	f.called++
	f.key = key
	return "https://bucket.test/read", nil
}
func (f *fakeStorage) WriteJSON(_ context.Context, key string, body io.Reader) error {
	f.body, _ = io.ReadAll(body)
	return nil
}
func (f *fakeStorage) StartMultipart(_ context.Context, key, content string) (string, error) {
	f.called++
	f.key = key
	return "upload-id", nil
}
func (f *fakeStorage) PartURL(context.Context, string, string, int32) (string, error) {
	f.called++
	return "https://bucket.test/part", nil
}
func (f *fakeStorage) CompleteMultipart(_ context.Context, key, id string, parts []types.CompletedPart) error {
	f.called++
	f.parts = parts
	return nil
}
func (f *fakeStorage) AbortMultipart(context.Context, string, string) error { f.called++; return nil }
func fixture(t *testing.T) (*Server, *fakeStorage, *http.Cookie) {
	t.Helper()
	f := &fakeStorage{}
	s := New(Config{Origin: "http://localhost:3000", SessionSecret: strings.Repeat("s", 32), AuditKey: strings.Repeat("ab", 32)}, f)
	token, err := s.seal("session", session{audit.Identity{ID: "google-id", Email: "person@example.com"}, time.Now().Add(time.Hour).Unix()})
	if err != nil {
		t.Fatal(err)
	}
	return s, f, &http.Cookie{Name: "cloudroom_session", Value: token}
}
func request(s *Server, method, path, body string, cookie *http.Cookie, origin string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	if cookie != nil {
		r.AddCookie(cookie)
	}
	if origin != "" {
		r.Header.Set("Origin", origin)
	}
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, r)
	return w
}
func TestProtectedRoutes(t *testing.T) {
	s, f, _ := fixture(t)
	for _, route := range []struct{ method, path string }{{"GET", "/api/files"}, {"GET", "/api/files/preview?key=a.txt"}, {"POST", "/api/s3upload"}, {"POST", "/api/multipart/start"}, {"POST", "/api/multipart/part"}, {"POST", "/api/multipart/complete"}, {"POST", "/api/multipart/abort"}} {
		for _, c := range []*http.Cookie{nil, {Name: "cloudroom_session", Value: "forged"}} {
			if got := request(s, route.method, route.path, `{}`, c, s.cfg.Origin).Code; got != 401 {
				t.Errorf("%s: %d", route.path, got)
			}
		}
	}
	if f.called != 0 {
		t.Fatal("unauthorized storage access")
	}
}
func TestSessionAndOrigin(t *testing.T) {
	s, _, cookie := fixture(t)
	if request(s, "GET", "/api/auth/session", "", cookie, "").Code != 200 {
		t.Fatal("valid session rejected")
	}
	for _, origin := range []string{"", "https://evil.test"} {
		if request(s, "POST", "/api/auth/logout", "", cookie, origin).Code != 403 {
			t.Fatal("cross-origin mutation accepted")
		}
	}
	expired, _ := s.seal("session", session{audit.Identity{ID: "id", Email: "email"}, time.Now().Add(-time.Second).Unix()})
	if request(s, "GET", "/api/files", "", &http.Cookie{Name: cookie.Name, Value: expired}, "").Code != 401 {
		t.Fatal("expired session accepted")
	}
	cookie.Value += "x"
	if request(s, "GET", "/api/files", "", cookie, "").Code != 401 {
		t.Fatal("tampered session accepted")
	}
}
func TestUploadValidationAndReservedRecords(t *testing.T) {
	s, f, c := fixture(t)
	for _, body := range []string{`null`, `{}`, `{"keys":[]}`, `{"keys":[123]}`, `{"keys":["../secret"]}`, `{"keys":[".auth-events/record.json"]}`, `{"keys":["/absolute"]}`, `{"keys":[""]}`, `{"keys":["ok"]} {}`} {
		if got := request(s, "POST", "/api/s3upload", body, c, s.cfg.Origin).Code; got != 400 {
			t.Errorf("%s: %d", body, got)
		}
	}
	if f.called != 0 {
		t.Fatal("invalid upload reached storage")
	}
	if got := request(s, "POST", "/api/s3upload", `{"keys":["id/file.txt"],"isPrivate":true}`, c, s.cfg.Origin).Code; got != 200 || f.key != "uploads/id/file.txt" {
		t.Fatal("valid upload rejected")
	}
	before := f.called
	if request(s, "GET", "/api/files/preview?key=uploads/.auth-events/record.json", "", c, "").Code != 404 || f.called != before {
		t.Fatal("audit exposed")
	}
}
func TestMultipartOwnerAndValidation(t *testing.T) {
	s, f, c := fixture(t)
	bad, _ := s.seal("multipart", ticket{"uploads/a", "id", "other-user", time.Now().Add(time.Hour).Unix()})
	if request(s, "POST", "/api/multipart/abort", `{"ticket":"`+bad+`"}`, c, s.cfg.Origin).Code != 403 {
		t.Fatal("other user upload accepted")
	}
	good, _ := s.seal("multipart", ticket{"uploads/a", "id", "google-id", time.Now().Add(time.Hour).Unix()})
	for _, body := range []string{`{"ticket":"` + good + `","parts":[]}`, `{"ticket":"` + good + `","parts":[{"partNumber":2,"etag":"a"}]}`} {
		if request(s, "POST", "/api/multipart/complete", body, c, s.cfg.Origin).Code != 400 {
			t.Fatal("invalid parts accepted")
		}
	}
	if f.called != 0 {
		t.Fatal("invalid multipart reached S3")
	}
	if request(s, "POST", "/api/multipart/complete", `{"ticket":"`+good+`","parts":[{"partNumber":1,"etag":"a"}]}`, c, s.cfg.Origin).Code != 200 || len(f.parts) != 1 {
		t.Fatal("completion failed")
	}
}
func TestOAuthStateAndPKCE(t *testing.T) {
	s, _, _ := fixture(t)
	w := request(s, "GET", "/api/auth/login", "", nil, "")
	target, err := url.Parse(w.Header().Get("Location"))
	if err != nil {
		t.Fatal(err)
	}
	if target.Query().Get("code_challenge_method") != "S256" || target.Query().Get("state") == "" {
		t.Fatal("missing PKCE/state")
	}
	if len(w.Result().Cookies()) != 1 || !w.Result().Cookies()[0].HttpOnly {
		t.Fatal("missing protected flow cookie")
	}
	rejected := request(s, "GET", "/api/auth/callback/google?state=wrong&code=fake", "", w.Result().Cookies()[0], "")
	if rejected.Header().Get("Location") != "/login?error=signin" {
		t.Fatal("invalid callback accepted")
	}
}
func TestLogoutAuditAndStaticFrontend(t *testing.T) {
	s, f, c := fixture(t)
	s.cfg.FrontendDir = t.TempDir()
	if err := os.WriteFile(filepath.Join(s.cfg.FrontendDir, "index.html"), []byte("react application"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"/", "/upload", "/upload-tailwindcss"} {
		if request(s, "GET", p, "", nil, "").Code != 307 {
			t.Fatal("missing login redirect")
		}
		if request(s, "GET", p, "", c, "").Code != 200 {
			t.Fatal("frontend unavailable")
		}
	}
	if request(s, "GET", "/login", "", nil, "").Code != 200 {
		t.Fatal("login unavailable")
	}
	out := request(s, "POST", "/api/auth/logout", "", c, s.cfg.Origin)
	if out.Code != 200 || out.Result().Cookies()[0].MaxAge != -1 {
		t.Fatal("session cookie not cleared")
	}
	if len(f.body) == 0 || strings.Contains(string(f.body), "person@example.com") {
		t.Fatal("missing or plaintext audit")
	}
}
