package knowledge

import (
	"context"
	"time"
)

type Scope struct {
	Source, Dataset, MaxClass, ModelPolicyID string
}

func (s Scope) Key() string { return Digest([]string{s.Source, s.Dataset}) }

type Profile struct {
	ModelID       string
	ModelVersion  int32
	Dimensions    int
	ChunkChars    int
	OverlapChars  int
	SparseEncoder string
	ChunkStrategy string
}

func (p Profile) ID() string { return Digest(p) }

type Index struct {
	Profile    Profile
	Generation int32
}

func (i Index) Name(scope Scope) string {
	return "tp_" + Digest([]any{scope.Key(), i.Profile.ID(), i.Generation})
}

type Route struct {
	Scope          Scope
	Revision       int32
	LastGeneration int32
	Active         *Index
	Target         *Index
	Previous       *Index
}

type ChunkSpan struct {
	Start  int
	End    int
	Digest string
}

type Publication struct {
	ModelPolicyID   string
	IndexGeneration int32
	IndexName       string
	ProfileID       string
	RevisionID      string
	Generation      int32
	ContentVersion  int32
	ACLVersion      int32
	ResourceEpoch   int32
	Classification  string
	Spans           []ChunkSpan
}

func (p Publication) Current(r Resource) bool {
	return r.Status == Ready && p.RevisionID == r.RevisionID && p.Generation == r.Generation &&
		p.ContentVersion == r.ContentVersion && p.ACLVersion == r.ACLVersion && p.ResourceEpoch == r.SecurityEpoch && len(p.Spans) > 0
}

type IndexJob struct {
	ID          string
	Scope       Scope
	Resource    Ref
	Publication Publication
	Token       string
	Attempts    int32
	LeaseUntil  time.Time
}

func NewIndexJob(scope Scope, ref Ref, pub Publication) IndexJob {
	pubKey := Digest([]any{pub.IndexName, pub.RevisionID, pub.Generation, pub.ContentVersion, pub.ACLVersion, pub.ResourceEpoch})
	return IndexJob{ID: Digest([]string{ResourceKey(ref), pubKey}), Scope: scope, Resource: ref, Publication: pub}
}

type SparseVector struct {
	Indices []uint32  `json:"indices"`
	Values  []float64 `json:"values"`
}

type Vector struct {
	Dense  []float64     `json:"dense"`
	Sparse *SparseVector `json:"lexical,omitempty"`
}

type Point struct {
	ID      string         `json:"id"`
	Vector  Vector         `json:"vector"`
	Payload map[string]any `json:"payload,omitempty"`
}

type Candidate struct {
	ID    string
	Score float64
}

type VectorStore interface {
	EnsureIndex(context.Context, Scope, Index) error
	Upsert(context.Context, Scope, Index, []Point) error
	Search(context.Context, Scope, Index, []string, string, any, int) ([]Candidate, error)
	Vectors(context.Context, string, []string) ([]Point, error)
	Delete(context.Context, string, []string) error
	Health(context.Context) error
}
