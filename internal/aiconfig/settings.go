package aiconfig

import (
	"bytes"
	"context"
	"maps"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"

	v1 "github.com/wuyuetianjian/kratos-template-for-all/api/agent/v1"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/biz"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/conf"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/modelcenter"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
)

const (
	StorageAccess  = "storage_access_key"
	StorageSecret  = "storage_secret_key"
	VectorKey      = "vector_api_key"
	WebSearchKey   = "web_search_api_key"
	ProviderPrefix = "provider:"
	MCPPrefix      = "mcp:"
)

type Seed struct {
	AI       *conf.AI
	Recovery bool
}
type Record struct {
	Settings    []byte
	Credentials map[string][]byte
}
type Repository interface {
	Load(context.Context) (Record, error)
	Update(context.Context, *biz.AuthContext, func(Record) (Record, error)) error
}
type Center struct {
	repo     Repository
	seed     *conf.AI
	box      modelcenter.CredentialBox
	recovery bool
	active   atomic.Pointer[conf.AI]

	mu             sync.Mutex
	applied        Record
	prepareRuntime func(*conf.AI) (func(), error)
}

func NewCenter(repo Repository, seed Seed) (*Center, error) {
	cfg := proto.CloneOf(seed.AI)
	if cfg == nil {
		cfg = &conf.AI{}
	}
	box, err := modelcenter.NewCredentialBox(cfg.GetModelCenter())
	if err != nil {
		return nil, err
	}
	center := &Center{repo: repo, seed: cfg, box: box, recovery: seed.Recovery}
	record, err := repo.Load(context.Background())
	if err != nil {
		return nil, err
	}
	active, err := center.resolve(record)
	if err != nil {
		return nil, err
	}
	center.active.Store(center.effective(active))
	center.applied = record
	return center, nil
}

func Configuration(c *Center) *conf.AI { return c.active.Load() }

// EnableHotReload attaches the runtime builder during startup.
func (c *Center) EnableHotReload(prepare func(*conf.AI) (func(), error)) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.prepareRuntime = prepare
}

// Refresh applies state saved by another replica.
func (c *Center) Refresh(ctx context.Context) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	record, err := c.repo.Load(ctx)
	if err != nil || sameRecord(record, c.applied) {
		return err
	}
	cfg, err := c.resolve(record)
	if err != nil {
		return err
	}
	activate, err := c.prepareActivation(cfg, record)
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	activate()
	return nil
}

func (c *Center) effective(cfg *conf.AI) *conf.AI {
	if c.recovery && cfg.GetEnabled() {
		cfg = proto.CloneOf(cfg)
		cfg.Enabled = false
	}
	return cfg
}

func (c *Center) prepareActivation(cfg *conf.AI, record Record) (func(), error) {
	if c.prepareRuntime == nil {
		return func() {}, nil
	}
	effective := c.effective(cfg)
	if proto.Equal(effective, c.active.Load()) {
		return func() { c.applied = record }, nil
	}
	publish, err := c.prepareRuntime(effective)
	if err != nil {
		return nil, v1.ErrorInvalidPayload("AI runtime configuration could not be activated")
	}
	return func() {
		publish()
		c.active.Store(effective)
		c.applied = record
	}, nil
}

func sameRecord(left, right Record) bool {
	return bytes.Equal(left.Settings, right.Settings) && maps.EqualFunc(left.Credentials, right.Credentials, bytes.Equal)
}

func (c *Center) View(ctx context.Context) (*conf.AI, []string, bool, error) {
	if _, err := admin(ctx, v1.OperationAIRuntimeSettingsServiceGetAIRuntimeSettings); err != nil {
		return nil, nil, false, err
	}
	record, err := c.repo.Load(ctx)
	if err != nil {
		return nil, nil, false, err
	}
	config, err := c.resolve(record)
	if err != nil {
		return nil, nil, false, err
	}
	keys := make([]string, 0, len(record.Credentials))
	for key := range record.Credentials {
		keys = append(keys, key)
	}
	if len(record.Settings) == 0 {
		keys = slices.Collect(maps.Keys(c.legacyCredentials(config)))
	}
	slices.Sort(keys)
	return scrub(config), keys, !proto.Equal(config, c.active.Load()), nil
}

