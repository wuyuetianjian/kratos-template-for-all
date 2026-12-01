package v1

func (*CreateModelRequest) Redact() string    { return "[model definition and credential redacted]" }
func (*RotateModelKeyRequest) Redact() string { return "[model credential redacted]" }

func (*UpdateModelRequest) Redact() string { return "[model definition redacted]" }
