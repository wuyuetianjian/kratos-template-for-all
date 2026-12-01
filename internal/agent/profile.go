package agent

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	v1 "github.com/wuyuetianjian/kratos-template-for-all/api/agent/v1"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/authorization"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/biz"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/modelcenter"
)

const ManageAgentOperation = "ai.agent.manage"
const ApproveOperation = "ai.agent.approve"

type DatasetBinding struct {
	Source  string `json:"source_id"`
	Dataset string `json:"dataset_id"`
}

type Profile struct {
	ID, Name, Prompt, ModelID string
	Revision                  int32
	Enabled                   bool
	MaxSteps                  int // Kept for compatibility with stored profiles and clients.
	Datasets                  []DatasetBinding
	Tools                     []string
}

type Proof struct {
	Tool                string
	Target              authorization.Target
	Classification      string
	ChunkID, Title, URL string
}

type ToolExecution struct {
	ID, RunID, Tool, Digest, Status string
	CreatedAt, FinishedAt           time.Time
}

type Approval struct {
	ID, RunID, Tool, Digest, Intent, Status string
	OwnerID                                 int64
	ExpiresAt                               time.Time
}

type Checkpoint struct {
	UsageUnknown   bool
	ApprovalExpiry time.Time
	Messages       []modelcenter.Message
	Proofs         []Proof
	Remaining      int
	Usage          *modelcenter.TokenUsage
	Call           *modelcenter.ToolCall
	Execution      ToolExecution
}

type UsageStatus struct {
	Day                                          string
	ReservedTokens, DailyLimit                   int64
	ActiveRuns, ConcurrentLimit                  int
	ReportedInput, ReportedOutput, ReportedTotal int64
	RunsReportingUsage, FinishedRuns             int64
}

type RegistryRepository interface {
	Profile(context.Context, string) (Profile, error)
	Profiles(context.Context, string, int, bool) ([]Profile, error)
	SaveProfile(context.Context, Profile, int32, *biz.AuthContext) error
	PauseRun(context.Context, int64, Run, Approval, Checkpoint) error
	ReviewRun(context.Context, int64, Run, string, string, bool) (Approval, error)
	ResumeRun(context.Context, int64, Run, string) (Run, Checkpoint, error)
	Approval(context.Context, int64, Run) (Approval, error)
	ExpireApproval(context.Context, int64, Run) (Run, error)
	UsageStatus(context.Context, int64) (UsageStatus, error)
	ToolStarted(context.Context, int64, ToolExecution) error
	ToolFinished(context.Context, int64, ToolExecution) error
	ToolExecutions(context.Context, int64, string) ([]ToolExecution, error)
}

func (r *Runtime) Profiles(ctx context.Context, after string, size uint32, available bool) ([]Profile, string, error) {
	if err := r.profileAccess(ctx, available); err != nil {
		return nil, "", err
	}
	if after != "" && !validID(after) {
		return nil, "", invalidRuntime("invalid profile cursor")
	}
	limit := listLimit(size)
	list, err := r.center.registry.Profiles(ctx, after, limit+1, available)
	next := ""
	if len(list) > limit {
		list, next = list[:limit], list[limit-1].ID
	}
	if available {
		list = slices.DeleteFunc(list, func(p Profile) bool {
			_, err := r.center.models.ResolveChat(ctx, p.ModelID)
			return err != nil
		})
		for i := range list {
			list[i].Prompt, list[i].Tools, list[i].Datasets = "", nil, nil
		}
	}
	return list, next, err
}

func (r *Runtime) Profile(ctx context.Context, id string) (Profile, error) {
	if err := r.profileAccess(ctx, false); err != nil {
		return Profile{}, err
	}
	if !validID(id) {
		return Profile{}, invalidRuntime("invalid Agent ID")
	}
	return r.center.registry.Profile(ctx, id)
}

