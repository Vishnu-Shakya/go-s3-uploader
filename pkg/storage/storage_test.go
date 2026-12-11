package storage

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func TestSharedKeys(t *testing.T) {
	for _, key := range []string{"", "/abs", "a/../b", "a/./b", "a\\b", AuditPrefix + "event.json", strings.TrimSuffix(AuditPrefix, "/"), strings.Repeat("a", 1025)} {
		if IsSharedKey(key) {
			t.Errorf("accepted %q", key)
		}
	}
	for _, key := range []string{"file.txt", "uploads/id/my file.txt", "日本語.png", "uploads/.auth-events-other/a"} {
		if !IsSharedKey(key) {
			t.Errorf("rejected %q", key)
		}
	}
}
func TestListAndPresignAgainstS3Protocol(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("continuation-token") != "cursor" {
			t.Error("lost continuation token")
		}
		if r.Header.Get("Authorization") == "" {
			t.Error("unsigned S3 request")
		}
		w.Header().Set("Content-Type", "application/xml")
		_, _ = w.Write([]byte(`<ListBucketResult><IsTruncated>true</IsTruncated><NextContinuationToken>next</NextContinuationToken><Contents><Key>uploads/a.txt</Key><Size>12</Size><LastModified>2026-01-01T00:00:00Z</LastModified></Contents><Contents><Key>uploads/.auth-events/secret.json</Key><Size>42</Size></Contents><Contents><Key>folder/</Key><Size>0</Size></Contents></ListBucketResult>`))
	}))
	defer server.Close()
	s, err := New(context.Background(), Config{Bucket: "bucket", Region: "us-east-1", Endpoint: server.URL, AccessKey: "test", SecretKey: "secret", ForcePathStyle: true})
	if err != nil {
		t.Fatal(err)
	}
	page, err := s.List(context.Background(), "cursor")
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Files) != 1 || page.Files[0].Key != "uploads/a.txt" || page.NextToken == nil || *page.NextToken != "next" {
		t.Fatalf("bad list: %+v", page)
	}
	signed, err := s.SignUpload(context.Background(), "uploads/my file.txt", true)
	if err != nil {
		t.Fatal(err)
	}
	for _, raw := range []string{signed.PutURL, signed.ObjectURL} {
		u, err := url.Parse(raw)
		if err != nil {
			t.Fatal(err)
		}
		if u.Query().Get("X-Amz-Signature") == "" || u.Path != "/bucket/uploads/my file.txt" {
			t.Fatal("invalid signed URL")
		}
	}
	u, _ := url.Parse(signed.ObjectURL)
	if u.Query().Get("response-content-disposition") != "attachment" {
		t.Fatal("unsafe download")
	}
}
