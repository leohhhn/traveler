# Never download another Go toolchain: build with the installed one.
export GOTOOLCHAIN=local

.PHONY: run build assets check geodata

run: assets
	go run ./cmd/server

build: assets
	go build -o bin/traveler ./cmd/server

assets: node_modules
	go run ./tools/build

node_modules: package.json package-lock.json
	npm ci
	@touch node_modules

check: assets
	npx tsc --noEmit
	go vet ./...
	go test ./...

# Re-download and regenerate the bundled country and city data.
geodata:
	go run ./tools/geodata
