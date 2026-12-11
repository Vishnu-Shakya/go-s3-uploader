// check verifies route protection and optionally performs a read-only S3 check.
package main

import (
	"context"
	"flag"
	"fmt"
	"github.com/joho/godotenv"
	"log"
	"net/http"
	"next-s3-uploader/pkg/storage"
	"os"
	"strings"
	"time"
)

func main() {
	base := flag.String("url", "http://localhost:8080", "Go server URL")
	checkS3 := flag.Bool("s3", false, "Also verify read-only S3 listing using environment settings")
	envFile := flag.String("env", "../.env", "Environment file")
	flag.Parse()
	client := &http.Client{Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	for _, check := range []struct {
		method, path string
		status       int
	}{{"GET", "/healthz", 200}, {"GET", "/", 307}, {"GET", "/upload", 307}, {"GET", "/api/files", 401}, {"GET", "/api/files/preview?key=a.txt", 401}, {"POST", "/api/s3upload", 401}, {"POST", "/api/multipart/start", 401}} {
		req, err := http.NewRequest(check.method, strings.TrimRight(*base, "/")+check.path, nil)
		if err != nil {
			log.Fatal(err)
		}
		res, err := client.Do(req)
		if err != nil {
			log.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode != check.status {
			log.Fatalf("%s %s: got %d, want %d", check.method, check.path, res.StatusCode, check.status)
		}
		fmt.Printf("PASS %s %s: %d\n", check.method, check.path, res.StatusCode)
	}
	if *checkS3 {
		if err := godotenv.Load(*envFile); err != nil && !os.IsNotExist(err) {
			log.Fatal("Could not parse environment file")
		}
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		store, err := storage.New(ctx, storage.Config{Bucket: os.Getenv("S3_BUCKET"), Region: os.Getenv("S3_REGION"), Endpoint: os.Getenv("S3_ENDPOINT"), AccessKey: os.Getenv("S3_ACCESS_KEY"), SecretKey: os.Getenv("S3_SECRET_KEY"), SessionToken: os.Getenv("S3_SESSION_TOKEN"), ForcePathStyle: os.Getenv("S3_FORCE_PATH_STYLE") == "true"})
		if err != nil {
			log.Fatal(err)
		}
		if _, err = store.List(ctx, ""); err != nil {
			log.Fatal("S3 list failed; check credentials, bucket and region")
		}
		fmt.Println("PASS S3 list (read-only)")
	}
}
