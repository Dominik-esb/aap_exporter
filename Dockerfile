# Stage 1 — build
FROM --platform=$BUILDPLATFORM golang:1.26-alpine AS builder

ARG TARGETOS
ARG TARGETARCH
ARG VERSION=dev

WORKDIR /src

COPY . .
RUN CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} \
    go build -mod=vendor -trimpath -ldflags="-s -w -X main.version=${VERSION}" -o /aap_exporter ./cmd/aap_exporter/

# Stage 2 — minimal runtime image
FROM gcr.io/distroless/static:nonroot

COPY --from=builder /aap_exporter /aap_exporter

# /healthz and /readyz
EXPOSE 9269

USER nonroot:nonroot

ENTRYPOINT ["/aap_exporter"]
