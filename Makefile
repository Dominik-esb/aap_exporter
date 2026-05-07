.PHONY: build test lint clean docker-build docker-push

IMAGE ?= aap_exporter
TAG   ?= latest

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
