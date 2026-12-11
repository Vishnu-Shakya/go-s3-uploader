package app

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
	"github.com/aws/smithy-go"
	"next-s3-uploader/pkg/storage"
)

type Storage interface {
	List(context.Context, string) (storage.Page, error)
	SignUpload(context.Context, string, bool) (storage.SignedURL, error)
	ReadURL(context.Context, string, string, bool) (string, error)
	WriteJSON(context.Context, string, io.Reader) error
	StartMultipart(context.Context, string, string) (string, error)
	PartURL(context.Context, string, string, int32) (string, error)
	CompleteMultipart(context.Context, string, string, []types.CompletedPart) error
	AbortMultipart(context.Context, string, string) error
}
type Server struct {
	cfg   Config
	store Storage
}

func New(cfg Config, store Storage) *Server { return &Server{cfg, store} }
func respond(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}
func fail(w http.ResponseWriter, status int, message string) {
	respond(w, status, map[string]string{"error": message})
}
func decode(w http.ResponseWriter, r *http.Request, v any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	d := json.NewDecoder(r.Body)
	if d.Decode(v) != nil {
		fail(w, 400, "Invalid JSON request.")
		return false
	}
	var extra any
	if d.Decode(&extra) != io.EOF {
		fail(w, 400, "Expected one JSON value.")
		return false
	}
	return true
}
func storageError(w http.ResponseWriter, err error) {
	var api smithy.APIError
	if errors.As(err, &api) && (api.ErrorCode() == "AccessDenied" || api.ErrorCode() == "Forbidden") {
		fail(w, 403, "S3 access denied. Check bucket permissions.")
		return
	}
	log.Printf("Storage request failed: %T", err)
	fail(w, 502, "Storage request failed. Check bucket, region, permissions and connection.")
}
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) { respond(w, 200, map[string]string{"status": "ok"}) })
	mux.HandleFunc("GET /api/auth/login", s.login)
	mux.HandleFunc("GET /api/auth/callback/google", s.callback)
	mux.HandleFunc("GET /api/auth/session", func(w http.ResponseWriter, r *http.Request) {
		user, ok := s.user(r)
		if !ok {
			fail(w, 401, "Please sign in with Google.")
			return
		}
		respond(w, 200, map[string]any{"user": user})
	})
	mux.HandleFunc("POST /api/auth/logout", s.logout)
	mux.HandleFunc("GET /api/files", s.files)
	mux.HandleFunc("GET /api/files/preview", s.preview)
	mux.HandleFunc("POST /api/s3upload", s.upload)
	mux.HandleFunc("POST /api/multipart/start", s.multipartStart)
	mux.HandleFunc("POST /api/multipart/part", s.multipartPart)
	mux.HandleFunc("POST /api/multipart/complete", s.multipartComplete)
	mux.HandleFunc("POST /api/multipart/abort", s.multipartAbort)
	mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) { fail(w, 404, "Unknown API endpoint.") })
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			fail(w, 405, "Method not allowed.")
			return
		}
		s.frontend(w, r)
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("X-Frame-Options", "DENY")
		if strings.HasPrefix(r.URL.Path, "/api/") {
			w.Header().Set("Cache-Control", "no-store")
			if !strings.HasPrefix(r.URL.Path, "/api/auth/") {
				if _, ok := s.user(r); !ok {
					fail(w, 401, "Please sign in with Google to access your files.")
					return
				}
			}
			if r.Method != http.MethodGet && r.Method != http.MethodHead && r.Header.Get("Origin") != s.cfg.Origin {
				fail(w, 403, "Request origin is not allowed.")
				return
			}
		}
		mux.ServeHTTP(w, r)
	})
}
func (s *Server) files(w http.ResponseWriter, r *http.Request) {
	page, err := s.store.List(r.Context(), r.URL.Query().Get("token"))
	if err != nil {
		storageError(w, err)
		return
	}
	respond(w, 200, struct {
		Bucket string `json:"bucket"`
		storage.Page
	}{s.cfg.Storage.Bucket, page})
}
func previewType(key string) (string, string) {
	ext := strings.ToLower(path.Ext(key))
	table := map[string][2]string{
		".jpg": {"image/jpeg", "image"}, ".jpeg": {"image/jpeg", "image"}, ".png": {"image/png", "image"}, ".gif": {"image/gif", "image"}, ".webp": {"image/webp", "image"}, ".avif": {"image/avif", "image"},
		".pdf": {"application/pdf", "pdf"}, ".mp4": {"video/mp4", "video"}, ".webm": {"video/webm", "video"}, ".mp3": {"audio/mpeg", "audio"}, ".wav": {"audio/wav", "audio"},
		".txt": {"text/plain", "text"}, ".csv": {"text/plain", "text"}, ".json": {"text/plain", "text"}, ".md": {"text/plain", "text"},
	}
	if pair, ok := table[ext]; ok {
		return pair[0], pair[1]
	}
	return "application/octet-stream", "other"
}
func (s *Server) preview(w http.ResponseWriter, r *http.Request) {
	key := r.URL.Query().Get("key")
	if !storage.IsSharedKey(key) {
		fail(w, 404, "File not found.")
		return
	}
	content, kind := previewType(key)
	url, err := s.store.ReadURL(r.Context(), key, content, r.URL.Query().Get("download") == "true" || kind == "other")
	if err != nil {
		storageError(w, err)
		return
	}
	respond(w, 200, map[string]string{"url": url, "kind": kind})
}
func validUploadKey(key string) bool {
	return key != "" && !strings.HasPrefix(key, "/") && !strings.HasSuffix(key, "/") && storage.IsSharedKey("uploads/"+key)
}
func (s *Server) upload(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Keys    []string `json:"keys"`
		Private *bool    `json:"isPrivate"`
	}
	if !decode(w, r, &in) {
		return
	}
	if len(in.Keys) == 0 || len(in.Keys) > 10 {
		fail(w, 400, "Choose between 1 and 10 files.")
		return
	}
	for _, key := range in.Keys {
		if !validUploadKey(key) {
			fail(w, 400, "This file path is reserved or invalid.")
			return
		}
	}
	private := in.Private == nil || *in.Private
	out := make([]storage.SignedURL, 0, len(in.Keys))
	for _, key := range in.Keys {
		signed, err := s.store.SignUpload(r.Context(), "uploads/"+key, private)
		if err != nil {
			storageError(w, err)
			return
		}
		out = append(out, signed)
	}
	respond(w, 200, out)
}

