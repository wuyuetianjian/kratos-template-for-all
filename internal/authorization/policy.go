package authorization

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"slices"
	"strconv"
	"strings"
	"unicode"

	v1 "github.com/wuyuetianjian/kratos-template-for-all/api/agent/v1"
)

const (
	actionView     = "view"
	actionRetrieve = "retrieve"
	actionRead     = "read"
	actionDownload = "download"
	actionIngest   = "ingest"
	actionPublish  = "publish_acl"
	actionTool     = "tool_execute"
)

type resourceKey struct{ dataset, resource string }

type permissionSet struct {
	ID     string
	Levels [][]Rule
}

type compiledSource struct {
	Source
	datasets  map[string]Dataset
	resources map[resourceKey]Resource
	sets      map[resourceKey]*permissionSet
}

func compile(source Source) (*compiledSource, error) {
	policy := &compiledSource{
		Source: source, datasets: make(map[string]Dataset), resources: make(map[resourceKey]Resource),
		sets: make(map[resourceKey]*permissionSet),
	}
	if !sourceID(source.ID) || !validIngestionPolicy(source) || !validDirectory(source) || (source.Inheritance != "deny_overrides" && source.Inheritance != "nearest" && source.Inheritance != "provider") ||
		(source.Mode == "local" && source.Inheritance == "provider") {
		return nil, invalidPolicy()
	}
	for _, dataset := range source.Datasets {
		if !identifier(dataset.ID) || policy.hasDataset(dataset.ID) || !validRules(dataset.Rules, source.Mode != "local") {
			return nil, invalidPolicy()
		}
		policy.datasets[dataset.ID] = dataset
	}
	if source.Ingestion != nil && source.Ingestion.IdentityDatasetID != "" &&
		!policy.hasDataset(source.Ingestion.IdentityDatasetID) {
		return nil, invalidPolicy()
	}
	for _, resource := range source.Resources {
		key := resourceKey{resource.DatasetID, resource.ID}
		if !policy.hasDataset(resource.DatasetID) || !identifier(resource.ID) || !resourceKind(resource.Kind) ||
			resource.ContentVersion < 1 || resource.ACLVersion < 1 ||
			!validRules(resource.Rules, source.Mode != "local") || slices.ContainsFunc(resource.Rules, func(rule Rule) bool {
			return rule.Action == ActionManageKnowledge
		}) {
			return nil, invalidPolicy()
		}
		if _, exists := policy.resources[key]; exists {
			return nil, invalidPolicy()
		}
		policy.resources[key] = resource
	}
	dedup := make(map[string]*permissionSet)
	for key, resource := range policy.resources {
		set, err := policy.permissionSet(resource)
		if err != nil {
			return nil, err
		}
		if existing := dedup[set.ID]; existing != nil {
			set = existing
		} else {
			dedup[set.ID] = set
		}
		policy.sets[key] = set
	}
	for _, scope := range source.Accounts {
		if !numericID(scope.AccountID) || !policy.hasDataset(scope.DatasetID) ||
			!validActions(scope.Actions, func(action string) bool { return IngestionOperation(action) != "" }) {
			return nil, invalidPolicy()
		}
	}
	for _, scope := range source.Agents {
		if !identifier(scope.AgentID) || !identifier(scope.Tool) || !policy.hasDataset(scope.DatasetID) ||
			!validActions(scope.Actions, readAction) {
			return nil, invalidPolicy()
		}
	}
	for _, grant := range source.SimulatedGrants {
		resource, exists := policy.resources[resourceKey{grant.DatasetID, grant.ResourceID}]
		if source.Mode != "simulated" || !identifier(grant.Subject) || !exists || !readAction(grant.Action) ||
			grant.ACLVersion != resource.ACLVersion || grant.ContentVersion != resource.ContentVersion {
			return nil, invalidPolicy()
		}
	}
	return policy, nil
}

func (p *compiledSource) hasDataset(id string) bool {
	_, ok := p.datasets[id]
	return ok
}

