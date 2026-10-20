package storage

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/aliyun/alibabacloud-oss-go-sdk-v2/oss"
	"github.com/aliyun/alibabacloud-oss-go-sdk-v2/oss/credentials"

	"poncis/backend/internal/biz/delivery"
)

func TestOSSConnectTimeoutDoesNotLimitResponseOrBodyTransfer(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Both the response headers and the body take longer than connection setup.
		time.Sleep(100 * time.Millisecond)
		w.WriteHeader(http.StatusOK)
		w.(http.Flusher).Flush()
		time.Sleep(100 * time.Millisecond)
		_, _ = io.WriteString(w, "original image")
	}))
	defer server.Close()
	cfg := isolatedOSSConfig()
	cfg.OSSEndpoint, cfg.ConnectTimeout = server.URL, 30*time.Millisecond
	// Trust only the isolated server while the adapter clones its transport.
	base := http.DefaultTransport
	trusted := base.(*http.Transport).Clone()
	trusted.TLSClientConfig = server.Client().Transport.(*http.Transport).TLSClientConfig.Clone()
	http.DefaultTransport = trusted
	store, err := NewOSS(cfg)
	http.DefaultTransport = base
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	result, err := store.client.GetObject(ctx, &oss.GetObjectRequest{Bucket: oss.Ptr(cfg.OSSBucket), Key: oss.Ptr("original.jpg")}, func(options *oss.Options) {
		options.RetryMaxAttempts = oss.Ptr(1)
	})
	if err != nil {
		t.Fatal("slow response headers were limited by the connection timeout", err)
	}
	defer result.Body.Close()
	body, err := io.ReadAll(result.Body)
	if err != nil || string(body) != "original image" {
		t.Fatal("slow body was limited by the connection timeout", string(body), err)
	}
}

func TestOSSConfiguredTimeoutBoundsTLSSetup(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	release := make(chan struct{})
	defer close(release)
	go func() {
		conn, err := listener.Accept()
		if err == nil {
			defer conn.Close()
			<-release
		}
	}()
	cfg := isolatedOSSConfig()
	cfg.OSSEndpoint, cfg.ConnectTimeout = "https://"+listener.Addr().String(), 30*time.Millisecond
	store, err := NewOSS(cfg)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	_, err = store.client.GetBucketInfo(ctx, &oss.GetBucketInfoRequest{Bucket: oss.Ptr(cfg.OSSBucket)}, func(options *oss.Options) {
		options.RetryMaxAttempts = oss.Ptr(1)
	})
	if err == nil || !strings.Contains(err.Error(), "TLS handshake timeout") {
		t.Fatal("SDK did not use the configured connection timeout", err)
	}
}

func TestOSSRejectsInvalidConnectionTimeout(t *testing.T) {
	for _, timeout := range []time.Duration{0, -time.Second} {
		cfg := isolatedOSSConfig()
		cfg.ConnectTimeout = timeout
		if _, err := NewOSS(cfg); err == nil {
			t.Fatal("invalid connection timeout silently accepted", timeout)
		}
	}
}