func (c *Center) Update(ctx context.Context, data []byte, values map[string]string, validateReferences func(context.Context, *conf.AI) error, accounts VerifyConnectorAccounts, validateOnly bool) error {
	auth, err := admin(ctx, v1.OperationAIRuntimeSettingsServiceUpdateAIRuntimeSettings)
	if err != nil {
		return err
	}
	if _, err := admin(ctx, v1.OperationAIRuntimeSettingsServiceGetAIRuntimeSettings); err != nil {
		return err
	}
	config := &conf.AI{}
	if len(data) > 1<<20 {
		return v1.ErrorInvalidPayload("AI settings exceed the request size limit")
	}
	if err := protojson.Unmarshal(data, config); err != nil {
		return v1.ErrorInvalidPayload("AI settings contain an unknown field or an invalid field type or duration")
	}
	if !publicOnly(config) {
		return v1.ErrorInvalidPayload("submit encrypted credentials through the separate credentials fields")
	}
	current, err := c.repo.Load(ctx)
	if err != nil {
		return err
	}
	before, err := c.resolve(current)
	if err != nil {
		return err
	}
	next, err := c.prepare(Record{Settings: current.Settings, Credentials: maps.Clone(current.Credentials)}, config, values)
	if err != nil {
		return err
	}
	candidate, err := c.resolve(next)
	if err != nil {
		return err
	}
	if err := validateReferences(ctx, candidate); err != nil {
		return err
	}
	if err := probeConnections(ctx, before, candidate, accounts); err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	activate, err := c.prepareActivation(candidate, next)
	if err != nil || validateOnly {
		return err
	}
	if err := c.repo.Update(ctx, auth, func(latest Record) (Record, error) {
		if !sameRecord(current, latest) {
			return Record{}, v1.ErrorVersionConflict("AI settings changed while verifying connections, reload and retry")
		}
		return next, nil
	}); err != nil {
		return err
	}
	activate()
	return nil
}

func (c *Center) prepare(rec Record, config *conf.AI, values map[string]string) (Record, error) {
	if rec.Credentials == nil {
		rec.Credentials = make(map[string][]byte)
	}
	allowed := map[string]bool{StorageAccess: true, StorageSecret: true, VectorKey: true}
	if config.GetWebSearch() != nil {
		allowed[WebSearchKey] = true
	}
	for _, provider := range config.GetAuthorization().GetProviders() {
		allowed[ProviderPrefix+provider.GetId()] = true
	}
	for _, tool := range config.GetRuntime().GetMcpTools() {
		allowed[MCPPrefix+tool.GetName()] = true
	}
	for _, item := range connectorSettings(config) {
		for name := range connectorSecrets(item) {
			allowed[connectorKey(item.GetId(), name)] = true
		}
	}
	if len(rec.Settings) == 0 {
		values = maps.Clone(values)
		if values == nil {
			values = make(map[string]string)
		}
		for key, value := range c.legacyCredentials(config) {
			if _, supplied := values[key]; !supplied {
				values[key] = value
			}
		}
	}
	for key := range rec.Credentials {
		if !allowed[key] || (strings.HasPrefix(key, ProviderPrefix) && endpointChanged(rec, config, strings.TrimPrefix(key, ProviderPrefix))) {
			delete(rec.Credentials, key)
		}
	}
	for key := range rec.Credentials {
		if strings.HasPrefix(key, MCPPrefix) && mcpEndpointChanged(rec, config, strings.TrimPrefix(key, MCPPrefix)) {
			delete(rec.Credentials, key)
		}
	}
	if len(rec.Settings) != 0 && storageChanged(rec, config) {
		delete(rec.Credentials, StorageAccess)
		delete(rec.Credentials, StorageSecret)
	}
	if len(rec.Settings) != 0 && vectorEndpointChanged(rec, config) {
		delete(rec.Credentials, VectorKey)
	}
	if len(rec.Settings) != 0 && webSearchEndpointChanged(rec, config) {
		delete(rec.Credentials, WebSearchKey)
	}
	clearConnectorCredentials(rec, config)
	for key, value := range values {
		if !allowed[key] {
			return Record{}, v1.ErrorInvalidPayload("unknown AI credential")
		}
		if value == "" {
			delete(rec.Credentials, key)
			continue
		}
		encrypted, err := c.box.Seal("ai-runtime/"+key, value)
		if err != nil {
			return Record{}, err
		}
		rec.Credentials[key] = encrypted
	}
	var err error
	rec.Settings, err = protojson.MarshalOptions{UseProtoNames: true}.Marshal(scrub(config))
	if err != nil {
		return Record{}, v1.ErrorInvalidPayload("invalid AI settings")
	}
	resolved, err := c.resolve(rec)
	if err != nil {
		return Record{}, err
	}
	if err := validateSettings(resolved); err != nil {
		return Record{}, err
	}
	return rec, nil
}

