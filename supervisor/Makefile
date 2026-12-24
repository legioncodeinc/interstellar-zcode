GO ?= go
OUT ?= ./packaging/dist
ARCH ?= current
PACKAGE_TOOL := ./packaging/cmd/supervisor-package
OFFLINE_GO := GOPROXY=off GOTOOLCHAIN=local $(GO)

.PHONY: package package-test package-integration package-verify

package:
	$(OFFLINE_GO) run $(PACKAGE_TOOL) build --source . --out "$(OUT)" --arch "$(ARCH)"

package-test:
	$(OFFLINE_GO) test ./packaging/...

package-integration:
	$(OFFLINE_GO) test -v ./packaging -run '^TestRealRelocatedBuildAndOfflineLifecycle$$'

package-verify:
	$(OFFLINE_GO) run $(PACKAGE_TOOL) verify --artifact-dir "$(OUT)"
