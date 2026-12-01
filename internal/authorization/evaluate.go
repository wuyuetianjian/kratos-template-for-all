package authorization

import (
	"context"
	"slices"
	"strconv"
)

func platformAllowed(ctx context.Context, actor Actor, action string) bool {
	if actor.ServiceAccount {
		operation := IngestionOperation(action)
		return operation != "" && has(ctx, actor, operation)
	}
	switch action {
	case ActionManageKnowledge:
		return has(ctx, actor, ManageKnowledgeOperation)
	case actionView, actionRetrieve, actionRead, actionDownload:
		return has(ctx, actor, string(ReadKnowledge))
	case actionTool:
		return has(ctx, actor, ToolOperation) && has(ctx, actor, string(ReadKnowledge))
	}
	return false
}

func effect(rules []Rule, actor Actor, binding Binding, action string) string {
	allowed := false
	for _, rule := range rules {
		if rule.Action != action || !matches(rule, actor, binding) {
			continue
		}
		if rule.Effect == "deny" {
			return "deny"
		}
		allowed = true
	}
	if allowed {
		return "allow"
	}
	return ""
}

func resourceAllowed(levels [][]Rule, mode string, actor Actor, binding Binding, action string) bool {
	allowed := mode == "provider"
	for _, rules := range levels {
		switch result := effect(rules, actor, binding, action); result {
		case "deny":
			return false
		case "allow":
			if mode == "nearest" {
				return true
			}
			allowed = true
		}
	}
	return allowed
}

func matches(rule Rule, actor Actor, binding Binding) bool {
	id := strconv.FormatInt(actor.ID, 10)
	switch rule.SubjectType {
	case "authenticated":
		return !actor.ServiceAccount
	case "user":
		return !actor.ServiceAccount && id == rule.SubjectID
	case "service_account":
		return actor.ServiceAccount && id == rule.SubjectID
	case "role":
		for _, role := range actor.Roles {
			if strconv.FormatInt(role.ID, 10) == rule.SubjectID {
				return true
			}
		}
	case "organization":
		if actor.ServiceAccount {
			return false
		}
		orgID, _ := strconv.ParseInt(rule.SubjectID, 10, 64)
		return actor.Organization == orgID || (rule.Inherit && slices.Contains(actor.Ancestors, orgID))
	case "external_user":
		return !actor.ServiceAccount && binding.Status == StatusVerified && rule.SubjectID == binding.Subject
	case "external_group":
		return !actor.ServiceAccount && binding.Status == StatusVerified && slices.Contains(binding.Groups, rule.SubjectID)
	}
	return false
}
