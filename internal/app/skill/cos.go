package skill

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"time"

	cos "github.com/tencentyun/cos-go-sdk-v5"
)

type Tencent struct {
	client    *cos.Client
	transport *http.Transport
}

func NewCOS(bucket, region, id, key string) (*Tencent, error) {
	valid := regexp.MustCompile("^[a-z0-9][a-z0-9-]+$")
	if !valid.MatchString(bucket) || !valid.MatchString(region) || id == "" || key == "" {
		return nil, errors.New("cos requires bucket, region and credentials")
	}
	endpoint := &url.URL{Scheme: "https", Host: bucket + ".cos." + region + ".myqcloud.com"}
	tr := &http.Transport{Proxy: http.ProxyFromEnvironment, IdleConnTimeout: 90 * time.Second}
	h := &http.Client{Timeout: 20 * time.Second, Transport: &cos.AuthorizationTransport{SecretID: id, SecretKey: key, Transport: tr}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	return &Tencent{cos.NewClient(&cos.BaseURL{BucketURL: endpoint}, h), tr}, nil
}
func (t *Tencent) Close() { t.transport.CloseIdleConnections() }
func (t *Tencent) Upload(ctx context.Context, key string, b []byte) error {
	_, err := t.client.Object.Put(ctx, key, bytes.NewReader(b), &cos.ObjectPutOptions{ObjectPutHeaderOptions: &cos.ObjectPutHeaderOptions{ContentType: "application/octet-stream"}})
	return err
}
func (t *Tencent) Read(ctx context.Context, key string) ([]byte, error) {
	r, err := t.client.Object.Get(ctx, key, nil)
	if err != nil {
		return nil, err
	}
	defer r.Body.Close()
	data, err := io.ReadAll(io.LimitReader(r.Body, MaxBytes+1))
	if len(data) > MaxBytes {
		return nil, errors.New("oversize object")
	}
	return data, err
}
func (t *Tencent) GetURL(ctx context.Context, key string, ttl time.Duration) (string, error) {
	u, err := t.client.Object.GetPresignedURL2(ctx, http.MethodGet, key, ttl, nil)
	if err != nil {
		return "", err
	}
	return u.String(), nil
}
func (t *Tencent) Delete(ctx context.Context, key string) error {
	_, err := t.client.Object.Delete(ctx, key)
	return err
}
