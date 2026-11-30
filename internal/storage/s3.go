package storage

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/url"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/feature/s3/manager"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/smithy-go"
)

// S3Config is operator-controlled. Secrets belong outside the registry's artifacts.
type S3Config struct {
	Endpoint     string `json:"endpoint"`
	Region       string `json:"region"`
	Bucket       string `json:"bucket"`
	Prefix       string `json:"prefix"`
	AccessKey    string `json:"access_key"`
	SecretKey    string `json:"secret_key"`
	SessionToken string `json:"session_token"`
	AllowHTTP    bool   `json:"allow_http"`
}
type S3 struct {
	client         *s3.Client
	bucket, prefix string
}

func NewS3(ctx context.Context, c S3Config) (*S3, error) {
	if c.Bucket == "" {
		return nil, errors.New("S3 bucket required")
	}
	if c.Region == "" {
		c.Region = "us-east-1"
	}
	if c.Endpoint != "" {
		u, err := url.Parse(c.Endpoint)
		if err != nil || u.Host == "" || (u.Scheme != "https" && !(u.Scheme == "http" && c.AllowHTTP)) {
			return nil, errors.New("S3 endpoint must use HTTPS; allow_http is only for explicit local development")
		}
	}
	opts := []func(*config.LoadOptions) error{config.WithRegion(c.Region), config.WithRetryMaxAttempts(4)}
	if c.AccessKey != "" {
		opts = append(opts, config.WithCredentialsProvider(credentials.NewStaticCredentialsProvider(c.AccessKey, c.SecretKey, c.SessionToken)))
	}
	cfg, err := config.LoadDefaultConfig(ctx, opts...)
	if err != nil {
		return nil, err
	}
	client := s3.NewFromConfig(cfg, func(o *s3.Options) {
		o.ResponseChecksumValidation = aws.ResponseChecksumValidationWhenRequired
		o.RequestChecksumCalculation = aws.RequestChecksumCalculationWhenRequired
		o.UsePathStyle = c.Endpoint != ""
		if c.Endpoint != "" {
			o.BaseEndpoint = aws.String(c.Endpoint)
		}
	})
	return &S3{client: client, bucket: c.Bucket, prefix: strings.Trim(c.Prefix, "/")}, nil
}
func (s *S3) key(key string) string {
	if s.prefix != "" {
		return s.prefix + "/" + key
	}
	return key
}
func (s *S3) Open(ctx context.Context, key string) (io.ReadCloser, error) {
	out, err := s.client.GetObject(ctx, &s3.GetObjectInput{Bucket: &s.bucket, Key: aws.String(s.key(key))})
	if err != nil {
		return nil, err
	}
	return out.Body, nil
}
func (s *S3) Verify(ctx context.Context, key, digest string, size int64) error {
	body, err := s.Open(ctx, key)
	if err != nil {
		return err
	}
	defer body.Close()
	h := sha256.New()
	n, err := io.Copy(h, io.LimitReader(body, size+1))
	if err != nil {
		return err
	}
	if n != size || "sha256:"+hex.EncodeToString(h.Sum(nil)) != digest {
		return errors.New("S3 read-back integrity failure")
	}
	return nil
}
func (s *S3) Put(ctx context.Context, key string, src io.ReadSeeker, size int64, digest string) error {
	if _, err := src.Seek(0, io.SeekStart); err != nil {
		return err
	}
	h := sha256.New()
	n, err := io.Copy(h, io.LimitReader(src, size+1))
	if err != nil {
		return err
	}
	if n != size || "sha256:"+hex.EncodeToString(h.Sum(nil)) != digest {
		return errors.New("S3 source integrity mismatch")
	}
	if _, err := src.Seek(0, io.SeekStart); err != nil {
		return err
	}

	_, err = s.client.HeadObject(ctx, &s3.HeadObjectInput{Bucket: &s.bucket, Key: aws.String(s.key(key))})
	if err == nil {
		return s.Verify(ctx, key, digest, size)
	}
	var api smithy.APIError
	if !errors.As(err, &api) || (api.ErrorCode() != "NotFound" && api.ErrorCode() != "NoSuchKey") {
		return fmt.Errorf("S3 head: %w", err)
	}
	uploader := manager.NewUploader(s.client, func(u *manager.Uploader) { u.PartSize = 16 << 20; u.Concurrency = 2; u.LeavePartsOnError = false })
	_, err = uploader.Upload(ctx, &s3.PutObjectInput{Bucket: &s.bucket, Key: aws.String(s.key(key)), Body: src, ContentLength: &size, Metadata: map[string]string{"sha256": strings.TrimPrefix(digest, "sha256:")}})
	if err != nil {
		return err
	}
	return s.Verify(ctx, key, digest, size)
}
func (s *S3) PutBytes(ctx context.Context, key string, data []byte) error {
	sum := sha256.Sum256(data)
	return s.Put(ctx, key, bytes.NewReader(data), int64(len(data)), "sha256:"+hex.EncodeToString(sum[:]))
}
