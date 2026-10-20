package storage

import (
	"context"
	"crypto/md5" // Alibaba CDN type-C compatibility; never used for content integrity.
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/aliyun/alibabacloud-oss-go-sdk-v2/oss"
	"github.com/aliyun/alibabacloud-oss-go-sdk-v2/oss/credentials"

	"poncis/backend/internal/biz"
	"poncis/backend/internal/biz/delivery"
)

type OSSStore struct {
	cfg    Config
	client *oss.Client
	signer *oss.Client
	// management uses the regional endpoint for bucket operations when data transfers use acceleration.
	management *oss.Client
}

// NewOSS builds the object client, its signing client and the bucket-management client.
func NewOSS(cfg Config) (*OSSStore, error) {
	if cfg.OSSRegion == "" || cfg.OSSEndpoint == "" || cfg.OSSBucket == "" || cfg.OSSKeyID == "" || cfg.OSSKeySecret == "" {
		return nil, &biz.Error{Code: biz.CodeUnavailable, Message: "OSS configuration incomplete"}
	}
	endpoint, err := url.Parse(cfg.OSSEndpoint)
	if err != nil || endpoint.Scheme != "https" || endpoint.Host == "" || endpoint.User != nil || endpoint.RawQuery != "" || endpoint.Fragment != "" || strings.Trim(endpoint.Path, "/") != "" {
		return nil, &biz.Error{Code: biz.CodeInvalid, Message: "OSS_ENDPOINT must use HTTPS"}
	}
	if cfg.ConnectTimeout <= 0 {
		return nil, &biz.Error{Code: biz.CodeInvalid, Message: "Storage connection timeout must be positive"}
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.DialContext = (&net.Dialer{Timeout: cfg.ConnectTimeout}).DialContext
	transport.TLSHandshakeTimeout = cfg.ConnectTimeout
	creds := credentials.NewStaticCredentialsProvider(cfg.OSSKeyID, cfg.OSSKeySecret, cfg.OSSToken)
	// A custom client bypasses the SDK's independent read/write timeout. The caller's
	// context owns response and transfer duration; only connection setup is bounded here.
	sdk := oss.LoadDefaultConfig().WithRegion(cfg.OSSRegion).WithEndpoint(cfg.OSSEndpoint).WithCredentialsProvider(creds).WithHttpClient(&http.Client{Transport: transport})
	s := &OSSStore{cfg: cfg, client: oss.NewClient(sdk)}
	s.signer, s.management = s.client, s.client
	signCfg := sdk.Copy()
	if cfg.StorageDomain != "" {
		domain, e := url.Parse(cfg.StorageDomain)
		if e != nil || domain.Scheme != "https" || domain.Host == "" || domain.User != nil || domain.RawQuery != "" || domain.Fragment != "" || strings.Trim(domain.Path, "/") != "" {
			return nil, &biz.Error{Code: biz.CodeInvalid, Message: "STORAGE_DOMAIN must be an HTTPS origin"}
		}
		signCfg.Endpoint = oss.Ptr(strings.TrimSuffix(cfg.StorageDomain, "/"))
		signCfg.UseCName = oss.Ptr(true)
		s.signer = oss.NewClient(&signCfg)
	} else if strings.Contains(endpoint.Host, "-internal.") {
		signCfg.Endpoint = oss.Ptr("https://oss-" + cfg.OSSRegion + ".aliyuncs.com")
		s.signer = oss.NewClient(&signCfg)
	}
	if cfg.OSSViaCDN && (cfg.StorageDomain == "" || cfg.CDNKey == "") {
		return nil, &biz.Error{Code: biz.CodeInvalid, Message: "CDN signing requires domain and type-C key"}
	}
	// The accelerate endpoints carry object traffic only; bucket management such as GetBucketInfo is
	// served from the regional endpoint. Same credentials, different endpoint.
	managementCfg := sdk.Copy()
	if host := endpoint.Hostname(); strings.EqualFold(host, "oss-accelerate.aliyuncs.com") || strings.EqualFold(host, "oss-accelerate-overseas.aliyuncs.com") {
		managementCfg.Endpoint = oss.Ptr("https://oss-" + cfg.OSSRegion + ".aliyuncs.com")
		s.management = oss.NewClient(&managementCfg)
	}
	return s, nil
}

// Put uploads one object with its declared size, content type and checksum, and the store refuses to
// overwrite an existing object.
func (s *OSSStore) Put(ctx context.Context, ref delivery.ObjectRef, body io.Reader, meta delivery.PutMetadata) (delivery.ObjectMetadata, error) {
	information, err := s.management.GetBucketInfo(ctx, &oss.GetBucketInfoRequest{Bucket: oss.Ptr(s.cfg.OSSBucket)})
	if err != nil {
		return delivery.ObjectMetadata{}, err
	}
	if oss.ToString(information.BucketInfo.Name) != s.cfg.OSSBucket {
		return delivery.ObjectMetadata{}, &biz.Error{Code: biz.CodeUnavailable, Message: "Object storage bucket information is incomplete"}
	}
	if oss.ToString(information.BucketInfo.Versioning) != "" {
		return delivery.ObjectMetadata{}, &biz.Error{Code: biz.CodeConflict, Message: "Object storage requires an unversioned bucket"}
	}
	// An uncertain PUT is reconciled by the caller; do not hide another upload in SDK retries.
	_, e := s.client.PutObject(ctx, &oss.PutObjectRequest{Bucket: oss.Ptr(s.cfg.OSSBucket), Key: oss.Ptr(ref.Path), Body: body, ContentLength: oss.Ptr(meta.Size), ContentType: oss.Ptr(meta.ContentType), Metadata: map[string]string{"sha256": meta.Checksum}, ForbidOverwrite: oss.Ptr("true")}, func(options *oss.Options) { options.RetryMaxAttempts = oss.Ptr(1) })
	if e != nil {
		return delivery.ObjectMetadata{}, e
	}
	return delivery.ObjectMetadata{Size: meta.Size, ContentType: meta.ContentType, Checksum: meta.Checksum}, nil
}

func (s *OSSStore) Open(ctx context.Context, ref delivery.ObjectRef) (io.ReadCloser, error) {
	r, e := s.client.GetObject(ctx, &oss.GetObjectRequest{Bucket: oss.Ptr(s.cfg.OSSBucket), Key: oss.Ptr(ref.Path)})
	if e != nil {
		return nil, objectError(e)
	}
	return r.Body, nil
}

func (s *OSSStore) Stat(ctx context.Context, ref delivery.ObjectRef) (delivery.ObjectMetadata, error) {
	r, e := s.client.HeadObject(ctx, &oss.HeadObjectRequest{Bucket: oss.Ptr(s.cfg.OSSBucket), Key: oss.Ptr(ref.Path)})
	if e != nil {
		return delivery.ObjectMetadata{}, objectError(e)
	}
	return delivery.ObjectMetadata{Size: r.ContentLength, ContentType: oss.ToString(r.ContentType), Checksum: r.Metadata["sha256"]}, nil
}

// objectError reports an absent object as the delivery port's own missing-object answer.
func objectError(err error) error {
	var service *oss.ServiceError
	if errors.As(err, &service) && (service.Code == "NoSuchKey" || (service.StatusCode == 404 && service.Code == "NotFound")) {
		return delivery.ErrObjectMissing
	}
	return err
}

// SignRead issues a short-lived read URL, either as a plain presigned URL or through the configured
// CDN domain with type-C signing.
func (s *OSSStore) SignRead(ctx context.Context, ref delivery.ObjectRef, opt delivery.ReadOptions) (delivery.SignedURL, error) {
	if err := ctx.Err(); err != nil {
		return delivery.SignedURL{}, err
	}
	if opt.TTL <= 0 || opt.TTL > time.Hour {
		return delivery.SignedURL{}, &biz.Error{Code: biz.CodeInvalid, Message: "Invalid URL TTL"}
	}
	if s.cfg.OSSViaCDN {
		u, _ := url.Parse(s.cfg.StorageDomain)
		u.Path = "/" + ref.Path
		expires := time.Now().UTC().Add(opt.TTL)
		hexTime := fmt.Sprintf("%x", expires.Unix())
		sum := md5.Sum([]byte(s.cfg.CDNKey + u.EscapedPath() + hexTime))
		encodedPath := u.EscapedPath()
		u.RawPath = fmt.Sprintf("/%x/%s%s", sum, hexTime, encodedPath)
		decoded, _ := url.PathUnescape(u.RawPath)
		u.Path = decoded
		q := u.Query()
		if opt.Cover && s.cfg.OSSCoverStyle != "" {
			q.Set("x-oss-process", "style/"+s.cfg.OSSCoverStyle)
		}
		if opt.DownloadName != "" {
			q.Set("response-content-disposition", mime.FormatMediaType("attachment", map[string]string{"filename": opt.DownloadName}))
		}
		u.RawQuery = q.Encode()
		return delivery.SignedURL{URL: u.String(), ExpiresAt: expires}, nil
	}
	r := &oss.GetObjectRequest{Bucket: oss.Ptr(s.cfg.OSSBucket), Key: oss.Ptr(ref.Path)}
	if opt.Cover && s.cfg.OSSCoverStyle != "" {
		r.Process = oss.Ptr("style/" + s.cfg.OSSCoverStyle)
	}
	if opt.DownloadName != "" {
		r.ResponseContentDisposition = oss.Ptr(mime.FormatMediaType("attachment", map[string]string{"filename": opt.DownloadName}))
	}
	signed, err := s.signer.Presign(ctx, r, func(o *oss.PresignOptions) { o.Expires = opt.TTL })
	if err != nil {
		return delivery.SignedURL{}, err
	}
	return delivery.SignedURL{URL: signed.URL, ExpiresAt: signed.Expiration}, nil
}

// Check proves the bucket answers and optionally that the configured probe object is readable.
func (s *OSSStore) Check(ctx context.Context) error {
	// Bucket management never runs on an accelerate endpoint.
	if _, err := s.management.GetBucketInfo(ctx, &oss.GetBucketInfoRequest{Bucket: oss.Ptr(s.cfg.OSSBucket)}); err != nil {
		return err
	}
	if s.cfg.ProbeKey != "" {
		_, err := s.Stat(ctx, delivery.ObjectRef{Path: s.cfg.ProbeKey})
		return err
	}
	return nil
}

func (s *OSSStore) Delete(ctx context.Context, ref delivery.ObjectRef) error {
	_, err := s.client.DeleteObject(ctx, &oss.DeleteObjectRequest{Bucket: oss.Ptr(s.cfg.OSSBucket), Key: oss.Ptr(ref.Path)})
	return err
}
