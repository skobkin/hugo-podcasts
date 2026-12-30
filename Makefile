# Run "make setup" once; every other target works offline.

HUGO_VERSION := v0.173.0
HUGO := $(CURDIR)/.tools/bin/hugo
PODCASTS := go run ./cmd/podcasts
export GOFLAGS := -mod=readonly
# The S3 publisher requires a version of this module. Fetch it from its own
# server and not through public proxies.
export GOPRIVATE := git.skobk.in

# Fails on unformatted files in the given directories and if gofmt itself fails.
gofmt-check = @files=$$(gofmt -l $(1)) || exit 1; test -z "$$files" || { echo "gofmt needed:"; echo "$$files"; exit 1; }

.PHONY: setup setup-main check check-main fmt fmt-main fmt-publish vet vet-main \
	vet-publish test test-publish test-large test-s3 test-browser example serve serve-local fixtures clean

setup: setup-main ## Install the pinned Hugo and fetch dependencies (needs network access)
	cd publish-s3 && GOWORK=off go mod download

setup-main: ## The same without the S3 publisher
	go mod download
	GOBIN=$(CURDIR)/.tools/bin CGO_ENABLED=0 go install github.com/gohugoio/hugo@$(HUGO_VERSION)
	cd exampleSite && $(HUGO) config >/dev/null # fills Hugo's own module cache
	cd exampleLocalSite && $(HUGO) config >/dev/null

check: check-main fmt-publish vet-publish test-publish ## Run every check

check-main: fmt-main vet-main test example ## Run the checks without the S3 publisher

fmt: fmt-main fmt-publish

fmt-main:
	$(call gofmt-check,cmd internal)

fmt-publish:
	$(call gofmt-check,publish-s3)

vet: vet-main vet-publish

vet-main:
	go vet ./...

vet-publish:
	cd publish-s3 && go vet ./...

test: $(HUGO)
	go test ./...

test-publish: ## Test the S3 publisher with this checkout and with the version it requires
	cd publish-s3 && go test ./...
	cd publish-s3 && GOWORK=off go test ./...

test-s3: $(HUGO) ## Test uploads to a real S3 server in a local container; needs Docker
	cd publish-s3 && PUBLISH_S3_TEST=1 go test -count=1 -timeout 15m -run '^TestS3' -v .

test-large: $(HUGO) ## Test files above 4 GiB; needs about 10 GB below TMPDIR
	PODCASTS_LARGE_TEST=1 go test -count=1 -timeout 30m -run '^TestHuge' -v ./internal/build

test-browser: $(HUGO) ## Test the player in browsers in a local container; needs Docker
	PODCASTS_BROWSER_TEST=1 go test -count=1 -timeout 30m -run '^TestBrowser$$' -v ./internal/build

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
