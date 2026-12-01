package authorization

import (
	"encoding/json"
	"slices"
)

const (
	ActionIngest       = actionIngest
	ActionPublish      = actionPublish
	ActionDelete       = "delete"
	ActionMove         = "move"
	ActionRevoke       = "revoke"
	ActionIdentitySync = "identity_sync"
	ActionGroupSync    = "group_sync"
	ActionTaskRead     = "task_read"
	ActionSync         = "sync"
)

type IngestionPolicy struct {
	PermissionMode    string `json:"permission_mode"`
	MinClassification string `json:"min_classification"`
	AllowRecreate     bool   `json:"allow_recreate"`
	AllowFullSync     bool   `json:"allow_full_sync"`
	IdentityDatasetID string `json:"identity_dataset_id"`
}

type DirectoryIdentity struct {
	Subject string `json:"subject"`
	Issuer  string `json:"issuer"`
	Active  bool   `json:"active"`
}

type DirectoryGroup struct {
	ID       string   `json:"id"`
	Subjects []string `json:"subjects"`
	Groups   []string `json:"groups"`
}

type Directory struct {
	IdentityVersion int64               `json:"identity_version"`
	GroupVersion    int64               `json:"group_version"`
	Identities      []DirectoryIdentity `json:"identities"`
	Groups          []DirectoryGroup    `json:"groups"`
	RevokedAt       map[string]int64    `json:"revoked_at"`
}

func IngestionOperation(action string) string {
	switch action {
	case ActionIngest:
		return string(Ingest)
	case ActionPublish:
		return string(PublishACL)
	case ActionDelete, ActionMove, ActionRevoke, ActionIdentitySync, ActionGroupSync, ActionTaskRead, ActionSync:
		return "ai.knowledge." + action
	default:
		return ""
	}
}

func ClassificationRank(class string) int {
	switch class {
	case "public":
		return 1
	case "internal":
		return 2
	case "confidential":
		return 3
	case "restricted":
		return 4
	}
	return 0
}

// ValidateIngestionSource applies the same ACL/tree validation used by P04
// before a caller-controlled snapshot is committed to the shared authority.
func (c *Center) ValidateIngestionSource(source Source) error {
	if !c.enabled || !c.sourceModeValid(source) || !c.policySize(source) {
		return invalidPolicy()
	}
	_, err := compile(source)
	return err
}

func validIngestionPolicy(source Source) bool {
	p := source.Ingestion
	if p == nil {
		return source.Directory == nil
	}
	if ClassificationRank(p.MinClassification) == 0 ||
		(p.IdentityDatasetID != "" && (source.Mode == "local" || !identifier(p.IdentityDatasetID))) {
		return false
	}
	switch p.PermissionMode {
	case "platform_managed":
		return source.Mode == "local"
	case "source_authoritative":
		return source.Mode != "local"
	case "live_authorization":
		return source.Mode != "local" && source.Inheritance == "provider"
	default:
		return false
	}
}

func (source Source) EffectiveBinding(binding Binding) Binding {
	if source.Ingestion == nil || source.Ingestion.IdentityDatasetID == "" || source.Mode == "local" || binding.Status != StatusVerified {
		return binding
	}
	directory := source.Directory
	if directory == nil || directory.IdentityVersion < 1 ||
		!slices.ContainsFunc(directory.Identities, func(item DirectoryIdentity) bool {
			return item.Subject == binding.Subject && item.Issuer == source.IdentityDomain && item.Active
		}) || binding.DirectoryVersion < directory.RevokedAt[binding.Subject] {
		binding.Status = StatusRevoked
		return binding
	}
	binding.Groups = effectiveGroups(binding.Subject, directory.Groups)
	return binding
}

func effectiveGroups(subject string, groups []DirectoryGroup) []string {
	member := make(map[string]bool)
	for range len(groups) {
		changed := false
		for _, group := range groups {
			if member[group.ID] {
				continue
			}
			if slices.Contains(group.Subjects, subject) || slices.ContainsFunc(group.Groups, func(id string) bool { return member[id] }) {
				member[group.ID], changed = true, true
			}
		}
		if !changed {
			break
		}
	}
	result := make([]string, 0, len(member))
	for id := range member {
		result = append(result, id)
	}
	slices.Sort(result)
	return result
}

func validDirectory(source Source) bool {
	if source.Directory == nil {
		return true
	}
	identities := make(map[string]bool)
	for _, item := range source.Directory.Identities {
		if !identifier(item.Subject) || item.Issuer != source.IdentityDomain || identities[item.Subject] {
			return false
		}
		identities[item.Subject] = true
	}
	groups := make(map[string]DirectoryGroup)
	for _, item := range source.Directory.Groups {
		if !identifier(item.ID) || groups[item.ID].ID != "" ||
			slices.ContainsFunc(item.Subjects, func(subject string) bool { return !identities[subject] }) {
			return false
		}
		groups[item.ID] = item
	}
	visited := make(map[string]int)
	var visit func(string, int) bool
	visit = func(id string, depth int) bool {
		if depth >= 128 || groups[id].ID == "" || visited[id] == 1 {
			return false
		}
		if visited[id] == 2 {
			return true
		}
		visited[id] = 1
		for _, child := range groups[id].Groups {
			if !visit(child, depth+1) {
				return false
			}
		}
		visited[id] = 2
		return true
	}
	for id := range groups {
		if !visit(id, 0) {
			return false
		}
	}
	return true
}

func sameIngestionPolicy(a, b *IngestionPolicy) bool {
	first, _ := json.Marshal(a)
	second, _ := json.Marshal(b)
	return string(first) == string(second)
}