func (c *Center) resolve(record Record) (*conf.AI, error) {
	if len(record.Settings) == 0 {
		return proto.CloneOf(c.seed), nil
	}
	cfg := &conf.AI{}
	if err := protojson.Unmarshal(record.Settings, cfg); err != nil {
		return nil, v1.ErrorAuthorizationUnavailable("stored AI settings are invalid")
	}
	if cfg.Retrieval == nil && c.seed.GetRetrieval() != nil {
		cfg.Retrieval = proto.CloneOf(c.seed.GetRetrieval())
		cfg.Retrieval.Enabled = false
		cfg.Retrieval.VectorApiKey = ""
	}
	if cfg.Runtime == nil && c.seed.GetRuntime() != nil {
		cfg.Runtime = proto.CloneOf(c.seed.GetRuntime())
		cfg.Runtime.Enabled = false
		cfg.Runtime.McpTools = nil
	}
	for _, tool := range cfg.GetRuntime().GetMcpTools() {
		var err error
		tool.AccessToken, err = c.box.Open("ai-runtime/"+MCPPrefix+tool.GetName(), record.Credentials[MCPPrefix+tool.GetName()])
		if err != nil {
			return nil, err
		}
	}
	if cfg.ModelCenter == nil {
		cfg.ModelCenter = &conf.ModelCenter{}
	}
	cfg.ModelCenter.ActiveCredentialKeyId = c.seed.GetModelCenter().GetActiveCredentialKeyId()
	cfg.ModelCenter.CredentialKeyEnv = maps.Clone(c.seed.GetModelCenter().GetCredentialKeyEnv())
	for _, p := range cfg.GetAuthorization().GetProviders() {
		var err error
		p.RuntimeToken, err = c.box.Open("ai-runtime/"+ProviderPrefix+p.GetId(), record.Credentials[ProviderPrefix+p.GetId()])
		if err != nil {
			return nil, err
		}
	}
	if cfg.Knowledge != nil {
		var err error
		cfg.Knowledge.StorageAccessKey, err = c.box.Open("ai-runtime/"+StorageAccess, record.Credentials[StorageAccess])
		if err != nil {
			return nil, err
		}
		cfg.Knowledge.StorageSecretKey, err = c.box.Open("ai-runtime/"+StorageSecret, record.Credentials[StorageSecret])
		if err != nil {
			return nil, err
		}
	}
	if cfg.Retrieval != nil {
		var err error
		cfg.Retrieval.VectorApiKey, err = c.box.Open("ai-runtime/"+VectorKey, record.Credentials[VectorKey])
		if err != nil {
			return nil, err
		}
	}
	if cfg.WebSearch != nil {
		var err error
		cfg.WebSearch.ApiKey, err = c.box.Open("ai-runtime/"+WebSearchKey, record.Credentials[WebSearchKey])
		if err != nil {
			return nil, err
		}
	}
	if cfg.Connectors == nil && c.seed.GetConnectors() != nil {
		cfg.Connectors = proto.CloneOf(c.seed.GetConnectors())
		cfg.Connectors.Enabled = false
		cfg.Connectors.Instances = nil
	}
	for _, item := range connectorSettings(cfg) {
		for name, destination := range connectorSecrets(item) {
			key := connectorKey(item.GetId(), name)
			value, err := c.box.Open("ai-runtime/"+key, record.Credentials[key])
			if err != nil {
				return nil, err
			}
			*destination = value
		}
	}
	return cfg, nil
}

