// audit prints decrypted login history. Run only in a trusted terminal.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/joho/godotenv"
	"next-s3-uploader/pkg/audit"
	"next-s3-uploader/pkg/storage"
)

func run() error {
	envFile := flag.String("env", "../.env", "Environment file")
	date := flag.String("date", "", "Optional UTC date YYYY-MM-DD")
	flag.Parse()
	if err := godotenv.Load(*envFile); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("could not parse environment file")
	}
	if *date != "" {
		if _, err := time.Parse("2006-01-02", *date); err != nil {
			return fmt.Errorf("date must use YYYY-MM-DD")
		}
	}
	secret := os.Getenv("AUTH_AUDIT_ENCRYPTION_KEY")
	if _, err := audit.Encrypt(nil, secret); err != nil {
		return err
	}
	store, err := storage.New(context.Background(), storage.Config{Bucket: os.Getenv("S3_BUCKET"), Region: os.Getenv("S3_REGION"), Endpoint: os.Getenv("S3_ENDPOINT"), AccessKey: os.Getenv("S3_ACCESS_KEY"), SecretKey: os.Getenv("S3_SECRET_KEY"), SessionToken: os.Getenv("S3_SESSION_TOKEN"), ForcePathStyle: os.Getenv("S3_FORCE_PATH_STYLE") == "true"})
	if err != nil {
		return err
	}
	prefix := storage.AuditPrefix
	if *date != "" {
		prefix += *date + "/"
	}
	pages := s3.NewListObjectsV2Paginator(store.Client, &s3.ListObjectsV2Input{Bucket: &store.Bucket, Prefix: &prefix})
	records := []audit.Record{}
	for pages.HasMorePages() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		page, err := pages.NextPage(ctx)
		cancel()
		if err != nil {
			return fmt.Errorf("could not list audit objects")
		}
		for _, object := range page.Contents {
			key := aws.ToString(object.Key)
			if !strings.HasSuffix(key, ".json") || strings.Contains(key, "/_checks/") {
				continue
			}
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			out, err := store.Client.GetObject(ctx, &s3.GetObjectInput{Bucket: &store.Bucket, Key: object.Key})
			if err != nil {
				cancel()
				return fmt.Errorf("could not read audit object")
			}
			var envelope audit.Envelope
			err = json.NewDecoder(io.LimitReader(out.Body, 1<<20)).Decode(&envelope)
			out.Body.Close()
			cancel()
			if err != nil {
				return err
			}
			plain, err := audit.Decrypt(envelope, secret)
			if err != nil {
				return err
			}
			var record audit.Record
			if err = json.Unmarshal(plain, &record); err != nil {
				return err
			}
			records = append(records, record)
		}
	}
	sort.Slice(records, func(i, j int) bool { return records[i].Timestamp < records[j].Timestamp })
	encoder := json.NewEncoder(os.Stdout)
	encoder.SetIndent("", "  ")
	return encoder.Encode(records)
}
func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}
