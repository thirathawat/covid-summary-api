.PHONY: dev build test verify lint vuln image

tags := nomsgpack

dev:
	go run -tags=$(tags) .

build:
	go build -mod=readonly -tags=$(tags) -trimpath -o covid-summary-api .

test:
	go vet -tags=$(tags) ./...
	go test -tags=$(tags) -race -count=1 -cover ./...

verify: test vuln
	go mod tidy -diff
	go mod verify
	go run github.com/rhysd/actionlint/cmd/actionlint@v1.7.12 .github/workflows/ci.yml
	go build -mod=readonly -tags=$(tags) ./...

lint:
	golangci-lint fmt --diff
	golangci-lint run ./...

vuln:
	go run golang.org/x/vuln/cmd/govulncheck@v1.11.0 -tags=$(tags) ./...

image:
	docker build -t covid-summary-api:local .