func scrub(original *conf.AI) *conf.AI {
	cfg := proto.CloneOf(original)
	if cfg.ModelCenter != nil {
		cfg.ModelCenter.CredentialKeyEnv = nil
		cfg.ModelCenter.ActiveCredentialKeyId = ""
	}
	for _, p := range cfg.GetAuthorization().GetProviders() {
		p.TokenEnv = ""
		p.RuntimeToken = ""
	}
	if cfg.Knowledge != nil {
		cfg.Knowledge.AccessKeyEnv = ""
		cfg.Knowledge.SecretKeyEnv = ""
		cfg.Knowledge.StorageAccessKey = ""
		cfg.Knowledge.StorageSecretKey = ""
	}
	if cfg.Retrieval != nil {
		cfg.Retrieval.VectorApiKey = ""
	}
	if cfg.WebSearch != nil {
		cfg.WebSearch.ApiKey = ""
	}
	for _, tool := range cfg.GetRuntime().GetMcpTools() {
		tool.AccessToken = ""
	}
	for _, item := range connectorSettings(cfg) {
		for _, destination := range connectorSecrets(item) {
			*destination = ""
		}
	}
	return cfg
}
func publicOnly(cfg *conf.AI) bool { return proto.Equal(cfg, scrub(cfg)) }

func admin(ctx context.Context, operation string) (*biz.AuthContext, error) {
	auth, ok := biz.AuthFromContext(ctx)
	if !ok || auth == nil || auth.UserID < 1 {
		return nil, v1.ErrorUnauthenticated("verified user required")
	}
	if auth.IsServiceAccount || !biz.HasOperation(ctx, operation) {
		return nil, v1.ErrorSourceAccessDenied("AI settings access denied")
	}
	return auth, nil
}
func (c *Center) legacyCredentials(config *conf.AI) map[string]string {
	result := make(map[string]string)
	for _, p := range config.GetAuthorization().GetProviders() {
		for _, seed := range c.seed.GetAuthorization().GetProviders() {
			if p.GetId() == seed.GetId() && p.GetUrl() == seed.GetUrl() && slices.Equal(p.GetCidrs(), seed.GetCidrs()) {
				if value := os.Getenv(seed.GetTokenEnv()); value != "" {
					result[ProviderPrefix+p.GetId()] = value
				}
			}
		}
	}
	return result
}
func endpointChanged(old Record, cfg *conf.AI, id string) bool {
	if len(old.Settings) == 0 {
		return false
	}
	before := &conf.AI{}
	if protojson.Unmarshal(old.Settings, before) != nil {
		return true
	}
	get := func(config *conf.AI) *conf.AuthorizationCenter_Provider {
		for _, p := range config.GetAuthorization().GetProviders() {
			if p.GetId() == id {
				return p
			}
		}
		return nil
	}
	a, b := get(before), get(cfg)
	return a.GetUrl() != b.GetUrl() || !slices.Equal(a.GetCidrs(), b.GetCidrs())
}
func storageChanged(old Record, cfg *conf.AI) bool {
	before := &conf.AI{}
	if protojson.Unmarshal(old.Settings, before) != nil {
		return true
	}
	a, b := before.GetKnowledge(), cfg.GetKnowledge()
	return a.GetObjectEndpoint() != b.GetObjectEndpoint() || a.GetObjectTls() != b.GetObjectTls() ||
		!slices.Equal(a.GetObjectCidrs(), b.GetObjectCidrs())
}

func vectorEndpointChanged(old Record, cfg *conf.AI) bool {
	before := &conf.AI{}
	if protojson.Unmarshal(old.Settings, before) != nil {
		return true
	}
	a, b := before.GetRetrieval(), cfg.GetRetrieval()
	return a.GetVectorUrl() != b.GetVectorUrl() || !slices.Equal(a.GetVectorCidrs(), b.GetVectorCidrs())
}

func mcpEndpointChanged(old Record, cfg *conf.AI, name string) bool {
	if len(old.Settings) == 0 {
		return false
	}
	prior := &conf.AI{}
	if protojson.Unmarshal(old.Settings, prior) != nil {
		return true
	}
	find := func(config *conf.AI) *conf.AgentRuntime_MCPTool {
		for _, tool := range config.GetRuntime().GetMcpTools() {
			if tool.GetName() == name {
				return tool
			}
		}
		return nil
	}
	a, b := find(prior), find(cfg)
	return a.GetEndpoint() != b.GetEndpoint() || !slices.Equal(a.GetCidrs(), b.GetCidrs())
}

func webSearchEndpointChanged(old Record, cfg *conf.AI) bool {
	before := &conf.AI{}
	if protojson.Unmarshal(old.Settings, before) != nil {
		return true
	}
	left, right := before.GetWebSearch(), cfg.GetWebSearch()
	return left.GetEndpoint() != right.GetEndpoint() || !slices.Equal(left.GetCidrs(), right.GetCidrs())
}
