// Package modelcenter owns model configuration, approvals, and model execution.
package modelcenter

import (
	"context"
	"math"
	"slices"
	"strings"
	"sync"

	"github.com/google/uuid"
	v1 "github.com/wuyuetianjian/kratos-template-for-all/api/agent/v1"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/aifoundation"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/authorization"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/biz"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/conf"
)

type Kind string

const (
	LLM       Kind = "llm"
	Embedding Kind = "embedding"
	Rerank    Kind = "rerank"
)

type Classification string

const (
	Public       Classification = "public"
	Internal     Classification = "internal"
	Confidential Classification = "confidential"
	Restricted   Classification = "restricted"

	UseOperation = string(authorization.UseModel)
)

type Definition struct {
	Name              string
	Kind              Kind
	Provider          string
	BaseURL           string
	ModelID           string
	Enabled           bool
	TimeoutSeconds    uint32
	Temperature       *float64
	MaxTokens         uint32
	Dimensions        uint32
	ReportStreamUsage bool
}

type Model struct {
	ID               string
	Version          int32
	Definition       Definition
	HasAPIKey        bool
	ApprovedClasses  []Classification
	IsDefault        bool
	EndpointZone     string
	DeploymentRegion string
	RetentionPolicy  string
}

type Record struct {
	Model
	EncryptedKey   []byte
	ApprovalPolicy string
	Deleted        bool
}

type Repository interface {
	List(context.Context, Kind, string, int) ([]Record, error)
	Get(context.Context, string) (Record, error)
	GetDefault(context.Context, Kind) (Record, error)
	Create(context.Context, Record) error
	Replace(context.Context, Record, int32, bool) error
}

type Resolver interface {
	Resolve(ctx context.Context, kind Kind, modelID string) (Model, error)
}

type Center struct {
	gate     *aifoundation.Gate
	repo     Repository
	policy   *outboundPolicy
	keys     keyring
	adapters map[string]AdapterFactory
	audit    *biz.UseCase
	cacheMu  sync.Mutex
	cache    map[string]cachedProvider
}

func NewCenter(gate *aifoundation.Gate, repo Repository, config *conf.AI, adapters AdapterRegistry, audit *biz.UseCase) (*Center, error) {
	center := &Center{
		gate: gate, repo: repo, cache: make(map[string]cachedProvider),
		adapters: adapters, audit: audit,
	}
	if !config.GetEnabled() {
		return center, nil
	}
	policy, err := newOutboundPolicy(config.GetModelCenter())
	if err != nil {
		return nil, err
	}
	keys, err := newKeyring(config.GetModelCenter())
	if err != nil {
		return nil, err
	}
	center.policy = policy
	center.keys = keys
	return center, nil
}

func (c *Center) checkUser(ctx context.Context) error {
	if err := c.gate.Check(ctx); err != nil {
		return err
	}
	principal, err := aifoundation.PrincipalFromContext(ctx)
	if err != nil {
		return err
	}
	if principal.Kind() != aifoundation.SubjectUser {
		return v1.ErrorModelAccessDenied("model access requires a user account")
	}
	return nil
}

func (c *Center) List(ctx context.Context, kind Kind, after string, size uint32) ([]Model, string, error) {
	if err := c.checkUser(ctx); err != nil {
		return nil, "", err
	}
	if (kind != "" && !validKind(kind)) || (after != "" && !validID(after)) {
		return nil, "", v1.ErrorInvalidPayload("invalid model filter")
	}
	if size == 0 || size > 100 {
		size = 100
	}
	records, err := c.repo.List(ctx, kind, after, int(size)+1)
	if err != nil {
		return nil, "", err
	}
	next := ""
	if len(records) > int(size) {
		records = records[:size]
		next = records[len(records)-1].ID
	}
	models := make([]Model, 0, len(records))
	for _, record := range records {
		models = append(models, c.modelView(record))
	}
	return models, next, nil
}

func (c *Center) Get(ctx context.Context, id string) (Model, error) {
	if err := c.checkUser(ctx); err != nil {
		return Model{}, err
	}
	record, err := c.get(ctx, id)
	return c.modelView(record), err
}