func TestOSSPutRequiresNeverVersionedBucketAndNoHiddenRetry(t *testing.T) {
	for _, status := range []string{"", "Enabled", "Suspended", "Unexpected", "wrong-name", "missing-name"} {
		t.Run("version-"+status, func(t *testing.T) {
			gets, puts := 0, 0
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("x-oss-request-id", "isolated-request")
				if r.Method == http.MethodGet && r.URL.Query().Has("bucketInfo") {
					gets++
					name, version := "isolated-bucket", status
					if status == "wrong-name" {
						name, version = "other-bucket", ""
					}
					if status == "missing-name" {
						name, version = "", ""
					}
					fmt.Fprintf(w, "<BucketInfo><Bucket><Name>%s</Name><Versioning>%s</Versioning></Bucket></BucketInfo>", name, version)
					return
				}
				if r.Method == http.MethodPut {
					puts++
					if r.Header.Get("x-oss-forbid-overwrite") != "true" {
						t.Error("object PUT omitted overwrite protection")
					}
					_, _ = io.Copy(io.Discard, r.Body)
					w.WriteHeader(http.StatusServiceUnavailable)
					_, _ = io.WriteString(w, "<Error><Code>ServiceUnavailable</Code><Message>synthetic</Message></Error>")
					return
				}
				t.Errorf("unexpected request %s %s", r.Method, r.URL)
				w.WriteHeader(http.StatusBadRequest)
			}))
			defer server.Close()
			cfg := oss.LoadDefaultConfig().WithRegion("cn-chengdu").WithEndpoint(server.URL).
				WithUsePathStyle(true).WithHttpClient(server.Client()).WithRetryMaxAttempts(3).
				WithCredentialsProvider(credentials.NewStaticCredentialsProvider("isolated", "isolated", ""))
			client := oss.NewClient(cfg)
			store := &OSSStore{cfg: Config{OSSBucket: "isolated-bucket"}, client: client, management: client}
			_, err := store.Put(context.Background(), delivery.ObjectRef{Path: "outputs/test.txt"}, bytes.NewReader([]byte("abc")), delivery.PutMetadata{Size: 3, Checksum: "synthetic", ContentType: "text/plain"})
			if err == nil || gets != 1 {
				t.Fatal("versioning gate was not checked", gets, puts, err)
			}
			if status == "" && puts != 1 {
				t.Fatal("SDK retried an uncertain object PUT", puts)
			}
			if status != "" && puts != 0 {
				t.Fatal("versioned bucket received a PUT", status, puts)
			}
		})
	}
}

func TestOSSPutUsesConfiguredBucketAndImmutablePath(t *testing.T) {
	gets, puts := 0, 0
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("x-oss-request-id", "isolated-request")
		if r.URL.Path != "/isolated-bucket/" && r.URL.Path != "/isolated-bucket/files/test.txt" {
			t.Errorf("request did not use configured bucket: %s", r.URL.Path)
		}
		if r.Method == http.MethodGet && r.URL.Query().Has("bucketInfo") {
			gets++
			_, _ = io.WriteString(w, "<BucketInfo><Bucket><Name>isolated-bucket</Name></Bucket></BucketInfo>")
			return
		}
		if r.Method == http.MethodPut {
			puts++
			if r.URL.Path != "/isolated-bucket/files/test.txt" || r.Header.Get("x-oss-forbid-overwrite") != "true" {
				t.Error("PUT did not retain the immutable path")
			}
			_, _ = io.Copy(io.Discard, r.Body)
			return
		}
		w.WriteHeader(http.StatusBadRequest)
	}))
	defer server.Close()
	cfg := oss.LoadDefaultConfig().WithRegion("cn-chengdu").WithEndpoint(server.URL).
		WithUsePathStyle(true).WithHttpClient(server.Client()).
		WithCredentialsProvider(credentials.NewStaticCredentialsProvider("isolated", "isolated", ""))
	client := oss.NewClient(cfg)
	store := &OSSStore{cfg: Config{OSSBucket: "isolated-bucket"}, client: client, management: client}
	_, err := store.Put(context.Background(), delivery.ObjectRef{Path: "files/test.txt"}, bytes.NewReader([]byte("abc")), delivery.PutMetadata{Size: 3, Checksum: "synthetic", ContentType: "text/plain"})
	if err != nil || gets != 1 || puts != 1 {
		t.Fatal("immutable object upload failed", gets, puts, err)
	}
}

func isolatedOSSConfig() Config {
	return Config{ConnectTimeout: 5 * time.Second, OSSRegion: "cn-chengdu", OSSEndpoint: "https://oss-cn-chengdu.aliyuncs.com", OSSBucket: "isolated-bucket", OSSKeyID: "isolated-key", OSSKeySecret: "isolated-secret"}
}

