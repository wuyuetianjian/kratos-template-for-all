package knowledge

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strings"

	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"
	"github.com/minio/minio-go/v7/pkg/s3utils"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/conf"
)

type minioStore struct {
	client     *minio.Client
	transport  *http.Transport
	bucket, id string
}

func newMinIO(cfg *conf.KnowledgeGateway) (*minioStore, error) {
	endpoint := cfg.GetObjectEndpoint()
	u, err := url.Parse("//" + endpoint)
	if err != nil || u.Hostname() == "" || u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" {
		return nil, errors.New("object_endpoint must be a host or host:port with no scheme or path")
	}
	if len(cfg.GetObjectCidrs()) == 0 {
		return nil, errors.New("object_cidrs must contain the allowed MinIO addresses")
	}
	if s3utils.CheckValidBucketName(cfg.GetBucket()) != nil {
		return nil, errors.New("bucket must be a valid MinIO bucket name")
	}
	if cfg.GetStorageAccessKey() == "" || cfg.GetStorageSecretKey() == "" {
		return nil, errors.New("both MinIO access key and secret key are required")
	}
	var ranges []netip.Prefix
	for _, value := range cfg.GetObjectCidrs() {
		cidr, err := netip.ParsePrefix(value)
		if err != nil || cidr.Bits() == 0 || cidr.Addr().Is4In6() {
			return nil, errors.New("invalid knowledge object store CIDR")
		}
		ranges = append(ranges, cidr.Masked())
	}
	host, port := u.Hostname(), u.Port()
	scheme := "https"
	if port == "" {
		port = "443"
	}
	if !cfg.GetObjectTls() {
		scheme = "http"
		if u.Port() == "" {
			port = "80"
		}
	}
	allowed := func(ip netip.Addr) bool {
		return ip.IsGlobalUnicast() && ip.Zone() == "" && !excludedObjectIP(ip) &&
			(cfg.GetObjectTls() || ip.IsPrivate()) &&
			slices.ContainsFunc(ranges, func(prefix netip.Prefix) bool { return prefix.Contains(ip) })
	}
	if ip, err := netip.ParseAddr(host); err == nil && !allowed(ip.Unmap()) {
		return nil, errors.New("object_endpoint IP is outside the allowed MinIO network")
	}
	dialer := &net.Dialer{}
	transport := &http.Transport{ForceAttemptHTTP2: true}
	transport.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
		target, targetPort, err := net.SplitHostPort(address)
		if err != nil || !strings.EqualFold(target, host) || targetPort != port {
			return nil, errors.New("object endpoint rejected")
		}
		addresses, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
		if err != nil {
			return nil, err
		}
		for _, candidate := range addresses {
			ip := candidate.Unmap()
			if !allowed(ip) {
				continue
			}
			if connection, err := dialer.DialContext(ctx, network, net.JoinHostPort(ip.String(), port)); err == nil {
				return connection, nil
			}
		}
		return nil, errors.New("no permitted object endpoint address")
	}
	client, err := minio.New(endpoint, &minio.Options{
		Creds: credentials.NewStaticV4(cfg.GetStorageAccessKey(), cfg.GetStorageSecretKey(), ""), Secure: cfg.GetObjectTls(),
		Region: cfg.GetRegion(), BucketLookup: minio.BucketLookupPath, Transport: fixedObjectTransport{transport: transport, host: u.Host, scheme: scheme},
	})
	if err != nil {
		return nil, errors.New("invalid knowledge object store configuration")
	}
	return &minioStore{client: client, transport: transport, bucket: cfg.GetBucket(), id: Digest([]string{scheme, u.Host, cfg.GetBucket(), cfg.GetRegion()})}, nil
}

type fixedObjectTransport struct {
	transport    *http.Transport
	host, scheme string
}

func (t fixedObjectTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if !strings.EqualFold(req.URL.Host, t.host) || req.URL.Scheme != t.scheme {
		return nil, errors.New("object endpoint changed")
	}
	res, err := t.transport.RoundTrip(req)
	if err == nil && res.StatusCode >= 300 && res.StatusCode < 400 {
		res.Body.Close()
		return nil, errors.New("object redirect rejected")
	}
	return res, err
}

var objectDenyCIDRs = []netip.Prefix{
	netip.MustParsePrefix("168.63.129.16/32"), netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("fd00:ec2::254/128"), netip.MustParsePrefix("64:ff9b::/96"),
	netip.MustParsePrefix("64:ff9b:1::/48"), netip.MustParsePrefix("2002::/16"),
}

func excludedObjectIP(ip netip.Addr) bool {
	return slices.ContainsFunc(objectDenyCIDRs, func(p netip.Prefix) bool { return p.Contains(ip) })
}
func (s *minioStore) ID() string { return s.id }
func (s *minioStore) Put(ctx context.Context, revision string, body []byte, mime string) (string, error) {
	if len(revision) != 64 {
		return "", fmt.Errorf("invalid revision key")
	}
	stage, ready := "staging/"+revision, "ready/"+revision
	_, err := s.client.PutObject(ctx, s.bucket, stage, bytes.NewReader(body), int64(len(body)), minio.PutObjectOptions{ContentType: mime})
	if err != nil {
		return "", err
	}
	_, err = s.client.CopyObject(ctx, minio.CopyDestOptions{Bucket: s.bucket, Object: ready}, minio.CopySrcOptions{Bucket: s.bucket, Object: stage})
	if err != nil {
		return "", err
	}
	_ = s.client.RemoveObject(ctx, s.bucket, stage, minio.RemoveObjectOptions{})
	return ready, nil
}

func (s *minioStore) Read(ctx context.Context, key string, limit int64) ([]byte, error) {
	return s.read(ctx, key, limit, minio.GetObjectOptions{})
}

func (s *minioStore) ReadRange(ctx context.Context, key string, start, end int64) ([]byte, error) {
	options := minio.GetObjectOptions{}
	if start < 0 || end <= start {
		return nil, unavailable()
	}
	if err := options.SetRange(start, end-1); err != nil {
		return nil, unavailable()
	}
	return s.read(ctx, key, end-start, options)
}

func (s *minioStore) read(ctx context.Context, key string, limit int64, options minio.GetObjectOptions) ([]byte, error) {
	if !strings.HasPrefix(key, "ready/") || len(key) != len("ready/")+64 || limit < 1 {
		return nil, unavailable()
	}
	object, err := s.client.GetObject(ctx, s.bucket, key, options)
	if err != nil {
		return nil, unavailable()
	}
	defer object.Close()
	body, err := io.ReadAll(io.LimitReader(object, limit+1))
	if err != nil || int64(len(body)) > limit {
		return nil, unavailable()
	}
	return body, nil
}
