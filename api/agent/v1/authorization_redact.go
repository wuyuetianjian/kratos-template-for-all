package v1

func (*PutSourcePolicyRequest) Redact() string       { return "[authorization policy redacted]" }
func (*SubmitIdentityRequest) Redact() string        { return "[external identity evidence redacted]" }
func (*ReviewIdentityRequest) Redact() string        { return "[external identity review redacted]" }
func (*CheckPermissionRequest) Redact() string       { return "[authorization target redacted]" }
func (*BatchCheckPermissionsRequest) Redact() string { return "[authorization targets redacted]" }
func (*GetDatasetScopeRequest) Redact() string       { return "[authorization scope redacted]" }
