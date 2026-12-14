BINARY_NAME ?= genshin-cleaner-backend.exe
export GOAMD64 ?= v2

.PHONY: lint lint-fix test build clean security ci release dry-release

lint:
	go run github.com/golangci/golangci-lint/v2/cmd/golangci-lint@latest run

lint-fix:
	go run github.com/golangci/golangci-lint/v2/cmd/golangci-lint@latest run --fix

test:
	go test $(if $(filter 1,$(shell go env CGO_ENABLED)),-race) ./...

build: export GOOS = windows
build: export GOARCH = amd64
build: export CGO_ENABLED = 0
build:
	go tool rsrc -arch $(GOARCH) -manifest backend.manifest -o cmd/genshin-cleaner/rsrc_windows_$(GOARCH).syso
	go build -mod=readonly -trimpath -ldflags "-s -w" -o "$(BINARY_NAME)" ./cmd/genshin-cleaner

clean:
	rm -f "$(BINARY_NAME)" cmd/genshin-cleaner/rsrc_windows_*.syso

security:
	go run golang.org/x/vuln/cmd/govulncheck@latest ./...

ci: lint test security build

release:
	goreleaser release --clean

dry-release:
	goreleaser release --snapshot --clean
