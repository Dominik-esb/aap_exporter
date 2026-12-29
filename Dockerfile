# Stage 1 — build
FROM --platform=$BUILDPLATFORM golang:1.26-alpine AS builder

ARG TARGETOS
ARG TARGETARCH

WORKDIR /src

COPY go.mod go.sum vendor/ ./
COPY . .
RUN CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} \
    go build -mod=vendor -trimpath -ldflags="-s -w" -o /aap_exporter ./cmd/aap_exporter/

# Stage 2 — minimal runtime image
FROM gcr.io/distroless/static:nonroot

COPY --from=builder /aap_exporter /aap_exporter

EXPOSE 9269

USER nonroot:nonroot

ENTRYPOINT ["/aap_exporter"]
