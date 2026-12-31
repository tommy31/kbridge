GO        ?= go
BIN       := bin/kbridge
COVER_MIN := 85

# Tools are pinned and run through "go run", so that no system install is needed.
GOLANGCI_LINT_VERSION := v2.15.0
ENVTEST_VERSION       := v0.25.3
ENVTEST_K8S_VERSION   := 1.37.0
GOLANGCI_LINT         := $(GO) run github.com/golangci/golangci-lint/v2/cmd/golangci-lint@$(GOLANGCI_LINT_VERSION)
ENVTEST               := $(GO) run sigs.k8s.io/controller-runtime/tools/setup-envtest@$(ENVTEST_VERSION)

.PHONY: build fmt vet lint test test-docs cover bench load check manifests test-worker test-release-notes test-changes test-chart

build:
	CGO_ENABLED=0 $(GO) build -trimpath -ldflags="-s -w" -o $(BIN) ./cmd/kbridge

fmt:
	$(GO) fmt ./...

vet:
	$(GO) vet ./...

lint:
	$(GOLANGCI_LINT) run ./...

# The target fails rather than silently skipping the integration tests when setup-envtest cannot provide the binaries.
test:
	@assets="$$($(ENVTEST) use $(ENVTEST_K8S_VERSION) -p path)" && [ -n "$$assets" ] || { echo "setup-envtest could not provide Kubernetes $(ENVTEST_K8S_VERSION) binaries"; exit 1; }; \
	KUBEBUILDER_ASSETS="$$assets" $(GO) test -race -coverprofile=coverage.out ./...

# The tests that read the documentation and its examples, for a change that touches nothing else.
test-docs:
	@assets="$$($(ENVTEST) use $(ENVTEST_K8S_VERSION) -p path)" && [ -n "$$assets" ] || { echo "setup-envtest could not provide Kubernetes $(ENVTEST_K8S_VERSION) binaries"; exit 1; }; \
	KUBEBUILDER_ASSETS="$$assets" $(GO) test ./internal/controller -run 'TestDoc|TestKroExamples'

cover: test
	@$(GO) tool cover -func=coverage.out | awk -v min=$(COVER_MIN) '/^total:/ { sub("%", "", $$3); if ($$3 + 0 < min) { printf "coverage %s%% is below %s%%\n", $$3, min; exit 1 } printf "coverage %s%%\n", $$3 }'

# The benchmarks of the internal packages. They are not part of check, and the test targets never run them.
bench:
	$(GO) test -run '^$$' -bench . -benchmem ./internal/...

# The load scenarios of internal/loadtest, on envtest. LOAD_ARGS takes their flags, such as "-objects=5000 -scenario=create,drift".
load:
	@assets="$$($(ENVTEST) use $(ENVTEST_K8S_VERSION) -p path)" && [ -n "$$assets" ] || { echo "setup-envtest could not provide Kubernetes $(ENVTEST_K8S_VERSION) binaries"; exit 1; }; \
	KUBEBUILDER_ASSETS="$$assets" $(GO) test -v -tags load -run TestLoad -timeout 180m ./internal/loadtest -args $(LOAD_ARGS)

# This target regenerates the CRDs and RBAC of the shipped providers, for the kustomize manifests and for the Helm chart.
manifests:
	$(GO) run ./cmd/kbridge gen --descriptors providers --namespace kbridge --service-account kbridge > deploy/generated.yaml
	cp deploy/generated.yaml charts/kbridge/files/generated.yaml

# The Node test runner covers the authentication Worker in front of the site.
test-worker:
	node --test site/worker/index.test.mjs

# Fixed commits check the sections of the release note that the CI publishes on a tag.
test-release-notes:
	sh .github/release-notes_test.sh

# Fixed lists of paths check what a change makes the CI run.
test-changes:
	sh .github/changes_test.sh

# The chart is linted, then rendered with the values that change its manifests.
test-chart:
	helm lint --strict charts/kbridge
	sh charts/kbridge/tests/render_test.sh

check: fmt vet lint cover test-worker test-release-notes test-changes test-chart