func (p *compiledSource) permissionSet(resource Resource) (*permissionSet, error) {
	var levels [][]Rule
	visited := make(map[string]bool)
	node := resource
	inherit := true
	for depth := 0; ; depth++ {
		// Bound path expansion and reject loops, including edges behind an override.
		if depth == 128 || visited[node.ID] {
			return nil, invalidPolicy()
		}
		visited[node.ID] = true
		if inherit {
			rules := make([]Rule, 0, len(node.Rules))
			for _, rule := range node.Rules {
				if depth == 0 || rule.Inherit {
					rules = append(rules, rule)
				}
			}
			slices.SortFunc(rules, func(a, b Rule) int { return strings.Compare(ruleKey(a), ruleKey(b)) })
			levels = append(levels, rules)
			inherit = !node.StopInheritance
		}
		if node.ParentID == "" {
			if node.Kind == "attachment" {
				return nil, invalidPolicy()
			}
			break
		}
		parent, ok := p.resources[resourceKey{resource.DatasetID, node.ParentID}]
		if !ok || !validParent(node.Kind, parent.Kind) {
			return nil, invalidPolicy()
		}
		node = parent
	}
	canonical, _ := json.Marshal(struct {
		Source, Dataset, Inheritance string
		Levels                       [][]Rule
	}{p.ID, resource.DatasetID, p.Inheritance, levels})
	digest := sha256.Sum256(canonical)
	return &permissionSet{ID: hex.EncodeToString(digest[:]), Levels: levels}, nil
}

func (p *compiledSource) resourceActive(resource Resource) bool {
	for {
		if !resource.Active {
			return false
		}
		if resource.ParentID == "" {
			return true
		}
		resource = p.resources[resourceKey{resource.DatasetID, resource.ParentID}]
	}
}

func validParent(child, parent string) bool {
	if child == "attachment" {
		return parent == "page" || parent == "file"
	}
	return parent == "directory" || (child == "page" && parent == "page")
}

func resourceKind(value string) bool {
	return value == "directory" || value == "page" || value == "file" || value == "attachment"
}

func ruleKey(rule Rule) string {
	return rule.SubjectType + "\x00" + rule.SubjectID + "\x00" + rule.Action + "\x00" + rule.Effect + strconv.FormatBool(rule.Inherit)
}

func validRules(rules []Rule, external bool) bool {
	seen := make(map[string]bool)
	for _, rule := range rules {
		key := ruleKey(rule)
		if seen[key] || !validAction(rule.Action) || (rule.Effect != "allow" && rule.Effect != "deny") {
			return false
		}
		seen[key] = true
		switch rule.SubjectType {
		case "authenticated":
			if rule.SubjectID != "" {
				return false
			}
		case "user", "service_account", "role", "organization":
			if !numericID(rule.SubjectID) {
				return false
			}
		case "external_user", "external_group":
			if !external || !identifier(rule.SubjectID) {
				return false
			}
		default:
			return false
		}
	}
	return true
}

func validActions(actions []string, filter func(string) bool) bool {
	if len(actions) == 0 {
		return false
	}
	seen := make(map[string]bool)
	for _, action := range actions {
		if seen[action] || !filter(action) {
			return false
		}
		seen[action] = true
	}
	return true
}

func validAction(action string) bool {
	return readAction(action) || IngestionOperation(action) != "" || action == ActionManageKnowledge
}

func readAction(action string) bool {
	switch action {
	case actionView, actionRetrieve, actionRead, actionDownload, actionTool:
		return true
	default:
		return false
	}
}

func sourceID(value string) bool {
	return value != "" && len(value) <= 128 && strings.Trim(value, "abcdefghijklmnopqrstuvwxyz0123456789_-") == ""
}

func identifier(value string) bool {
	return value != "" && len(value) <= 255 && strings.TrimSpace(value) == value &&
		!strings.ContainsFunc(value, unicode.IsControl)
}

func numericID(value string) bool {
	id, err := strconv.ParseInt(value, 10, 64)
	return err == nil && id > 0 && strconv.FormatInt(id, 10) == value
}

func invalidPolicy() error {
	return v1.ErrorInvalidSourcePolicy("invalid authorization source policy")
}
