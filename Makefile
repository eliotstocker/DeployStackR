VERSION ?= dev
DIST_DIR ?= dist
TARGETS := linux/amd64 linux/arm64 darwin/amd64 darwin/arm64 windows/amd64 windows/arm64

.PHONY: build-web build-release website clean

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
		CGO_ENABLED=0 GOOS="$$os" GOARCH="$$arch" go build -trimpath -ldflags="-s -w" -o "$$stage/$$bin" ./cmd/server; \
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

website:
	@[ -d node_modules ] || npm ci
	@[ -d web/node_modules ] || npm --prefix web ci
	npm --prefix web run build:demo
	npm run build:site

clean:
	rm -rf "$(DIST_DIR)" web/dist site/demo
	rm -f site/*.html site/assets/style.css site/llms.txt site/sitemap.xml site/robots.txt
