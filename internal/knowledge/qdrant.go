package knowledge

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
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/wuyuetianjian/kratos-template-for-all/internal/conf"
)

var collectionName = regexp.MustCompile(`^tp_[0-9a-f]{64}$`)

const maxVectorResponse = 64 << 20

type qdrantStore struct {
	endpoint string
	token    string
	client   *http.Client
	ensured  sync.Map
}

func newQdrant(cfg *conf.KnowledgeSearch) (*qdrantStore, error) {
	endpoint, err := url.Parse(cfg.GetVectorUrl())
	if err != nil || (endpoint.Scheme != "http" && endpoint.Scheme != "https") ||
		endpoint.Hostname() == "" || endpoint.User != nil || endpoint.ForceQuery ||
		endpoint.RawQuery != "" || endpoint.Fragment != "" || (endpoint.Path != "" && endpoint.Path != "/") {
		return nil, errors.New("vector_url must be an HTTP(S) origin")
	}
	if cfg.GetVectorApiKey() == "" || strings.ContainsAny(cfg.GetVectorApiKey(), "\r\n\x00") {
		return nil, errors.New("Qdrant API key is required")
	}
	var ranges []netip.Prefix
	for _, value := range cfg.GetVectorCidrs() {
		prefix, err := netip.ParsePrefix(value)
		if err != nil || prefix.Bits() == 0 || prefix.Addr().Is4In6() {
			return nil, errors.New("vector_cidrs contains an invalid CIDR")
		}
		ranges = append(ranges, prefix.Masked())
	}
	if len(ranges) == 0 {
		return nil, errors.New("vector_cidrs is required")
	}
	allowed := func(ip netip.Addr) bool {
		return ip.IsGlobalUnicast() && ip.Zone() == "" && !excludedObjectIP(ip) &&
			(endpoint.Scheme == "https" || ip.IsPrivate()) &&
			slices.ContainsFunc(ranges, func(p netip.Prefix) bool { return p.Contains(ip) })
	}
	host, port := endpoint.Hostname(), endpoint.Port()
	if addr, err := netip.ParseAddr(host); err == nil && !allowed(addr.Unmap()) {
		return nil, errors.New("vector_url IP is outside the allowed Qdrant network")
	}
	if port == "" {
		port = "443"
		if endpoint.Scheme == "http" {
			port = "80"
		}
	}
	dialer := &net.Dialer{}
	transport := &http.Transport{ForceAttemptHTTP2: true, IdleConnTimeout: 90 * time.Second}
	transport.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
		target, targetPort, err := net.SplitHostPort(address)
		if err != nil || !strings.EqualFold(target, host) || targetPort != port {
			return nil, unavailable()
		}
		addresses, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
		if err != nil {
			return nil, unavailable()
		}
		for _, ip := range addresses {
			ip = ip.Unmap()
			if allowed(ip) {
				if conn, err := dialer.DialContext(ctx, network, net.JoinHostPort(ip.String(), port)); err == nil {
					return conn, nil
				}
			}
		}
		return nil, unavailable()
	}
	return &qdrantStore{endpoint: strings.TrimRight(endpoint.String(), "/"), token: cfg.GetVectorApiKey(),
		client: &http.Client{Transport: transport, Timeout: cfg.GetRequestTimeout().AsDuration(),
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}, nil
}

func (s *qdrantStore) call(ctx context.Context, method, path string, input, output any) (int, error) {
	var payload []byte
	var err error
	if input != nil {
		payload, err = json.Marshal(input)
		if err != nil {
			return 0, unavailable()
		}
	}
	req, err := http.NewRequestWithContext(ctx, method, s.endpoint+path, bytes.NewReader(payload))
	if err != nil {
		return 0, unavailable()
	}
	req.Header.Set("api-key", s.token)
	req.Header.Set("Content-Type", "application/json")
	res, err := s.client.Do(req)
	if err != nil {
		return 0, unavailable()
	}
	defer res.Body.Close()
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return res.StatusCode, unavailable()
	}
	body, err := io.ReadAll(io.LimitReader(res.Body, maxVectorResponse+1))
	if err != nil || len(body) > maxVectorResponse {
		return res.StatusCode, unavailable()
	}
	var envelope struct {
		Status string          `json:"status"`
		Result json.RawMessage `json:"result"`
	}
	if json.Unmarshal(body, &envelope) != nil || envelope.Status != "ok" || len(envelope.Result) == 0 {
		return res.StatusCode, unavailable()
	}
	if output != nil && json.Unmarshal(envelope.Result, output) != nil {
		return res.StatusCode, unavailable()
	}
	return res.StatusCode, nil
}

