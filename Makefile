.PHONY: build test lint fmt clean docker-build docker-push docker-buildx-push up-mock down

VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)

REGISTRY  ?= dominikesb
IMAGE     ?= aap-exporter
TAG       ?= latest
PLATFORMS ?= linux/amd64,linux/arm64

build:
	go build -trimpath -ldflags "-s -w -X main.version=$(VERSION)" -o bin/aap_exporter ./cmd/aap_exporter/

test:
	go test ./... -race -count=1

lint:
	go vet ./...

fmt:
	@out=$$(gofmt -l cmd internal); if [ -n "$$out" ]; then echo "gofmt needed:"; echo "$$out"; exit 1; fi

clean:
	rm -rf bin/

docker-build:
	docker build --build-arg VERSION=$(VERSION) -t $(IMAGE):$(TAG) .

docker-push:
	docker push $(IMAGE):$(TAG)

docker-buildx-push:
	docker buildx build \
	  --build-arg VERSION=$(VERSION) \
	  --platform $(PLATFORMS) \
	  --tag $(REGISTRY)/$(IMAGE):$(TAG) \
	  --push \
	  .

# Grafana + mock AAP + exporter: http://localhost:3000
up-mock:
	docker compose --profile mock up -d --build

down:
	docker compose --profile mock --profile real down
