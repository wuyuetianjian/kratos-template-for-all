package connector

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/authorization"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/knowledge"
)

const accessTokenType = "urn:ietf:params:oauth:token-type:access_token"
const jwtTokenType = "urn:ietf:params:oauth:token-type:jwt"
const exchangeGrant = "urn:ietf:params:oauth:grant-type:token-exchange"

var confluencePath = regexp.MustCompile(`^/ex/confluence/[A-Za-z0-9-]{1,64}/wiki/?$`)
var confluenceNumber = regexp.MustCompile(`^[0-9]{1,30}$`)
var confluenceAttachment = regexp.MustCompile(`^(att)?[0-9]{1,30}$`)

type confluence struct {
	restConnector
	native, broker *endpoint
	requestTimeout time.Duration
	parallelism    int
}

func newConfluence(base restConnector, lim limits) (*confluence, error) {
	cfg := base.cfg
	if !confluenceNumber.MatchString(cfg.GetSpaceId()) || !validSecret(cfg.GetNativeToken(), 1) ||
		!validSecret(cfg.GetBrokerToken(), 1) || !validSecret(cfg.GetDelegationSecret(), 32) ||
		cfg.GetNativeToken() == cfg.GetBrokerToken() || cfg.GetBrokerToken() == cfg.GetDelegationSecret() {
		return nil, errors.New("Confluence requires a space ID, sync token, broker token and separate delegation signing key")
	}
	native, err := newEndpoint(cfg.GetNativeUrl(), cfg.GetNativeCidrs(), lim.request, lim.responseBytes)
	if err != nil {
		return nil, err
	}
	if native.url.Host != "api.atlassian.com" || !confluencePath.MatchString(native.url.Path) {
		return nil, errors.New("native_url must be the Atlassian OAuth Confluence Cloud API base ending in /wiki")
	}
	broker, err := newEndpoint(cfg.GetBrokerUrl(), cfg.GetBrokerCidrs(), lim.request, 65536)
	if err != nil {
		return nil, err
	}
	return &confluence{restConnector: base, native: native, broker: broker, requestTimeout: lim.request, parallelism: lim.nativeParallelism}, nil
}

func (c *confluence) Capabilities() Capabilities {
	return Capabilities{Incremental: true, LiveAuthorization: true, UserDelegation: true, NativeContent: true}
}

func (c *confluence) delegate(ctx context.Context, principal authorization.ExternalPrincipal) (string, time.Time, error) {
	now := time.Now()
	expires := now.Add(c.requestTimeout)
	if deadline, ok := ctx.Deadline(); ok && deadline.Before(expires) {
		expires = deadline
	}
	claims := jwt.MapClaims{
		"iss": "temperate", "sub": principal.Subject, "aud": c.broker.url.String(),
		"iat": now.Unix(), "exp": expires.Unix(), "jti": uuid.NewString(),
		"identity_domain": principal.Domain, "system_id": c.cfg.GetSourceId(), "dataset_id": c.cfg.GetDatasetId(),
		"resource_audience": c.native.url.String(),
	}
	assertion, err := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString([]byte(c.cfg.GetDelegationSecret()))
	if err != nil {
		return "", time.Time{}, unavailable()
	}
	body := url.Values{"grant_type": {exchangeGrant}, "subject_token": {assertion}, "subject_token_type": {jwtTokenType},
		"requested_token_type": {accessTokenType}, "audience": {c.native.url.String()}, "scope": {"confluence.read"}}
	var issued struct {
		AccessToken     string `json:"access_token"`
		TokenType       string `json:"token_type"`
		IssuedTokenType string `json:"issued_token_type"`
		ExpiresIn       int64  `json:"expires_in"`
	}
	_, err = c.broker.request(ctx, http.MethodPost, "", nil, c.cfg.GetBrokerToken(), "application/x-www-form-urlencoded",
		strings.NewReader(body.Encode()), &issued)
	if err != nil || !strings.EqualFold(issued.TokenType, "bearer") || issued.IssuedTokenType != accessTokenType ||
		issued.ExpiresIn < 1 || !validSecret(issued.AccessToken, 1) ||
		issued.AccessToken == c.cfg.GetNativeToken() || issued.AccessToken == c.cfg.GetBrokerToken() {
		return "", time.Time{}, unavailable()
	}
	validUntil := minTime(expires, now.Add(time.Duration(min(issued.ExpiresIn, 3600))*time.Second))
	var actor struct {
		ID   string `json:"accountId"`
		Type string `json:"accountType"`
	}
	_, err = c.native.request(ctx, http.MethodGet, "/rest/api/user/current", nil, issued.AccessToken, "", nil, &actor)
	if err != nil || actor.ID != principal.Subject || actor.Type != "atlassian" || !validUntil.After(time.Now()) {
		return "", time.Time{}, denied()
	}
	return issued.AccessToken, validUntil, nil
}