func TestOSSReadSigningUsesPublicOrCustomOrigin(t *testing.T) {
	for _, tc := range []struct {
		name, endpoint, domain, host string
	}{
		{"regional", "https://oss-cn-chengdu.aliyuncs.com", "", "isolated-bucket.oss-cn-chengdu.aliyuncs.com"},
		{"internal becomes public", "https://oss-cn-chengdu-internal.aliyuncs.com", "", "isolated-bucket.oss-cn-chengdu.aliyuncs.com"},
		{"explicit acceleration", "https://oss-accelerate.aliyuncs.com", "", "isolated-bucket.oss-accelerate.aliyuncs.com"},
		{"custom domain", "https://oss-cn-chengdu.aliyuncs.com", "https://images.example.test", "images.example.test"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := isolatedOSSConfig()
			cfg.OSSEndpoint, cfg.StorageDomain = tc.endpoint, tc.domain
			cfg.OSSCoverStyle = "cover"
			store, err := NewOSS(cfg)
			if err != nil {
				t.Fatal(err)
			}
			signed, err := store.SignRead(context.Background(), delivery.ObjectRef{Path: "files/原稿.jpg"}, delivery.ReadOptions{TTL: time.Minute, Cover: true})
			if err != nil {
				t.Fatal(err)
			}
			u, err := url.Parse(signed.URL)
			if err != nil || u.Host != tc.host || u.Path != "/files/原稿.jpg" || u.Query().Has("versionId") || u.Query().Get("x-oss-process") != "style/cover" {
				t.Fatalf("signed read lost its public origin, path or style: %v", err)
			}
		})
	}
}

func TestOSSRejectsNonOriginConfigurationAndCancelledCDNRead(t *testing.T) {
	for _, field := range []string{"endpoint", "domain"} {
		for _, suffix := range []string{"/not-an-origin", "#fragment"} {
			cfg := isolatedOSSConfig()
			if field == "endpoint" {
				cfg.OSSEndpoint += suffix
			} else {
				cfg.StorageDomain = "https://images.example.test" + suffix
			}
			if _, err := NewOSS(cfg); err == nil {
				t.Fatalf("accepted %s with %s", field, suffix)
			}
		}
	}
	cfg := isolatedOSSConfig()
	cfg.StorageDomain, cfg.OSSViaCDN, cfg.CDNKey = "https://images.example.test", true, "isolated-cdn-key"
	store, err := NewOSS(cfg)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := store.SignRead(ctx, delivery.ObjectRef{Path: "original.jpg"}, delivery.ReadOptions{TTL: time.Minute}); !errors.Is(err, context.Canceled) {
		t.Fatalf("CDN signing ignored cancellation: %v", err)
	}
}

func TestOSSCoverIntentUsesOnlyTheAdaptersConfiguredStyle(t *testing.T) {
	for _, cdn := range []bool{false, true} {
		for _, style := range []string{"", "full-page-preview"} {
			cfg := isolatedOSSConfig()
			cfg.OSSCoverStyle = style
			if cdn {
				cfg.StorageDomain, cfg.OSSViaCDN, cfg.CDNKey = "https://images.example.test", true, "isolated-cdn-key"
			}
			store, err := NewOSS(cfg)
			if err != nil {
				t.Fatal(err)
			}
			for _, cover := range []bool{false, true} {
				signed, err := store.SignRead(context.Background(), delivery.ObjectRef{Path: "files/原稿.jpg"}, delivery.ReadOptions{TTL: time.Minute, Cover: cover, DownloadName: "原稿.jpg"})
				if err != nil {
					t.Fatal(err)
				}
				u, err := url.Parse(signed.URL)
				if err != nil {
					t.Fatal(err)
				}
				expected := ""
				if cover && style != "" {
					expected = "style/" + style
				}
				if actual := u.Query().Get("x-oss-process"); actual != expected || u.Query().Get("response-content-disposition") == "" {
					t.Fatalf("cdn=%v cover=%v configured style=%q: process=%q expected=%q", cdn, cover, style, actual, expected)
				}
			}
		}
	}
}
