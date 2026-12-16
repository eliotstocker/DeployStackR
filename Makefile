VERSION ?= dev
DIST_DIR ?= dist
IMAGE_NAME ?= eliotstocker/deploystackr
TARGETS := linux/amd64 linux/arm64 darwin/amd64 darwin/arm64 windows/amd64 windows/arm64

.PHONY: build-web build-release release-prepare release-publish website clean

build-web:
	npm --prefix web ci
	npm --prefix web run build

build-release: build-web
	@rm -rf "$(DIST_DIR)"
	@mkdir -p "$(DIST_DIR)"
	@set -e; \
	for target in $(TARGETS); do \
		os="$${target%/*}"; \
		arch="$${target#*/}"; \
		stage="$(DIST_DIR)/stage-$$os-$$arch"; \
		mkdir -p "$$stage"; \
		ext=""; \
		if [ "$$os" = "windows" ]; then ext=".exe"; fi; \
		bin="deploystackr$$ext"; \
		echo "Building $$os/$$arch..."; \
		CGO_ENABLED=0 GOOS="$$os" GOARCH="$$arch" go build -trimpath -ldflags="-s -w -X deploystackr/pkg/version.Version=$(VERSION)" -o "$$stage/$$bin" ./cmd/server; \
		if [ "$$os" = "windows" ]; then \
			(cd "$$stage" && zip -q "../deploystackr_$(VERSION)_$${os}_$${arch}.zip" "$$bin"); \
		else \
			tar -czf "$(DIST_DIR)/deploystackr_$(VERSION)_$${os}_$${arch}.tar.gz" -C "$$stage" "$$bin"; \
		fi; \
		rm -rf "$$stage"; \
	done
	@cd "$(DIST_DIR)" && \
	if command -v sha256sum >/dev/null 2>&1; then \
		sha256sum deploystackr_* > checksums.txt; \
	else \
		shasum -a 256 deploystackr_* > checksums.txt; \
	fi
	@echo "Release artifacts written to $(DIST_DIR)/"

release-prepare: build-release
	@awk -v ver="$(VERSION)" '{ sub(/^version:.*/, "version: " ver); sub(/^appVersion:.*/, "appVersion: \"" ver "\""); print }' deploy/helm/deploystackr/Chart.yaml > deploy/helm/deploystackr/Chart.yaml.tmp
	@mv deploy/helm/deploystackr/Chart.yaml.tmp deploy/helm/deploystackr/Chart.yaml
	helm lint deploy/helm/deploystackr
	@mkdir -p "$(DIST_DIR)/charts"
	helm package deploy/helm/deploystackr --version "$(VERSION)" --app-version "$(VERSION)" -d "$(DIST_DIR)/charts"

release-publish:
	@set -e; \
	ver="$(VERSION)"; \
	major_minor="$${ver%.*}"; \
	owner="$${GITHUB_REPOSITORY_OWNER:-eliotstocker}"; \
	owner=$$(printf '%s' "$$owner" | tr '[:upper:]' '[:lower:]'); \
	cache_flags=""; \
	if [ "$${GITHUB_ACTIONS:-}" = "true" ]; then cache_flags="--cache-from type=gha --cache-to type=gha,mode=max"; fi; \
	docker buildx build \
		--platform linux/amd64,linux/arm64 \
		--push \
		$$cache_flags \
		--build-arg "VERSION=$$ver" \
		--label "org.opencontainers.image.source=https://github.com/$${GITHUB_REPOSITORY:-eliotstocker/deploystackr}" \
		--label "org.opencontainers.image.version=$$ver" \
		-t "ghcr.io/$(IMAGE_NAME):latest" \
		-t "ghcr.io/$(IMAGE_NAME):$$ver" \
		-t "ghcr.io/$(IMAGE_NAME):$$major_minor" \
		-t "$(IMAGE_NAME):latest" \
		-t "$(IMAGE_NAME):$$ver" \
		-t "$(IMAGE_NAME):$$major_minor" \
		.; \
	for attempt in 1 2 3; do \
		if helm push "$(DIST_DIR)/charts/deploystackr-$${ver}.tgz" "oci://ghcr.io/$$owner/charts"; then \
			break; \
		fi; \
		if [ "$$attempt" -eq 3 ]; then exit 1; fi; \
		echo "helm push attempt $$attempt failed, retrying in 5s..."; \
		sleep 5; \
	done

website:
	@[ -d node_modules ] || npm ci
	@[ -d web/node_modules ] || npm --prefix web ci
	npm --prefix web run build:demo
	npm run build:site

clean:
	rm -rf "$(DIST_DIR)" web/dist site/demo
	rm -f site/*.html site/assets/style.css site/llms.txt site/sitemap.xml site/robots.txt
