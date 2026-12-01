ARG TEMPERATE_GO_IMAGE=golang:1.26.4
ARG TEMPERATE_RUNTIME_IMAGE=gcr.io/distroless/static-debian12:nonroot

FROM ${TEMPERATE_GO_IMAGE} AS builder

WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
ARG TEMPERATE_BUILD_VERSION
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-X main.Version=${TEMPERATE_BUILD_VERSION}" -o /out/temperate ./cmd/temperate

FROM ${TEMPERATE_RUNTIME_IMAGE}
WORKDIR /app
COPY --from=builder /out/temperate /app/temperate
USER 65532:65532
EXPOSE 8000 9000
ENTRYPOINT ["/app/temperate"]
CMD ["-conf", "/data/conf/config.yaml"]