func (r *Runtime) SaveProfile(ctx context.Context, p Profile, revision int32) (Profile, error) {
	if err := r.profileAccess(ctx, false); err != nil {
		return Profile{}, err
	}
	if p.ID == "" && revision == 0 {
		p.ID = uuid.NewString()
	} else if !validID(p.ID) || revision < 1 || revision == 1<<31-1 {
		return Profile{}, invalidRuntime("invalid Agent version")
	}
	p.Name, p.Prompt = strings.TrimSpace(p.Name), strings.TrimSpace(p.Prompt)
	if !validText(p.Name, 128) || len(p.Prompt) > 8192 || !utf8.ValidString(p.Prompt) || strings.ContainsRune(p.Prompt, 0) ||
		!validID(p.ModelID) || len(p.Datasets) > 50 || len(p.Tools) > 32 {
		return Profile{}, invalidRuntime("invalid Agent name, prompt, model or limits")
	}
	if p.Enabled {
		model, err := r.center.models.ResolveChat(ctx, p.ModelID)
		if err != nil || !slices.Contains(model.ApprovedClasses, modelcenter.Internal) {
			return Profile{}, invalidRuntime("an enabled Agent requires an approved LLM for internal data")
		}
	}
	bindings := make(map[DatasetBinding]bool)
	for _, scope := range p.Datasets {
		if !validText(scope.Source, 128) || !validText(scope.Dataset, 255) || bindings[scope] {
			return Profile{}, invalidRuntime("invalid or duplicate dataset binding")
		}
		if p.Enabled {
			allowed, _, err := r.auth.DatasetScope(ctx, scope.Source, []string{scope.Dataset})
			if err != nil || len(allowed) != 1 {
				return Profile{}, invalidRuntime("dataset binding is unavailable to the administrator")
			}
		}
		bindings[scope] = true
	}
	seen := make(map[string]bool)
	for _, name := range p.Tools {
		tool, ok := r.tools[name]
		if !ok || seen[name] {
			return Profile{}, invalidRuntime("invalid or duplicate tool binding")
		}
		if tool.target != (DatasetBinding{}) && !bindings[tool.target] {
			return Profile{}, v1.ErrorInvalidPayload("Tool %q requires Agent dataset %q under source %q", name, tool.target.Dataset, tool.target.Source)
		}
		if name == knowledgeTool {
			if len(bindings) == 0 {
				return Profile{}, invalidRuntime("knowledge_search requires a dataset binding")
			}
			for binding := range bindings {
				if _, ok := r.retrieval.Scope(binding.Source, binding.Dataset); !ok {
					return Profile{}, invalidRuntime("knowledge_search requires configured retrieval datasets")
				}
			}
		}
		seen[name] = true
	}
	p.Revision = revision + 1
	actor, _ := biz.AuthFromContext(ctx)
	if err := r.center.registry.SaveProfile(ctx, p, revision, actor); err != nil {
		return Profile{}, err
	}
	return p, nil
}

func (r *Runtime) DisableProfile(ctx context.Context, id string, revision int32) error {
	profile, err := r.Profile(ctx, id)
	if err != nil {
		return err
	}
	if revision != profile.Revision || revision == 1<<31-1 {
		return v1.ErrorVersionConflict("refresh Agent revision")
	}
	profile.Revision++
	profile.Enabled = false
	actor, _ := biz.AuthFromContext(ctx)
	return r.center.registry.SaveProfile(ctx, profile, revision, actor)
}

func (r *Runtime) profileAccess(ctx context.Context, available bool) error {
	if !r.limits.enabled {
		return v1.ErrorChatDisabled("configured Agent runtime is disabled")
	}
	if _, err := r.center.owner(ctx); err != nil {
		return err
	}
	permission := ManageAgentOperation
	if available {
		permission = string(authorization.RunAgent)
	}
	return r.auth.RequireUserOperation(ctx, permission)
}

func validText(text string, maxBytes int) bool {
	return text != "" && len(text) <= maxBytes && utf8.ValidString(text) &&
		!strings.ContainsFunc(text, unicode.IsControl) && strings.TrimSpace(text) == text
}

func invalidRuntime(message string) error { return v1.ErrorInvalidPayload("%s", message) }
func runtimeDenied() error                { return v1.ErrorSourceAccessDenied("Agent operation denied") }

func canonicalDigest(value any) string {
	data, _ := json.Marshal(value)
	return sha256Hex(data)
}