func (s *qdrantStore) EnsureIndex(ctx context.Context, scope Scope, index Index) error {
	name := index.Name(scope)
	if _, ok := s.ensured.Load(name); ok {
		return nil
	}
	path := "/collections/" + name
	var info struct {
		Config struct {
			Params struct {
				Vectors map[string]struct {
					Size     int    `json:"size"`
					Distance string `json:"distance"`
				} `json:"vectors"`
				Sparse map[string]json.RawMessage `json:"sparse_vectors"`
			} `json:"params"`
		} `json:"config"`
		PayloadSchema map[string]struct {
			DataType string `json:"data_type"`
		} `json:"payload_schema"`
	}
	status, err := s.call(ctx, http.MethodGet, path, nil, &info)
	if status == http.StatusNotFound {
		_, _ = s.call(ctx, http.MethodPut, path, map[string]any{
			"vectors":        map[string]any{"dense": map[string]any{"size": index.Profile.Dimensions, "distance": "Cosine"}},
			"sparse_vectors": map[string]any{"lexical": map[string]any{"index": map[string]bool{"on_disk": true}}},
		}, nil)
		_, err = s.call(ctx, http.MethodGet, path, nil, &info)
	}
	dense := info.Config.Params.Vectors["dense"]
	if err != nil || dense.Size != index.Profile.Dimensions || dense.Distance != "Cosine" || info.Config.Params.Sparse["lexical"] == nil {
		return unavailable()
	}
	for key, kind := range map[string]string{"security_domain": "keyword", "source_system_id": "keyword", "dataset_id": "keyword",
		"resource_id": "keyword", "embedding_profile_id": "keyword", "classification": "keyword", "content_version": "integer",
		"acl_version": "integer", "resource_epoch": "integer", "index_generation": "integer", "candidate_active": "bool"} {
		if info.PayloadSchema[key].DataType == kind {
			continue
		}
		if err := s.write(ctx, http.MethodPut, path+"/index?wait=true", map[string]string{"field_name": key, "field_schema": kind}); err != nil {
			return err
		}
	}
	s.ensured.Store(name, true)
	return nil
}

func (s *qdrantStore) write(ctx context.Context, method, path string, input any) error {
	var result struct {
		Status string `json:"status"`
	}
	_, err := s.call(ctx, method, path, input, &result)
	if err != nil || result.Status != "completed" {
		return unavailable()
	}
	return nil
}

func (s *qdrantStore) Upsert(ctx context.Context, scope Scope, index Index, points []Point) error {
	return s.write(ctx, http.MethodPut, "/collections/"+index.Name(scope)+"/points?wait=true", map[string]any{"points": points})
}

func (s *qdrantStore) Search(ctx context.Context, scope Scope, index Index, ids []string, using string, vector any, limit int) ([]Candidate, error) {
	if scope.Source == "" || scope.Dataset == "" || len(ids) == 0 || limit < 1 || (using != "dense" && using != "lexical") {
		return nil, invalid()
	}
	match := func(k string, v any) map[string]any {
		return map[string]any{"key": k, "match": map[string]any{"value": v}}
	}
	must := []map[string]any{
		match("security_domain", scope.Key()), match("source_system_id", scope.Source), match("dataset_id", scope.Dataset),
		match("embedding_profile_id", index.Profile.ID()), match("index_generation", index.Generation),
		match("candidate_active", true), {"has_id": ids},
	}
	var result struct{ Points []Candidate }
	_, err := s.call(ctx, http.MethodPost, "/collections/"+index.Name(scope)+"/points/query", map[string]any{
		"query": vector, "using": using, "limit": limit, "filter": map[string]any{"must": must},
		"with_payload": false, "with_vector": false,
	}, &result)
	return result.Points, err
}

func (s *qdrantStore) Vectors(ctx context.Context, collection string, ids []string) ([]Point, error) {
	if !collectionName.MatchString(collection) || len(ids) == 0 {
		return nil, invalid()
	}
	var points []Point
	_, err := s.call(ctx, http.MethodPost, "/collections/"+collection+"/points", map[string]any{
		"ids": ids, "with_payload": false, "with_vector": true,
	}, &points)
	return points, err
}
func (s *qdrantStore) Delete(ctx context.Context, collection string, ids []string) error {
	if !collectionName.MatchString(collection) || len(ids) == 0 {
		return invalid()
	}
	var result struct {
		Status string `json:"status"`
	}
	status, err := s.call(ctx, http.MethodPost, "/collections/"+collection+"/points/delete?wait=true", map[string]any{"points": ids}, &result)
	if status == http.StatusNotFound {
		s.ensured.Delete(collection)
		return nil
	}
	if err != nil || result.Status != "completed" {
		return unavailable()
	}
	return nil
}
func (s *qdrantStore) Health(ctx context.Context) error {
	_, err := s.call(ctx, http.MethodGet, "/collections", nil, nil)
	return err
}
