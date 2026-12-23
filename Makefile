# Run "make setup" once; every other target works offline.

HUGO_VERSION := v0.173.0
HUGO := $(CURDIR)/.tools/bin/hugo
PODCASTS := go run ./cmd/podcasts
export GOFLAGS := -mod=readonly
# The S3 publisher requires a version of this module. Fetch it from its own
# server and not through public proxies.
export GOPRIVATE := git.skobk.in

.PHONY: setup check fmt vet test test-publish test-large test-s3 example serve serve-local fixtures clean

setup: ## Install the pinned Hugo and fetch dependencies (needs network access)
	go mod download
	GOBIN=$(CURDIR)/.tools/bin CGO_ENABLED=0 go install github.com/gohugoio/hugo@$(HUGO_VERSION)
	cd exampleSite && $(HUGO) config >/dev/null # fills Hugo's own module cache
	cd exampleLocalSite && $(HUGO) config >/dev/null
	cd publish-s3 && GOWORK=off go mod download

check: fmt vet test test-publish example ## Run every check

fmt:
	@files=$$(gofmt -l cmd internal publish-s3); test -z "$$files" || { echo "gofmt needed:"; echo "$$files"; exit 1; }

vet:
	go vet ./...
	cd publish-s3 && go vet ./...

test: $(HUGO)
	go test ./...

test-publish: ## Test the S3 publisher with this checkout and with the version it requires
	cd publish-s3 && go test ./...
	cd publish-s3 && GOWORK=off go test ./...

test-s3: $(HUGO) ## Test uploads to a real S3 server in a local container; needs Docker
	cd publish-s3 && PUBLISH_S3_TEST=1 go test -count=1 -timeout 15m -run '^TestS3' -v .

test-large: $(HUGO) ## Test a 5 GiB asset; needs about 10 GB below TMPDIR
	PODCASTS_LARGE_TEST=1 go test -count=1 -timeout 30m -run '^TestHugeAsset$$' -v ./internal/build

example: $(HUGO) ## Build and verify the example sites
	$(PODCASTS) build --site exampleSite --hugo $(HUGO)
	$(PODCASTS) build --site exampleLocalSite --hugo $(HUGO)

serve: $(HUGO) ## Preview the example site, including drafts
	$(PODCASTS) serve --site exampleSite --hugo $(HUGO)

serve-local: $(HUGO) ## Preview the local-only example site
	$(PODCASTS) serve --site exampleLocalSite --hugo $(HUGO)

fixtures: ## Regenerate the synthetic media of the example sites
	go run ./internal/fixtures example exampleSite/media
	go run ./internal/fixtures local exampleLocalSite/media

clean:
	rm -rf exampleSite/build exampleLocalSite/build

$(HUGO):
	@echo "Hugo $(HUGO_VERSION) is not installed; run: make setup" >&2; exit 1
