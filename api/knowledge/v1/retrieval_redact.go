package v1

func (*SearchRequest) Redact() string { return "[knowledge search query redacted]" }
func (*SearchHit) Redact() string     { return "[knowledge hit redacted]" }
func (*SearchReply) Redact() string   { return "[knowledge hits redacted]" }
