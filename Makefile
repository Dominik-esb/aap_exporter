.PHONY: build test lint clean docker-build docker-push docker-buildx-push

REGISTRY  ?= dominikesb
IMAGE     ?= aap-exporter
TAG       ?= latest
PLATFORMS ?= linux/amd64,linux/arm64

build:
	go build -o bin/aap_exporter ./cmd/aap_exporter/

test:
	go test ./... -race -count=1

lint:
	go vet ./...

clean:
	rm -rf bin/

docker-build:
	docker build -t $(IMAGE):$(TAG) .

docker-push:
	docker push $(IMAGE):$(TAG)

docker-buildx-push:
	docker buildx build \
	  --platform $(PLATFORMS) \
	  --tag $(REGISTRY)/$(IMAGE):$(TAG) \
	  --push \
	  .
