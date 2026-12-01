package authorization

import (
	"context"
	"time"

	"github.com/wuyuetianjian/kratos-template-for-all/internal/biz"
)

type Permission string

const (
	RunAgent      Permission = "ai.agent.run"
	UseModel      Permission = "ai.model.use"
	ReadKnowledge Permission = "ai.knowledge.read"
	Ingest        Permission = "ai.knowledge.ingest"
	PublishACL    Permission = "ai.knowledge.acl.publish"

	ActionManageKnowledge    = "manage_knowledge"
	ManageKnowledgeOperation = "ai.knowledge.console.read"

	StatusPending  = "pending"
	StatusVerified = "verified"
	StatusRevoked  = "revoked"
)

type Target struct {
	SourceID       string `json:"source_id"`
	DatasetID      string `json:"dataset_id"`
	ResourceID     string `json:"resource_id,omitempty"`
	Action         string `json:"action"`
	ContentVersion int32  `json:"content_version,omitempty"`
	ACLVersion     int32  `json:"acl_version,omitempty"`
	Epoch          int32  `json:"security_epoch,omitempty"`
}

type Rule struct {
	SubjectType string `json:"subject_type"`
	SubjectID   string `json:"subject_id"`
	Action      string `json:"action"`
	Effect      string `json:"effect"`
	Inherit     bool   `json:"inherit"`
}

type Dataset struct {
	ID      string `json:"id"`
	Enabled bool   `json:"enabled"`
	Rules   []Rule `json:"rules"`
}

type Resource struct {
	DatasetID       string `json:"dataset_id"`
	ID              string `json:"id"`
	ParentID        string `json:"parent_id"`
	Kind            string `json:"kind"`
	Active          bool   `json:"active"`
	StopInheritance bool   `json:"stop_inheritance"`
	ContentVersion  int32  `json:"content_version"`
	ACLVersion      int32  `json:"acl_version"`
	Rules           []Rule `json:"rules"`
}

type AccountScope struct {
	AccountID string   `json:"account_id"`
	DatasetID string   `json:"dataset_id"`
	Actions   []string `json:"actions"`
}

type AgentScope struct {
	AgentID   string   `json:"agent_id"`
	Tool      string   `json:"tool"`
	DatasetID string   `json:"dataset_id"`
	Actions   []string `json:"actions"`
}

type SimulatedGrant struct {
	Subject        string `json:"subject"`
	DatasetID      string `json:"dataset_id"`
	ResourceID     string `json:"resource_id"`
	Action         string `json:"action"`
	ContentVersion int32  `json:"content_version"`
	ACLVersion     int32  `json:"acl_version"`
}

type Source struct {
	ID              string           `json:"id"`
	Epoch           int32            `json:"epoch"`
	Mode            string           `json:"mode"`
	IdentityDomain  string           `json:"identity_domain"`
	ProviderID      string           `json:"provider_id"`
	PolicyVersion   string           `json:"policy_version"`
	Inheritance     string           `json:"inheritance"`
	Enabled         bool             `json:"enabled"`
	Datasets        []Dataset        `json:"datasets"`
	Resources       []Resource       `json:"resources"`
	Accounts        []AccountScope   `json:"accounts"`
	Agents          []AgentScope     `json:"agents"`
	SimulatedGrants []SimulatedGrant `json:"simulated_grants"`
	Ingestion       *IngestionPolicy `json:"ingestion,omitempty"`
	Directory       *Directory       `json:"directory,omitempty"`
}

type Binding struct {
	SourceID         string    `json:"source_id"`
	UserID           int64     `json:"user_id"`
	Version          int32     `json:"version"`
	Status           string    `json:"status"`
	Subject          string    `json:"subject"`
	Groups           []string  `json:"groups"`
	EvidenceRef      string    `json:"evidence_ref"`
	SubmittedBy      int64     `json:"submitted_by"`
	ReviewedBy       int64     `json:"reviewed_by"`
	VerifiedUntil    time.Time `json:"verified_until"`
	DirectoryVersion int64     `json:"directory_version"`
}

type Decision struct {
	Allowed         bool
	Reason          string
	Epoch           int32
	PermissionSetID string
	ExpiresAt       time.Time
}

type Actor struct {
	ID             int64
	ServiceAccount bool
	SessionID      int64
	Username       string
	Organization   int64
	Ancestors      []int64
	Permissions    []biz.Permission
	Roles          []biz.Role
}

type Authorizer interface {
	Check(context.Context, Target) (Decision, error)
	Batch(context.Context, []Target) ([]Decision, error)
	DatasetScope(context.Context, string, []string) ([]string, int32, error)
}

type Repository interface {
	Actor(ctx context.Context, auth *biz.AuthContext) (Actor, error)
	ActiveUser(ctx context.Context, userID int64) (bool, error)
	Epoch(ctx context.Context, sourceID string) (int32, error)
	Source(ctx context.Context, sourceID string) (Source, error)
	SaveSource(ctx context.Context, source Source, expected int32, actor Actor) error
	Binding(ctx context.Context, sourceID string, userID int64) (Binding, error)
	SaveBinding(ctx context.Context, binding Binding, previousVersion, sourceEpoch int32, actor Actor) error
}

type RunVerifier interface {
	VerifyAuthorizationRun(context.Context, int64, string) (agentID, modelID string, deadline time.Time, err error)
}
