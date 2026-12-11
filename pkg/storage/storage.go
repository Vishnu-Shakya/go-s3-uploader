// Package storage provides S3-compatible listing, signing and multipart uploads.
package storage

import (
	"context"
	"errors"
	"io"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
)

const AuditPrefix = "uploads/.auth-events/"

type Config struct {
	Bucket, Region, Endpoint, AccessKey, SecretKey, SessionToken string
	ForcePathStyle                                               bool
}
type Store struct {
	Client *s3.Client
	Signer *s3.PresignClient
	Bucket string
}

func New(ctx context.Context, c Config) (*Store, error) {
	if c.Bucket == "" || c.Region == "" {
		return nil, errors.New("S3_BUCKET and S3_REGION are required")
	}
	opts := []func(*config.LoadOptions) error{config.WithRegion(c.Region), config.WithRetryMaxAttempts(3)}
	if c.AccessKey != "" || c.SecretKey != "" {
		if c.AccessKey == "" || c.SecretKey == "" {
			return nil, errors.New("both S3_ACCESS_KEY and S3_SECRET_KEY are required")
		}
		opts = append(opts, config.WithCredentialsProvider(credentials.NewStaticCredentialsProvider(c.AccessKey, c.SecretKey, c.SessionToken)))
	}
	cfg, err := config.LoadDefaultConfig(ctx, opts...)
	if err != nil {
		return nil, err
	}
	client := s3.NewFromConfig(cfg, func(o *s3.Options) {
		o.UsePathStyle = c.ForcePathStyle
		if c.Endpoint != "" {
			o.BaseEndpoint = aws.String(c.Endpoint)
		}
		o.RequestChecksumCalculation = aws.RequestChecksumCalculationWhenRequired
		o.ResponseChecksumValidation = aws.ResponseChecksumValidationWhenRequired
	})
	return &Store{client, s3.NewPresignClient(client), c.Bucket}, nil
}

func IsSharedKey(key string) bool {
	if key == "" || len(key) > 1024 || strings.HasPrefix(key, "/") || strings.ContainsAny(key, "\\\x00\r\n") || key == strings.TrimSuffix(AuditPrefix, "/") || strings.HasPrefix(key, AuditPrefix) {
		return false
	}
	for _, part := range strings.Split(key, "/") {
		if part == "." || part == ".." {
			return false
		}
	}
	return true
}

type File struct {
	Key          string     `json:"key"`
	Size         int64      `json:"size"`
	LastModified *time.Time `json:"lastModified"`
}
type Page struct {
	Files     []File  `json:"files"`
	NextToken *string `json:"nextToken"`
}

func (s *Store) List(ctx context.Context, token string) (Page, error) {
	in := &s3.ListObjectsV2Input{Bucket: &s.Bucket, MaxKeys: aws.Int32(100)}
	if token != "" {
		in.ContinuationToken = &token
	}
	out, err := s.Client.ListObjectsV2(ctx, in)
	if err != nil {
		return Page{}, err
	}
	page := Page{Files: []File{}, NextToken: out.NextContinuationToken}
	for _, o := range out.Contents {
		k := aws.ToString(o.Key)
		if IsSharedKey(k) && !strings.HasSuffix(k, "/") {
			page.Files = append(page.Files, File{k, aws.ToInt64(o.Size), o.LastModified})
		}
	}
	return page, nil
}

type SignedURL struct {
	Key       string `json:"key"`
	PutURL    string `json:"presignedPutUrl,omitempty"`
	ObjectURL string `json:"s3ObjectUrl"`
}

func (s *Store) SignUpload(ctx context.Context, key string, private bool) (SignedURL, error) {
	out, err := s.Signer.PresignPutObject(ctx, &s3.PutObjectInput{Bucket: &s.Bucket, Key: &key}, s3.WithPresignExpires(time.Hour))
	if err != nil {
		return SignedURL{}, err
	}
	read := strings.SplitN(out.URL, "?", 2)[0]
	if private {
		read, err = s.ReadURL(ctx, key, "application/octet-stream", true)
	}
	return SignedURL{key, out.URL, read}, err
}
func (s *Store) ReadURL(ctx context.Context, key, contentType string, download bool) (string, error) {
	disposition := "inline"
	if download {
		disposition = "attachment"
	}
	out, err := s.Signer.PresignGetObject(ctx, &s3.GetObjectInput{Bucket: &s.Bucket, Key: &key, ResponseContentType: &contentType, ResponseContentDisposition: &disposition}, s3.WithPresignExpires(15*time.Minute))
	if err != nil {
		return "", err
	}
	return out.URL, nil
}
func (s *Store) WriteJSON(ctx context.Context, key string, body io.Reader) error {
	_, err := s.Client.PutObject(ctx, &s3.PutObjectInput{Bucket: &s.Bucket, Key: &key, Body: body, ContentType: aws.String("application/json; charset=utf-8"), CacheControl: aws.String("no-store")})
	return err
}
func (s *Store) StartMultipart(ctx context.Context, key, contentType string) (string, error) {
	out, err := s.Client.CreateMultipartUpload(ctx, &s3.CreateMultipartUploadInput{Bucket: &s.Bucket, Key: &key, ContentType: &contentType})
	if err != nil {
		return "", err
	}
	return aws.ToString(out.UploadId), nil
}
func (s *Store) PartURL(ctx context.Context, key, id string, part int32) (string, error) {
	out, err := s.Signer.PresignUploadPart(ctx, &s3.UploadPartInput{Bucket: &s.Bucket, Key: &key, UploadId: &id, PartNumber: &part}, s3.WithPresignExpires(time.Hour))
	if err != nil {
		return "", err
	}
	return out.URL, nil
}
func (s *Store) CompleteMultipart(ctx context.Context, key, id string, parts []types.CompletedPart) error {
	_, err := s.Client.CompleteMultipartUpload(ctx, &s3.CompleteMultipartUploadInput{Bucket: &s.Bucket, Key: &key, UploadId: &id, MultipartUpload: &types.CompletedMultipartUpload{Parts: parts}})
	return err
}
func (s *Store) AbortMultipart(ctx context.Context, key, id string) error {
	_, err := s.Client.AbortMultipartUpload(ctx, &s3.AbortMultipartUploadInput{Bucket: &s.Bucket, Key: &key, UploadId: &id})
	return err
}
