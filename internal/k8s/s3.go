package k8s

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"

	"github.com/dapenginfo/server-panel-v4/internal/objstore"
)

// s3Target is an S3-compatible bucket (AWS S3, MinIO, Aliyun OSS, Tencent
// COS ...) addressed path-style or virtual-hosted. The client itself lives in
// objstore, shared with the backup center's offsite copies.
type s3Target struct {
	Endpoint  string // https://s3.example.com
	Region    string
	Bucket    string
	Prefix    string
	AccessKey string
	SecretKey string
	PathStyle bool
	client    *http.Client
}

const s3PartSize = objstore.PartSize

func (t s3Target) store() objstore.S3 {
	return objstore.S3{Endpoint: t.Endpoint, Region: t.Region, Bucket: t.Bucket, Prefix: t.Prefix, AccessKey: t.AccessKey, SecretKey: t.SecretKey, PathStyle: t.PathStyle, Client: t.client}
}

func (t s3Target) objectURL(key string, query url.Values) (*url.URL, error) {
	address, err := t.store().ObjectURL(key, query)
	if errors.Is(err, objstore.ErrInvalid) {
		return nil, fmt.Errorf("%w: invalid S3 endpoint", ErrInvalid)
	}
	return address, err
}

func (t s3Target) create(ctx context.Context, name string) (io.WriteCloser, error) {
	return t.store().Create(ctx, name)
}

func (t s3Target) open(ctx context.Context, name string) (io.ReadCloser, error) {
	return t.store().Open(ctx, name)
}

func (t s3Target) remove(ctx context.Context, name string) error {
	return t.store().Remove(ctx, name)
}

func (t s3Target) check(ctx context.Context) error { return t.store().Check(ctx) }
