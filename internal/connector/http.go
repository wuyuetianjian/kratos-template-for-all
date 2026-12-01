package connector

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"
)

type endpoint struct {
	url          *url.URL
	client       *http.Client
	limit        int64
	timeout      time.Duration
	mu           sync.Mutex
	failures     int
	blockedUntil time.Time
}

var blockedNetworks = []netip.Prefix{
	netip.MustParsePrefix("168.63.129.16/32"), netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("fd00:ec2::254/128"), netip.MustParsePrefix("64:ff9b::/96"),
	netip.MustParsePrefix("64:ff9b:1::/48"), netip.MustParsePrefix("2002::/16"),
}

func newEndpoint(raw string, cidrs []string, timeout time.Duration, limit int64) (*endpoint, error) {
	target, err := url.Parse(raw)
	if err != nil || target.Scheme != "https" || target.Hostname() == "" || target.User != nil ||
		target.RawQuery != "" || target.ForceQuery || target.Fragment != "" || target.Opaque != "" ||
		target.RawPath != "" || strings.Contains(target.Path, "\\") || len(raw) > 2048 {
		return nil, errors.New("a valid HTTPS endpoint is required")
	}
	var networks []netip.Prefix
	for _, value := range cidrs {
		prefix, err := netip.ParsePrefix(value)
		if err != nil || prefix.Bits() == 0 || prefix.Addr().Is4In6() {
			return nil, errors.New("invalid endpoint CIDR")
		}
		networks = append(networks, prefix.Masked())
	}
	if len(networks) == 0 {
		return nil, errors.New("endpoint CIDR allowlist is required")
	}
	allowed := func(ip netip.Addr) bool {
		ip = ip.Unmap()
		return ip.IsGlobalUnicast() && ip.Zone() == "" &&
			!slices.ContainsFunc(blockedNetworks, func(p netip.Prefix) bool { return p.Contains(ip) }) &&
			slices.ContainsFunc(networks, func(p netip.Prefix) bool { return p.Contains(ip) })
	}
	host, port := target.Hostname(), target.Port()
	if rawIP, err := netip.ParseAddr(host); err == nil && !allowed(rawIP) {
		return nil, errors.New("endpoint IP is outside its CIDR allowlist")
	}
	if port == "" {
		port = "443"
	}
	dialer := &net.Dialer{}
	transport := &http.Transport{ForceAttemptHTTP2: true, IdleConnTimeout: time.Minute}
	transport.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
		requestedHost, requestedPort, err := net.SplitHostPort(address)
		if err != nil || !strings.EqualFold(requestedHost, host) || requestedPort != port {
			return nil, unavailable()
		}
		ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
		if err != nil {
			return nil, unavailable()
		}
		for _, ip := range ips {
			if allowed(ip) {
				conn, err := dialer.DialContext(ctx, network, net.JoinHostPort(ip.Unmap().String(), port))
				if err == nil {
					return conn, nil
				}
			}
		}
		return nil, unavailable()
	}
	return &endpoint{url: target, limit: limit, timeout: timeout, client: &http.Client{Transport: transport, Timeout: timeout,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}, nil
}

func (e *endpoint) request(ctx context.Context, method, suffix string, query url.Values, token, contentType string, body io.Reader, out any) (int, error) {
	e.mu.Lock()
	blocked := e.blockedUntil.After(time.Now())
	e.mu.Unlock()
	if blocked {
		return 0, unavailable()
	}
	target := *e.url
	if suffix != "" {
		target.Path = strings.TrimRight(target.Path, "/") + suffix
	}
	target.RawQuery = query.Encode()
	request, err := http.NewRequestWithContext(ctx, method, target.String(), body)
	if err != nil {
		return 0, unavailable()
	}
	request.Header.Set("Accept", "application/json")
	request.Header.Set("Authorization", "Bearer "+token)
	if contentType != "" {
		request.Header.Set("Content-Type", contentType)
	}
	response, err := e.client.Do(request)
	if err != nil {
		if ctx.Err() == nil {
			e.noteNetworkFailure()
		}
		return 0, unavailable()
	}
	if response.StatusCode == http.StatusTooManyRequests || response.StatusCode >= 500 {
		e.noteNetworkFailure()
	} else {
		e.noteNetworkSuccess()
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return response.StatusCode, unavailable()
	}
	reader := &io.LimitedReader{R: response.Body, N: e.limit + 1}
	decoder := json.NewDecoder(reader)
	if decoder.Decode(out) != nil || decoder.Decode(new(any)) != io.EOF || reader.N <= 0 {
		return response.StatusCode, unavailable()
	}
	return response.StatusCode, nil
}

func (e *endpoint) post(ctx context.Context, token string, input, out any) error {
	body, err := json.Marshal(input)
	if err != nil {
		return unavailable()
	}
	_, err = e.request(ctx, http.MethodPost, "", nil, token, "application/json", bytes.NewReader(body), out)
	return err
}

func (e *endpoint) noteNetworkFailure() {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.failures++
	if e.failures >= 3 {
		e.blockedUntil = time.Now().Add(e.timeout)
		e.failures = 0
	}
}

func (e *endpoint) noteNetworkSuccess() {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.failures = 0
}