// An encrypted ticket binds multipart actions to the initiating Google account,
// object and S3 upload ID without keeping process-local upload state.
type ticket struct {
	Key     string `json:"key"`
	ID      string `json:"id"`
	Owner   string `json:"owner"`
	Expires int64  `json:"expires"`
}
type multipartRequest struct {
	Ticket string `json:"ticket"`
	Part   int32  `json:"partNumber"`
	Parts  []struct {
		Number int32  `json:"partNumber"`
		ETag   string `json:"etag"`
	} `json:"parts"`
}

func (s *Server) multipartTicket(w http.ResponseWriter, r *http.Request, in *multipartRequest) (ticket, bool) {
	var t ticket
	if !decode(w, r, in) {
		return t, false
	}
	user, _ := s.user(r)
	if s.unseal("multipart", in.Ticket, &t) != nil || t.Expires <= time.Now().Unix() || t.Owner != user.ID || !storage.IsSharedKey(t.Key) || !strings.HasPrefix(t.Key, "uploads/") || t.ID == "" {
		fail(w, 403, "Invalid or expired multipart upload.")
		return t, false
	}
	return t, true
}
func (s *Server) multipartStart(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Key         string `json:"key"`
		ContentType string `json:"contentType"`
	}
	if !decode(w, r, &in) {
		return
	}
	if !validUploadKey(in.Key) || len(in.ContentType) > 255 || strings.ContainsAny(in.ContentType, "\r\n") {
		fail(w, 400, "Invalid upload key or content type.")
		return
	}
	key := "uploads/" + in.Key
	id, err := s.store.StartMultipart(r.Context(), key, in.ContentType)
	if err != nil {
		storageError(w, err)
		return
	}
	user, _ := s.user(r)
	value, err := s.seal("multipart", ticket{key, id, user.ID, time.Now().Add(24 * time.Hour).Unix()})
	if err != nil {
		_ = s.store.AbortMultipart(r.Context(), key, id)
		fail(w, 500, "Could not create upload ticket.")
		return
	}
	respond(w, 200, map[string]string{"key": key, "ticket": value})
}
func (s *Server) multipartPart(w http.ResponseWriter, r *http.Request) {
	var in multipartRequest
	t, ok := s.multipartTicket(w, r, &in)
	if !ok {
		return
	}
	if in.Part < 1 || in.Part > 10000 {
		fail(w, 400, "Part number must be between 1 and 10000.")
		return
	}
	url, err := s.store.PartURL(r.Context(), t.Key, t.ID, in.Part)
	if err != nil {
		storageError(w, err)
		return
	}
	respond(w, 200, map[string]string{"url": url})
}
func (s *Server) multipartComplete(w http.ResponseWriter, r *http.Request) {
	var in multipartRequest
	t, ok := s.multipartTicket(w, r, &in)
	if !ok {
		return
	}
	if len(in.Parts) == 0 || len(in.Parts) > 10000 {
		fail(w, 400, "Invalid part list.")
		return
	}
	parts := make([]types.CompletedPart, 0, len(in.Parts))
	for i, p := range in.Parts {
		if p.Number != int32(i+1) || p.ETag == "" {
			fail(w, 400, "Parts must have ETags and consecutive part numbers.")
			return
		}
		parts = append(parts, types.CompletedPart{PartNumber: aws.Int32(p.Number), ETag: aws.String(p.ETag)})
	}
	if err := s.store.CompleteMultipart(r.Context(), t.Key, t.ID, parts); err != nil {
		storageError(w, err)
		return
	}
	// Completion is successful even if a subsequent read URL cannot be signed.
	respond(w, 200, map[string]string{"key": t.Key})
}
func (s *Server) multipartAbort(w http.ResponseWriter, r *http.Request) {
	var in multipartRequest
	t, ok := s.multipartTicket(w, r, &in)
	if !ok {
		return
	}
	if err := s.store.AbortMultipart(r.Context(), t.Key, t.ID); err != nil {
		storageError(w, err)
		return
	}
	respond(w, 200, map[string]bool{"ok": true})
}
func (s *Server) frontend(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/" || r.URL.Path == "/upload" || r.URL.Path == "/upload-tailwindcss" {
		if _, ok := s.user(r); !ok {
			http.Redirect(w, r, "/login", http.StatusTemporaryRedirect)
			return
		}
	}
	clean := path.Clean("/" + r.URL.Path)
	name := filepath.Join(s.cfg.FrontendDir, filepath.FromSlash(clean))
	if clean == "/" || clean == "/login" || clean == "/upload" || clean == "/upload-tailwindcss" {
		name = filepath.Join(s.cfg.FrontendDir, "index.html")
		w.Header().Set("Cache-Control", "no-store")
	}
	info, err := os.Stat(name)
	if err != nil || info.IsDir() {
		http.NotFound(w, r)
		return
	}
	http.ServeFile(w, r, name)
}