func (c *Center) Create(ctx context.Context, definition Definition, key string, validateOnly bool) (Model, error) {
	if err := c.checkUser(ctx); err != nil {
		return Model{}, err
	}
	if err := c.validateDefinition(&definition); err != nil {
		return Model{}, err
	}
	record := Record{Model: Model{ID: uuid.NewString(), Version: 1, Definition: definition}}
	var err error
	record.EncryptedKey, err = c.keys.seal(record.ID, key)
	if err != nil {
		return Model{}, err
	}
	if err := c.probeDefinition(ctx, definition, key); err != nil {
		return Model{}, err
	}
	if validateOnly {
		return Model{}, nil
	}
	if err := c.repo.Create(ctx, record); err != nil {
		return Model{}, err
	}
	return c.modelView(record), nil
}

func (c *Center) Update(ctx context.Context, id string, version int32, edit func(Definition) Definition, key *string, validateOnly bool) (Model, error) {
	if key != nil && !biz.HasOperation(ctx, v1.OperationModelCenterServiceRotateModelKey) {
		return Model{}, v1.ErrorModelAccessDenied("model credential rotation permission is required")
	}
	return c.change(ctx, id, version, false, validateOnly, func(record *Record) error {
		prior := record.Definition
		definition := edit(prior)
		if err := c.validateDefinition(&definition); err != nil {
			return err
		}
		if prior.Kind != definition.Kind {
			return v1.ErrorInvalidPayload("model kind is immutable")
		}
		if prior.BaseURL != definition.BaseURL {
			record.EncryptedKey = nil
		}
		if key != nil {
			encrypted, err := c.keys.seal(record.ID, *key)
			if err != nil {
				return err
			}
			record.EncryptedKey = encrypted
		}
		if key != nil || !prior.Enabled && definition.Enabled || prior.BaseURL != definition.BaseURL ||
			prior.Provider != definition.Provider || prior.ModelID != definition.ModelID || prior.Dimensions != definition.Dimensions ||
			prior.TimeoutSeconds != definition.TimeoutSeconds {
			credential, err := c.keys.open(record.ID, record.EncryptedKey)
			if err != nil {
				return err
			}
			if err := c.probeDefinition(ctx, definition, credential); err != nil {
				return err
			}
		}
		record.Definition = definition
		clearApproval(record)
		return nil
	})
}

func (c *Center) Rotate(ctx context.Context, id string, version int32, key string, validateOnly bool) (Model, error) {
	return c.change(ctx, id, version, false, validateOnly, func(record *Record) error {
		encrypted, err := c.keys.seal(record.ID, key)
		if err != nil {
			return err
		}
		if key != "" || record.Definition.Enabled {
			if err := c.probeDefinition(ctx, record.Definition, key); err != nil {
				return err
			}
		}
		record.EncryptedKey = encrypted
		clearApproval(record)
		return nil
	})
}

func (c *Center) Delete(ctx context.Context, id string, version int32) error {
	_, err := c.change(ctx, id, version, false, false, func(record *Record) error {
		record.Deleted = true
		record.Definition.Enabled = false
		record.EncryptedKey = nil
		clearApproval(record)
		return nil
	})
	return err
}

func (c *Center) Approve(ctx context.Context, id string, version int32, classes []Classification) (Model, error) {
	return c.change(ctx, id, version, false, false, func(record *Record) error {
		clearApproval(record)
		if len(classes) == 0 {
			return nil
		}
		if len(classes) > 4 {
			return v1.ErrorInvalidPayload("invalid data classes")
		}
		endpoint, err := c.policy.endpoint(record.Definition.BaseURL)
		if err != nil {
			return err
		}
		for _, class := range classes {
			if !endpoint.allows(class) || slices.Contains(record.ApprovedClasses, class) {
				return v1.ErrorModelAccessDenied("data class is unavailable for this endpoint")
			}
			record.ApprovedClasses = append(record.ApprovedClasses, class)
		}
		record.ApprovalPolicy = endpoint.fingerprint
		return nil
	})
}

func (c *Center) SetDefault(ctx context.Context, id string, version int32, enabled bool) (Model, error) {
	return c.change(ctx, id, version, enabled, false, func(record *Record) error {
		if enabled {
			if _, err := c.approvedEndpoint(*record); err != nil {
				return err
			}
		}
		record.IsDefault = enabled
		return nil
	})
}

func (c *Center) change(
	ctx context.Context, id string, version int32, claimDefault, validateOnly bool, apply func(*Record) error,
) (Model, error) {
	if err := c.checkUser(ctx); err != nil {
		return Model{}, err
	}
	record, err := c.get(ctx, id)
	if err != nil {
		return Model{}, err
	}
	if version <= 0 || version != record.Version || version == math.MaxInt32 {
		return Model{}, v1.ErrorVersionConflict("refresh the model version")
	}
	if err := apply(&record); err != nil {
		return Model{}, err
	}
	if validateOnly {
		return Model{}, nil
	}
	record.Version++
	if err := c.repo.Replace(ctx, record, version, claimDefault); err != nil {
		return Model{}, err
	}
	c.invalidate(id)
	return c.modelView(record), nil
}

