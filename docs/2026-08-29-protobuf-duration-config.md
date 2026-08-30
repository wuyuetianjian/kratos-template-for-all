# Protobuf Duration Config

## Scope

Fix startup configuration samples that use Go-style duration values for fields
declared as `google.protobuf.Duration` in `internal/conf/conf.proto`.

## Requirements

- Local `configs/config.yaml` must load through Kratos config scanning without
  panicking on duration fields.
- Duration values for protobuf-backed config fields must use protobuf JSON
  duration syntax, such as `1s`, `0.2s`, or `3600s`.
- Documentation examples must match the accepted runtime syntax for
  `conn_max_lifetime` and `jwt_ttl`.

## Validation

- Run the backend test suite or at least the command package tests after the
  config examples are updated.
