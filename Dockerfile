# Stage 1 — build
FROM golang:1.23-alpine AS builder

WORKDIR /src

COPY go.mod go.sum ./
RUN go mod download

COPY . .
RUN CGO_ENABLED=0 GOOS=linux GOARCH=amd64 \
    go build -trimpath -ldflags="-s -w" -o /aap_exporter ./cmd/aap_exporter/

# Stage 2 — minimal runtime image
FROM gcr.io/distroless/static:nonroot

COPY --from=builder /aap_exporter /aap_exporter

EXPOSE 9269

USER nonroot:nonroot

ENTRYPOINT ["/aap_exporter"]
