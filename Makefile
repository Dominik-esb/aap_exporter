.PHONY: build test lint clean

build:
	go build -o bin/aap_exporter ./cmd/aap_exporter/

test:
	go test ./... -race -count=1

lint:
	go vet ./...

clean:
	rm -rf bin/
