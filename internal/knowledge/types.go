package knowledge

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"time"

	"github.com/wuyuetianjian/kratos-template-for-all/internal/authorization"
)

const (
	Ingest       = "ingest"
	ReplaceACL   = "replace_acl"
	Revoke       = "revoke"
	Delete       = "delete"
	Move         = "move"
	WaitingACL   = "waiting_acl"
	MetadataOnly = "metadata_only"
	Pending      = "pending"
	Ready        = "ready_for_index"
	Published    = "published"
	Failed       = "failed"
	Cancelled    = "cancelled"
	Revoked      = "revoked"
	Deleted      = "deleted"
	Completed    = "completed"
)

type Ref struct {
	SystemID     string `json:"system_id"`
	DatasetID    string `json:"dataset_id"`
	ResourceID   string `json:"resource_id"`
	ResourceType string `json:"resource_type"`
	ParentID     string `json:"parent_id"`
	ResourceURL  string `json:"resource_url"`
}
type Document struct {
	Title           string   `json:"title"`
	ContentType     string   `json:"content_type"`
	Content         string   `json:"content,omitempty"`
	Language        string   `json:"language"`
	ContentHash     string   `json:"content_hash"`
	ContentVersion  int32    `json:"content_version"`
	Classification  string   `json:"classification"`
	ModelPolicyID   string   `json:"model_policy_id,omitempty"`
	Tags            []string `json:"tags,omitempty"`
	SourceUpdatedAt string   `json:"source_updated_at,omitempty"`
}
type Permission struct {
	Mode          string               `json:"mode"`
	ACLVersion    int32                `json:"acl_version"`
	ReuseExisting bool                 `json:"reuse_existing"`
	InheritParent bool                 `json:"inherit_parent"`
	Entries       []authorization.Rule `json:"entries"`
}
type Mutation struct {
	ReferenceVersion   int32       `json:"reference_version,omitempty"`
	Kind, TraceID      string      `json:"-"`
	RequestID          string      `json:"request_id"`
	Key                string      `json:"idempotency_key"`
	EventVersion       int64       `json:"event_version"`
	Source             Ref         `json:"source"`
	Document           *Document   `json:"document"`
	Permission         *Permission `json:"permission"`
	Generation         int32       `json:"generation"`
	Recreate           bool        `json:"recreate"`
	IncludeDescendants bool        `json:"include_descendants"`
	NewParentID        *string     `json:"new_parent_id"`
	SyncID             string      `json:"sync_id"`
}
type Access struct {
	AccountID int64
	Hash      string
	Epoch     int32
}
type Resource struct {
	Obsolete []Publication
	Ref
	Publications                                                                map[string]Publication
	Generation, ContentVersion, ACLVersion, IndexVersion, SecurityEpoch         int32
	EventVersion                                                                int64
	Status, EventDigest, RevisionID, PublishedRevisionID, TaskID, ContentDigest string
}
type Revision struct {
	ID                   string
	Document             Document
	ObjectKey, StorageID string
	Uploader             Access
	Body                 []byte `json:"-"`
}
type Task struct {
	ID, Kind, Digest, Status, ErrorCode, TraceID, SyncID                          string
	Ref                                                                           Ref
	Actor                                                                         Access
	EventVersion                                                                  int64
	Generation, ContentVersion, ACLVersion, IndexVersion, SecurityEpoch, Attempts int32
	RevisionID                                                                    string
	Actions                                                                       []string
}
type Lease struct {
	TaskID, Token string
	Attempts      int32
}
type Work struct {
	Task     Task
	Resource Resource
	Revision Revision
}
type DirectoryRequest struct {
	SystemID   string                            `json:"system_id"`
	DatasetID  string                            `json:"dataset_id"`
	Version    int64                             `json:"snapshot_version"`
	Identities []authorization.DirectoryIdentity `json:"identities"`
	Groups     []authorization.DirectoryGroup    `json:"groups"`
}
type SyncRequest struct {
	ID        string   `json:"id"`
	SystemID  string   `json:"system_id"`
	DatasetID string   `json:"dataset_id"`
	Mode      string   `json:"mode"`
	Watermark int64    `json:"watermark"`
	Expected  int32    `json:"expected_count"`
	Page      int32    `json:"page"`
	Cursor    string   `json:"cursor"`
	TaskIDs   []string `json:"task_ids"`
	FinalPage bool     `json:"final_page"`
}
type SyncState struct {
	ID, SystemID, DatasetID, Status, Mode, Cursor, CheckpointDigest string
	Owner, Watermark                                                int64
	Expected, Page, Removed                                         int32
	FinalPage                                                       bool
	Seen                                                            map[string]bool
}
type PolicyValidator func(authorization.Source) error
type Repository interface {
	Mutate(context.Context, Access, Mutation, PolicyValidator, int) (Task, error)
	Task(context.Context, string) (Task, error)
	Retry(context.Context, Access, Task) (Task, error)
	Directory(context.Context, Access, DirectoryRequest, bool, PolicyValidator) (int32, error)
	Sweep(context.Context, Access, string, SyncRequest, PolicyValidator, int) (SyncState, error)
	Sync(context.Context, string) (SyncState, error)
	Claim(context.Context, time.Time, time.Duration) (Lease, error)
	Work(context.Context, string) (Work, error)
	Finish(context.Context, Lease, Work, int32, string, string, string, string, time.Time) error
}
type ObjectStore interface {
	Put(context.Context, string, []byte, string) (string, error)
	Read(context.Context, string, int64) ([]byte, error)
	ReadRange(context.Context, string, int64, int64) ([]byte, error)
	ID() string
}

func Digest(data any) string {
	bytes, _ := json.Marshal(data)
	sum := sha256.Sum256(bytes)
	return hex.EncodeToString(sum[:])
}
func DigestBody(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}
func ResourceKey(ref Ref) string {
	return Digest([]string{ref.SystemID, ref.DatasetID, ref.ResourceID})
}
func MutationDigest(m Mutation) string {
	m.RequestID = ""
	m.Key = ""
	return Digest(struct {
		Kind     string
		Mutation Mutation
	}{m.Kind, m})
}
func TaskKey(actor Access, m Mutation) string {
	return Digest(struct {
		System, Dataset string
		Account         int64
		Key             string
	}{m.Source.SystemID, m.Source.DatasetID, actor.AccountID, m.Key})
}
