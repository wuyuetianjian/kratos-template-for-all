package v1

func (*SaveAgentRequest) Redact() string { return "[Agent configuration redacted]" }
func (*RunApproval) Redact() string      { return "[Agent approval details redacted]" }

const OperationAgentRegistryServiceResumeRun = "/agent.v1.AgentRegistryService/ResumeRun"
