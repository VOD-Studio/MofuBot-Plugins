.PHONY: check audit test capabilities package preview smoke catalog ci

check:
	@test -z "$$(gofmt -l .)" || { gofmt -l .; exit 1; }
	go mod tidy -diff
	go mod verify
	go vet ./...
	shellcheck scripts/*.sh
	bash scripts/test-release-plan.sh
	bash scripts/test-release-notes.sh
	go run actionlint.kjanat.dev/cmd/actionlint@v1.17.1

audit:
	go run golang.org/x/vuln/cmd/govulncheck@v1.6.0 ./...

test:
	go test -race ./...

capabilities:
	UPDATE=1 go test ./scripts/bundle -run TestPlugins

package:
	go run ./scripts/bundle
	bash scripts/release.sh --preview

preview:
	go run ./scripts/bundle -new
	bash scripts/release.sh --preview

smoke: preview
	bash scripts/host-smoke.sh

catalog:
	bash scripts/release.sh --catalog

ci: check audit test smoke
