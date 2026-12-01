package connector

import (
	"context"
	"encoding/json"
	"time"

	"github.com/wuyuetianjian/kratos-template-for-all/internal/authorization"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/knowledge"
)

type Capabilities struct {
	Incremental, LiveAuthorization, UserDelegation, NativeContent bool
}

type ChangeRequest struct {
	RequestID string `json:"request_id"`
	Source    string `json:"system_id"`
	Dataset   string `json:"dataset_id"`
	Cursor    string `json:"cursor"`
	Sequence  int64  `json:"after_sequence"`
	Limit     int    `json:"limit"`
}

type ChangePage struct {
	RequestID string   `json:"request_id"`
	Source    string   `json:"system_id"`
	Dataset   string   `json:"dataset_id"`
	Cursor    string   `json:"cursor"`
	Changes   []Change `json:"changes"`
	More      bool     `json:"more"`
}

type Change struct {
	NativeVersion int32 `json:"native_version,omitempty"`
	superseded    bool
	ID            string                      `json:"id"`
	Sequence      int64                       `json:"sequence"`
	Cursor        string                      `json:"cursor"`
	Kind          string                      `json:"kind"`
	Mutation      *knowledge.Mutation         `json:"mutation,omitempty"`
	Directory     *knowledge.DirectoryRequest `json:"directory,omitempty"`
}

// Adapter is the trusted boundary for a registered system instance. Live
// authorization receives a subject that P04 has already verified.
type Adapter interface {
	Capabilities() Capabilities
	ListChanges(context.Context, ChangeRequest) (ChangePage, error)
	PrepareChange(context.Context, Change) (Change, error)
	authorization.LiveProvider
}

type Status struct {
	ID, Cursor, ErrorCode string
	Sequence              int64
	LeaseUntil, NextPoll  time.Time
	LastSuccess           time.Time
}

type Lease struct {
	Wake int64
	Status
	Token string
}

type Repository interface {
	Ensure(context.Context, string, string, time.Time) error
	Status(context.Context, string, string) (Status, error)
	Claim(context.Context, string, string, time.Time, time.Duration) (Lease, error)
	Checkpoint(context.Context, Lease, string, int64, time.Time) error
	Finish(context.Context, Lease, time.Time, string, time.Time) error
	Wake(context.Context, string, string, time.Time) error
	Receive(context.Context, string, string, string, time.Time, time.Time) error
}

type Webhook struct {
	EventID string          `json:"event_id"`
	Payload json.RawMessage `json:"payload,omitempty"`
}
