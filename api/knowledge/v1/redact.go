package v1

func (*MutationRequest) Redact() string  { return "[knowledge mutation redacted]" }
func (*BatchRequest) Redact() string     { return "[knowledge batch redacted]" }
func (*DirectoryRequest) Redact() string { return "[knowledge directory redacted]" }
func (*SyncRequest) Redact() string      { return "[knowledge sync redacted]" }
