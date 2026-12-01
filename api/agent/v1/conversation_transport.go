package v1

const OperationAgentConversationServiceChat = "/agent.v1.AgentConversationService/Chat"

func (*ChatRequest) Redact() string { return "[conversation content redacted]" }

func (*CreateConversationRequest) Redact() string { return "[conversation title redacted]" }
