package agent

import v1 "github.com/wuyuetianjian/kratos-template-for-all/api/agent/v1"

func businessPageContext(page string) (string, error) {
	var subject string
	switch page {
	case "":
		return "", nil
	case "admin_dashboard":
		subject = "administration overview"
	case "admin_users":
		subject = "user administration"
	case "admin_roles":
		subject = "role administration"
	case "admin_permissions":
		subject = "permission administration"
	case "admin_sessions":
		subject = "session administration"
	default:
		return "", v1.ErrorInvalidPayload("unknown business page context")
	}
	return "Business page context: the user opened the assistant from the " + subject + " page. No business records are attached.", nil
}