func (c *confluence) BatchCheck(ctx context.Context, request authorization.ProviderRequest) (authorization.ProviderResponse, error) {
	if !c.checkRequest(request) {
		return authorization.ProviderResponse{}, denied()
	}
	token, expires, err := c.delegate(ctx, request.Principal)
	if err != nil {
		return authorization.ProviderResponse{}, err
	}
	// Reserve a short margin for the caller to accept completed checks.
	deadline, stop := context.WithDeadline(ctx, expires.Add(-25*time.Millisecond))
	defer stop()
	out := authorization.ProviderResponse{RequestID: request.RequestID, SystemID: request.SystemID, PolicyVersion: c.cfg.GetPolicyVersion(), ExpiresAt: expires}
	results := make([]authorization.ProviderDecision, len(request.Resources))
	jobs := make(chan int)
	var workers sync.WaitGroup
	for range min(c.parallelism, len(request.Resources)) {
		workers.Go(func() {
			for i := range jobs {
				target := request.Resources[i]
				var allow bool
				if target.Action == "read" || target.Action == "retrieve" {
					item, err := c.getResource(deadline, token, target.ResourceID, false)
					allow = err == nil && item.Version.Number == target.ContentVersion && target.ACLVersion > 0
				}
				results[i] = authorization.ProviderDecision{DatasetID: target.DatasetID, ResourceID: target.ResourceID,
					Action: target.Action, ContentVersion: target.ContentVersion, ACLVersion: target.ACLVersion, Allowed: &allow}
			}
		})
	}
send:
	for i := range request.Resources {
		select {
		case jobs <- i:
		case <-deadline.Done():
			break send
		}
	}
	close(jobs)
	workers.Wait()
	for _, result := range results {
		if result.Allowed != nil {
			out.Decisions = append(out.Decisions, result)
		}
	}

	return out, nil
}

type nativeResource struct {
	ID, Title, Status string
	SpaceID           string `json:"spaceId"`
	ParentID          string `json:"parentId"`
	ParentType        string `json:"parentType"`
	PageID            string `json:"pageId"`
	MediaType         string `json:"mediaType"`
	FileSize          int64  `json:"fileSize"`
	Version           struct{ Number int32 }
	Body              struct {
		ADF struct{ Value string } `json:"atlas_doc_format"`
	}
}

func nativeID(resource string) (kind, id string, ok bool) {
	kind, id, ok = strings.Cut(resource, ":")
	if !ok {
		return "", "", false
	}
	switch kind {
	case "page", "directory":
		ok = confluenceNumber.MatchString(id)
	case "attachment":
		ok = confluenceAttachment.MatchString(id)
	default:
		ok = false
	}
	return
}

func (c *confluence) getResource(ctx context.Context, token, resource string, body bool) (nativeResource, error) {
	kind, id, ok := nativeID(resource)
	if !ok {
		return nativeResource{}, denied()
	}
	path := "/api/v2/"
	switch kind {
	case "page":
		path += "pages/"
	case "directory":
		path += "folders/"
	case "attachment":
		path += "attachments/"
	}
	query := make(url.Values)
	if body && kind == "page" {
		query.Set("body-format", "atlas_doc_format")
	}
	if kind == "attachment" {
		query.Set("include-version", "true")
	}
	var item nativeResource
	_, err := c.native.request(ctx, http.MethodGet, path+id, query, token, "", nil, &item)
	if err != nil || item.ID != id || item.Status != "current" || item.Version.Number < 1 {
		return nativeResource{}, denied()
	}
	if kind == "attachment" {
		if !confluenceNumber.MatchString(item.PageID) {
			return nativeResource{}, denied()
		}
		parent, err := c.getResource(ctx, token, "page:"+item.PageID, false)
		if err != nil || parent.SpaceID != c.cfg.GetSpaceId() {
			return nativeResource{}, denied()
		}
	} else if item.SpaceID != c.cfg.GetSpaceId() {
		return nativeResource{}, denied()
	}
	return item, nil
}