func (c *Center) get(ctx context.Context, id string) (Record, error) {
	if !validID(id) {
		return Record{}, v1.ErrorInvalidPayload("invalid model ID")
	}
	return c.repo.Get(ctx, id)
}

func (c *Center) validateDefinition(d *Definition) error {
	d.Name = strings.TrimSpace(d.Name)
	d.ModelID = strings.TrimSpace(d.ModelID)
	if d.Name == "" || len(d.Name) > 255 || d.ModelID == "" || len(d.ModelID) > 255 || !validKind(d.Kind) {
		return v1.ErrorInvalidPayload("invalid model name, ID or kind")
	}
	if _, ok := c.adapters[d.Provider]; !ok {
		return v1.ErrorInvalidPayload("unknown model provider")
	}
	endpoint, err := c.policy.endpoint(d.BaseURL)
	if err != nil {
		return err
	}
	d.BaseURL = endpoint.baseURL
	if d.TimeoutSeconds == 0 || d.TimeoutSeconds > c.policy.maxTimeout || (d.Kind == Embedding) != (d.Dimensions > 0) {
		return v1.ErrorInvalidPayload("invalid timeout or embedding dimensions")
	}
	if d.Temperature != nil && (d.Kind != LLM || math.IsNaN(*d.Temperature) || *d.Temperature < 0 || *d.Temperature > 2) {
		return v1.ErrorInvalidPayload("invalid LLM temperature")
	}
	if (d.MaxTokens > 0 || d.ReportStreamUsage) && d.Kind != LLM {
		return v1.ErrorInvalidPayload("max tokens and stream usage apply to LLM only")
	}
	return nil
}

func (c *Center) modelView(record Record) Model {
	model := record.Model
	model.HasAPIKey = len(record.EncryptedKey) > 0
	if c.policy != nil && model.ID != "" {
		endpoint, err := c.policy.endpoint(model.Definition.BaseURL)
		if err == nil {
			model.EndpointZone = endpoint.zone
			model.DeploymentRegion = endpoint.region
			model.RetentionPolicy = endpoint.retention
		}
		if err != nil || endpoint.fingerprint != record.ApprovalPolicy {
			model.ApprovedClasses = nil
			model.IsDefault = false
		}
	}
	return model
}

func (c *Center) approvedEndpoint(record Record) (*endpointRule, error) {
	endpoint, err := c.policy.endpoint(record.Definition.BaseURL)
	if err != nil || !record.Definition.Enabled || len(record.ApprovedClasses) == 0 || record.ApprovalPolicy != endpoint.fingerprint {
		return nil, v1.ErrorModelAccessDenied("model is disabled or lacks current approval")
	}
	return endpoint, nil
}

func clearApproval(record *Record) {
	record.ApprovedClasses = nil
	record.ApprovalPolicy = ""
	record.IsDefault = false
}

func validID(id string) bool {
	value, err := uuid.Parse(id)
	return err == nil && value.String() == id
}

func validKind(kind Kind) bool {
	return kind == LLM || kind == Embedding || kind == Rerank
}

func (c *Center) Resolve(ctx context.Context, kind Kind, modelID string) (Model, error) {
	record, err := c.resolve(ctx, kind, modelID)
	return c.modelView(record), err
}

func (c *Center) resolve(ctx context.Context, kind Kind, modelID string) (Record, error) {
	if err := c.checkUser(ctx); err != nil {
		return Record{}, err
	}
	if !biz.HasOperation(ctx, UseOperation) || !validKind(kind) {
		return Record{}, v1.ErrorModelAccessDenied("model access denied")
	}
	var record Record
	var err error
	if modelID == "" {
		record, err = c.repo.GetDefault(ctx, kind)
	} else {
		record, err = c.get(ctx, modelID)
	}
	if err != nil {
		return Record{}, err
	}
	if record.Definition.Kind != kind {
		return Record{}, v1.ErrorModelAccessDenied("model kind does not match")
	}
	if _, err := c.approvedEndpoint(record); err != nil {
		return Record{}, err
	}
	return record, nil
}
