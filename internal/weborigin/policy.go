package weborigin

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/wuyuetianjian/kratos-template-for-all/internal/conf"
)

const corsMaxAge = "600"

// Policy owns the public backend origin, trusted frontend origins, CORS, and
// application redirect validation for browser authentication flows.
type Policy struct {
	publicOrigin   string
	allowed        map[string]struct{}
	allowedInOrder []string
}

func New(c *conf.Server) (*Policy, error) {
	policy := &Policy{allowed: make(map[string]struct{})}
	if c == nil || c.GetHttp() == nil {
		return policy, nil
	}

	var err error
	if raw := strings.TrimSpace(c.GetHttp().GetPublicUrl()); raw != "" {
		policy.publicOrigin, err = Normalize(raw)
		if err != nil {
			return nil, fmt.Errorf("server.http.public_url: %w", err)
		}
	}
	for _, raw := range c.GetHttp().GetAllowedOrigins() {
		origin, err := Normalize(raw)
		if err != nil {
			return nil, fmt.Errorf("server.http.allowed_origins: %w", err)
		}
		if _, exists := policy.allowed[origin]; exists {
			continue
		}
		policy.allowed[origin] = struct{}{}
		policy.allowedInOrder = append(policy.allowedInOrder, origin)
	}
	return policy, nil
}

// Normalize validates and canonicalizes an HTTP(S) origin.
func Normalize(raw string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return "", fmt.Errorf("invalid origin %q", raw)
	}
	scheme := strings.ToLower(u.Scheme)
	if (scheme != "http" && scheme != "https") || u.Host == "" || u.User != nil ||
		u.RawQuery != "" || u.Fragment != "" || u.RawPath != "" || (u.Path != "" && u.Path != "/") {
		return "", fmt.Errorf("invalid HTTP(S) origin %q", raw)
	}
	return scheme + "://" + strings.ToLower(u.Host), nil
}

// FromAbsoluteURL extracts a canonical origin from an absolute URL.
func FromAbsoluteURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || !u.IsAbs() || u.User != nil {
		return ""
	}
	origin, err := Normalize(u.Scheme + "://" + u.Host)
	if err != nil {
		return ""
	}
	return origin
}

// RequestOrigin returns the externally visible request origin, respecting the
// first standard forwarded value when the service runs behind a proxy.
func RequestOrigin(r *http.Request) string {
	scheme := firstForwardedValue(r.Header.Get("X-Forwarded-Proto"))
	if scheme == "" {
		if r.TLS != nil {
			scheme = "https"
		} else {
			scheme = "http"
		}
	}
	host := firstForwardedValue(r.Header.Get("X-Forwarded-Host"))
	if host == "" {
		host = r.Host
	}
	origin, err := Normalize(scheme + "://" + host)
	if err != nil {
		return ""
	}
	return origin
}

func firstForwardedValue(raw string) string {
	if before, _, ok := strings.Cut(raw, ","); ok {
		return strings.TrimSpace(before)
	}
	return strings.TrimSpace(raw)
}

func (p *Policy) PublicOrigin(r *http.Request) string {
	if p != nil && p.publicOrigin != "" {
		return p.publicOrigin
	}
	return RequestOrigin(r)
}

func (p *Policy) DefaultFrontendURL(path string, r *http.Request) string {
	origin := ""
	if p != nil && len(p.allowedInOrder) > 0 {
		origin = p.allowedInOrder[0]
	}
	if origin == "" {
		origin = p.PublicOrigin(r)
	}
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	return origin + path
}

func (p *Policy) AllowsRedirect(raw string, requestOrigin string) bool {
	origin := FromAbsoluteURL(raw)
	if origin == "" {
		return false
	}
	if p != nil {
		if _, ok := p.allowed[origin]; ok {
			return true
		}
		if p.publicOrigin != "" && origin == p.publicOrigin {
			return true
		}
		if len(p.allowed) > 0 || p.publicOrigin != "" {
			return false
		}
	}
	return requestOrigin != "" && origin == requestOrigin
}

func (p *Policy) CORSFilter(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin := r.Header.Get("Origin")
		if origin == "" {
			next.ServeHTTP(w, r)
			return
		}
		normalized, err := Normalize(origin)
		_, allowed := p.allowed[normalized]
		if err != nil || !allowed {
			if r.Method == http.MethodOptions {
				http.Error(w, "origin is not allowed", http.StatusForbidden)
				return
			}
			next.ServeHTTP(w, r)
			return
		}

		header := w.Header()
		header.Set("Access-Control-Allow-Origin", normalized)
		header.Add("Vary", "Origin")
		header.Set("Access-Control-Allow-Methods", "GET, POST, PUT, PATCH, DELETE, OPTIONS")
		header.Set("Access-Control-Allow-Headers", "Authorization, Content-Type, Accept")
		header.Set("Access-Control-Max-Age", corsMaxAge)
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}
