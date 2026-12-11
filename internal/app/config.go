package app

import (
	"errors"
	"net/url"
	"next-s3-uploader/pkg/storage"
	"os"
	"strings"
)

type Config struct {
	Address, Origin, FrontendDir, SessionSecret, GoogleID, GoogleSecret, AuditKey string
	Storage                                                                       storage.Config
}

func ConfigFromEnv() (Config, error) {
	c := Config{Address: env("LISTEN_ADDR", ":8080"), Origin: strings.TrimRight(env("APP_URL", "http://localhost:3000"), "/"), FrontendDir: env("FRONTEND_DIR", "../frontend/dist"), SessionSecret: os.Getenv("SESSION_SECRET"), GoogleID: os.Getenv("GOOGLE_CLIENT_ID"), GoogleSecret: os.Getenv("GOOGLE_CLIENT_SECRET"), AuditKey: os.Getenv("AUTH_AUDIT_ENCRYPTION_KEY")}
	c.Storage = storage.Config{Bucket: os.Getenv("S3_BUCKET"), Region: os.Getenv("S3_REGION"), Endpoint: os.Getenv("S3_ENDPOINT"), AccessKey: os.Getenv("S3_ACCESS_KEY"), SecretKey: os.Getenv("S3_SECRET_KEY"), SessionToken: os.Getenv("S3_SESSION_TOKEN"), ForcePathStyle: env("S3_FORCE_PATH_STYLE", "false") == "true"}
	u, err := url.Parse(c.Origin)
	if err != nil || u.Host == "" || u.RawQuery != "" || u.Fragment != "" || u.User != nil || u.Path != "" || (u.Scheme != "http" && u.Scheme != "https") {
		return c, errors.New("APP_URL must be an HTTP(S) origin without a path")
	}
	if u.Scheme == "http" && u.Hostname() != "localhost" && u.Hostname() != "127.0.0.1" {
		return c, errors.New("APP_URL must use HTTPS outside localhost")
	}
	if len(c.SessionSecret) < 32 {
		return c, errors.New("SESSION_SECRET must contain at least 32 characters")
	}
	if c.GoogleID == "" || c.GoogleSecret == "" {
		return c, errors.New("GOOGLE_CLIENT_ID and GOOGLE_CLIENT_SECRET are required")
	}
	return c, nil
}
func env(name, fallback string) string {
	if value := os.Getenv(name); value != "" {
		return value
	}
	return fallback
}
