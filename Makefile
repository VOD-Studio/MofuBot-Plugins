.PHONY: check test package ci

check:
	@test -z "$$(gofmt -l .)" || { gofmt -l .; exit 1; }
	go mod tidy -diff
	go vet ./...
	shellcheck scripts/*.sh

test:
	go test -race ./...

package:
	go run ./scripts/bundle
	bash scripts/release.sh --preview

ci: check test
	go run ./scripts/bundle -new
	bash scripts/release.sh --preview
