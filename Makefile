.PHONY: build-plugin build-synology-plugin build-service build-spk check-spk
build-plugin: plugin_name = navidrome-wrapped
build-synology-plugin: plugin_name = navidrome-wrapped-synology
build-plugin build-synology-plugin:
	mkdir -p dist
	@set -eu; \
		build_dir=$$(mktemp -d dist/.navidrome-plugin.XXXXXX); \
		trap 'rm -rf "$$build_dir"' EXIT; \
		mkdir "$$build_dir/plugin"; \
		cp LICENSE "$$build_dir/plugin/"; \
		if [ "$@" = build-synology-plugin ]; then \
			jq '.config.schema.properties.ingest_url.title = "Ingest URL" | .permissions.http = {"reason":"Upload yearly reports to the local Wrapped service","requiredHosts":["127.0.0.1"]}' \
				navidrome-plugin/manifest.json > "$$build_dir/plugin/manifest.json"; \
			set -- -tags synology -trimpath -buildvcs=false; \
		else \
			cp navidrome-plugin/manifest.json "$$build_dir/plugin/"; \
		fi; \
		GOOS=wasip1 GOARCH=wasm go build "$$@" -buildmode=c-shared -o "$$build_dir/plugin/plugin.wasm" ./navidrome-plugin; \
		if [ "$@" = build-synology-plugin ]; then \
			chmod 644 "$$build_dir/plugin/"*; \
			TZ=UTC touch -t 198001010000 "$$build_dir/plugin/"*; \
			export TZ=UTC; \
		fi; \
		go tool zip "$$build_dir/plugin" > "$$build_dir/plugin.ndp"; \
		mv "$$build_dir/plugin.ndp" "dist/$(plugin_name).ndp"

build-service:
	mkdir -p dist
	cp LICENSE dist/LICENSE
	go build -o dist/navidrome-wrapped ./cmd/navidrome-wrapped

SPK_VERSION ?= 0.1.0
SPK_REVISION ?= $(shell git rev-list --count HEAD)
build-spk: build-synology-plugin
	mkdir -p dist/synology
	@set -eu; \
		build_dir=$$(mktemp -d dist/.spk.XXXXXX); \
		trap 'rm -rf "$$build_dir"' EXIT; \
		commit=$$(git rev-parse HEAD); \
		for arch in amd64 arm64; do \
			CGO_ENABLED=0 GOOS=linux GOARCH=$$arch go build -trimpath -buildvcs=false -ldflags "-X main.version=$(SPK_VERSION) -X main.commit=$$commit" -o "$$build_dir/navidrome-wrapped" ./cmd/navidrome-wrapped; \
			go run ./synology/pack.go "$$arch" "$(SPK_VERSION)" "$(SPK_REVISION)" "$$build_dir/navidrome-wrapped"; \
		done

check-spk: build-plugin build-spk
	./synology/check.sh
