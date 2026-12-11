.PHONY: build-plugin
build-plugin:
	mkdir -p dist
	@set -eu; \
		build_dir=$$(mktemp -d dist/.navidrome-plugin.XXXXXX); \
		trap 'rm -rf "$$build_dir"' EXIT; \
		mkdir "$$build_dir/plugin"; \
		cp navidrome-plugin/manifest.json "$$build_dir/plugin/"; \
		GOOS=wasip1 GOARCH=wasm go build -buildmode=c-shared -o "$$build_dir/plugin/plugin.wasm" ./navidrome-plugin; \
		go tool zip "$$build_dir/plugin" > "$$build_dir/navidrome-wrapped.ndp"; \
		mv "$$build_dir/navidrome-wrapped.ndp" dist/navidrome-wrapped.ndp
