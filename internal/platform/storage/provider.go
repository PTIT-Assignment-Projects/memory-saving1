// Package storage định nghĩa StorageProvider (S3-compatible) và Storage Router chọn provider theo hạn mức.
package storage

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"

	"kyuc/internal/platform/config"
)

type ObjectInfo struct {
	Size        int64
	ContentType string
}

// Provider là trừu tượng tối thiểu cho object storage. Ảnh gốc bất biến, key theo SHA-256.
type Provider interface {
	Name() string
	Bucket() string
	Origin() string
	PresignPut(ctx context.Context, key, contentType string, expires time.Duration) (string, error)
	PresignGet(ctx context.Context, key string, expires time.Duration) (string, error)
	Head(ctx context.Context, key string) (ObjectInfo, error)
	Get(ctx context.Context, key string) (io.ReadCloser, error)
	Put(ctx context.Context, key string, r io.Reader, size int64, contentType string) error
	Delete(ctx context.Context, key string) error
}

type S3Config struct {
	Name             string
	Endpoint         string
	Region           string
	Bucket           string
	AccessKey        string
	SecretKey        string
	PathStyle        bool
	AutoCreateBucket bool
}

type S3Provider struct {
	name   string
	bucket string
	origin string
	client *minio.Client
}

// NewS3 tạo provider cho B2, R2 hoặc MinIO/RustFS (cùng giao thức S3).
func NewS3(ctx context.Context, cfg S3Config) (*S3Provider, error) {
	if cfg.Name == "" {
		return nil, errors.New("storage: provider name is required")
	}
	if cfg.Bucket == "" {
		return nil, fmt.Errorf("storage %s: bucket is required", cfg.Name)
	}
	if cfg.Endpoint == "" {
		return nil, fmt.Errorf("storage %s: endpoint is required", cfg.Name)
	}
	if cfg.AccessKey == "" || cfg.SecretKey == "" {
		return nil, fmt.Errorf("storage %s: credentials are required", cfg.Name)
	}
	raw := strings.TrimSpace(cfg.Endpoint)
	secure := true
	host := raw
	origin := raw
	if strings.Contains(raw, "://") {
		u, err := url.Parse(raw)
		if err != nil || u.Host == "" {
			return nil, fmt.Errorf("storage %s: invalid endpoint %q", cfg.Name, cfg.Endpoint)
		}
		secure = u.Scheme != "http"
		host = u.Host
		origin = u.Scheme + "://" + u.Host
	} else {
		origin = "https://" + host
	}
	lookup := minio.BucketLookupAuto
	if cfg.PathStyle {
		lookup = minio.BucketLookupPath
	}
	client, err := minio.New(host, &minio.Options{
		Creds:        credentials.NewStaticV4(cfg.AccessKey, cfg.SecretKey, ""),
		Secure:       secure,
		Region:       cfg.Region,
		BucketLookup: lookup,
	})
	if err != nil {
		return nil, fmt.Errorf("storage %s: create client: %w", cfg.Name, err)
	}
	if cfg.AutoCreateBucket {
		exists, err := client.BucketExists(ctx, cfg.Bucket)
		if err != nil {
			return nil, fmt.Errorf("storage %s: check bucket: %w", cfg.Name, err)
		}
		if !exists {
			if err := client.MakeBucket(ctx, cfg.Bucket, minio.MakeBucketOptions{Region: cfg.Region}); err != nil {
				return nil, fmt.Errorf("storage %s: create bucket %q: %w", cfg.Name, cfg.Bucket, err)
			}
		}
	}
	return &S3Provider{name: cfg.Name, bucket: cfg.Bucket, origin: origin, client: client}, nil
}

func (p *S3Provider) Name() string   { return p.name }
func (p *S3Provider) Bucket() string { return p.bucket }
func (p *S3Provider) Origin() string { return p.origin }

// PresignPut ký cả Content-Type để client bắt buộc gửi đúng header khi PUT.
func (p *S3Provider) PresignPut(ctx context.Context, key, contentType string, expires time.Duration) (string, error) {
	headers := http.Header{"Content-Type": []string{contentType}}
	u, err := p.client.PresignHeader(ctx, http.MethodPut, p.bucket, key, expires, nil, headers)
	if err != nil {
		return "", fmt.Errorf("storage %s: presign put: %w", p.name, err)
	}
	return u.String(), nil
}

func (p *S3Provider) PresignGet(ctx context.Context, key string, expires time.Duration) (string, error) {
	u, err := p.client.PresignedGetObject(ctx, p.bucket, key, expires, nil)
	if err != nil {
		return "", fmt.Errorf("storage %s: presign get: %w", p.name, err)
	}
	return u.String(), nil
}

func (p *S3Provider) Head(ctx context.Context, key string) (ObjectInfo, error) {
	info, err := p.client.StatObject(ctx, p.bucket, key, minio.GetObjectOptions{})
	if err != nil {
		return ObjectInfo{}, err
	}
	return ObjectInfo{Size: info.Size, ContentType: info.ContentType}, nil
}

func (p *S3Provider) Get(ctx context.Context, key string) (io.ReadCloser, error) {
	obj, err := p.client.GetObject(ctx, p.bucket, key, minio.GetObjectOptions{})
	if err != nil {
		return nil, err
	}
	return obj, nil
}

func (p *S3Provider) Put(ctx context.Context, key string, r io.Reader, size int64, contentType string) error {
	_, err := p.client.PutObject(ctx, p.bucket, key, r, size, minio.PutObjectOptions{ContentType: contentType})
	return err
}

func (p *S3Provider) Delete(ctx context.Context, key string) error {
	return p.client.RemoveObject(ctx, p.bucket, key, minio.RemoveObjectOptions{})
}

// ConfigFromEnv đọc cấu hình provider từ các biến KYUC_<PREFIX>_*.
// Trả về ok=false nếu chưa cấu hình credential (provider bị bỏ qua).
func ConfigFromEnv(r *config.Reader, prefix string) (S3Config, bool) {
	up := strings.ToUpper(prefix)
	name := strings.ToLower(prefix)
	accessKey := r.String("KYUC_"+up+"_ACCESS_KEY_ID", "")
	secretKey := r.String("KYUC_"+up+"_SECRET_ACCESS_KEY", "")
	if accessKey == "" || secretKey == "" {
		return S3Config{}, false
	}
	endpoint := r.Required("KYUC_" + up + "_ENDPOINT")
	bucket := r.Required("KYUC_" + up + "_BUCKET")
	cfg := S3Config{
		Name:             name,
		Endpoint:         endpoint,
		Region:           r.String("KYUC_"+up+"_REGION", ""),
		Bucket:           bucket,
		AccessKey:        accessKey,
		SecretKey:        secretKey,
		PathStyle:        r.Bool("KYUC_"+up+"_PATH_STYLE", true),
		AutoCreateBucket: r.Bool("KYUC_"+up+"_AUTO_CREATE_BUCKET", false),
	}
	return cfg, true
}