func (c *confluence) PrepareChange(ctx context.Context, change Change) (Change, error) {
	m := change.Mutation
	if m == nil {
		return change, nil
	}
	kind, _, ok := nativeID(m.Source.ResourceID)
	if !ok || m.Source.ResourceType != kind {
		return Change{}, invalid("Confluence resource ID and kind do not match")
	}
	if change.Kind == knowledge.Delete || change.Kind == knowledge.Revoke {
		return change, nil
	}
	wantBody := kind == "page" && change.Kind == knowledge.Ingest
	item, err := c.getResource(ctx, c.cfg.GetNativeToken(), m.Source.ResourceID, wantBody)
	if err != nil {
		return Change{}, err
	}
	if change.NativeVersion <= 0 || item.Version.Number < change.NativeVersion {
		return Change{}, invalid("Confluence change lacks a current native version")
	}
	if item.Version.Number > change.NativeVersion && change.Kind == knowledge.Ingest {
		if m.Permission != nil && !m.Permission.ReuseExisting {
			return Change{}, invalid("superseded content cannot publish ACL")
		}
		change.superseded = true
		return change, nil
	}
	parent, err := aclParent(item, kind)
	if err != nil {
		return Change{}, err
	}
	if change.Kind == knowledge.Move {
		if m.NewParentID == nil || *m.NewParentID != parent {
			return Change{}, invalid("Confluence move graph differs from native metadata")
		}
	} else if m.Source.ParentID != parent {
		return Change{}, invalid("Confluence parent differs from native metadata")
	}
	if kind == "directory" && (change.Kind == knowledge.ReplaceACL || change.Kind == knowledge.Move) {
		m.ReferenceVersion = change.NativeVersion
	}
	if change.Kind != knowledge.Ingest {
		return change, nil
	}
	if m.Document == nil || m.Document.ContentVersion != change.NativeVersion || kind == "directory" {
		return Change{}, invalid("only versioned Confluence page or text attachment content is supported")
	}
	switch kind {
	case "page":
		text, err := extractADF(item.Body.ADF.Value)
		if err != nil {
			return Change{}, err
		}
		m.Document.Title, m.Document.Content, m.Document.ContentType = item.Title, text, "text/plain"
		m.Document.ContentHash = "sha256:" + knowledge.DigestBody([]byte(text))
	case "attachment":
		if (item.MediaType != "text/plain" && item.MediaType != "text/markdown") ||
			m.Document.ContentType != item.MediaType || int64(len(m.Document.Content)) != item.FileSize || !utf8.ValidString(m.Document.Content) ||
			m.Document.ContentHash != "sha256:"+knowledge.DigestBody([]byte(m.Document.Content)) {
			return Change{}, invalid("Confluence attachment must have matching inline UTF-8 text and digest")
		}
		m.Document.Title = item.Title
	}
	return change, nil
}

func aclParent(item nativeResource, kind string) (string, error) {
	if kind == "attachment" {
		return "page:" + item.PageID, nil
	}
	if item.ParentID == "" {
		return "", nil
	}
	if !confluenceNumber.MatchString(item.ParentID) {
		return "", invalid("invalid Confluence parent")
	}
	switch item.ParentType {
	case "page":
		return "page:" + item.ParentID, nil
	case "folder":
		return "directory:" + item.ParentID, nil
	default:
		return "", invalid("unsupported Confluence parent kind")
	}
}

type adfNode struct {
	Type, Text string
	Content    []adfNode
}

func extractADF(raw string) (string, error) {
	var root adfNode
	if raw == "" || json.Unmarshal([]byte(raw), &root) != nil || root.Type != "doc" {
		return "", invalid("invalid Confluence ADF document")
	}
	var text strings.Builder
	if !adfText(&text, root, 0) {
		return "", invalid("Confluence ADF nesting exceeds the supported limit")
	}
	out := strings.TrimSpace(text.String())
	if out == "" {
		return "", invalid("Confluence page has no supported text")
	}
	return out, nil
}

func adfText(text *strings.Builder, node adfNode, depth int) bool {
	if depth > 64 {
		return false
	}
	switch node.Type {
	case "text":
		text.WriteString(node.Text)
		return true
	case "hardBreak":
		text.WriteByte('\n')
		return true
	case "doc", "paragraph", "heading", "blockquote", "orderedList", "bulletList", "listItem",
		"taskList", "taskItem", "codeBlock", "panel", "table", "tableRow", "tableCell", "tableHeader":
		for _, child := range node.Content {
			if !adfText(text, child, depth+1) {
				return false
			}
		}
		if node.Type != "doc" {
			text.WriteByte('\n')
		}
	}
	return true
}

func minTime(a, b time.Time) time.Time {
	if b.Before(a) {
		return b
	}
	return a
}
