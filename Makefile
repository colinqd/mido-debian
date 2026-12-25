.PHONY: fmt vet test check

fmt:
	gofmt -w ./cmd ./internal

vet:
	go vet ./...

test:
	go test -race ./...

check: fmt vet test
