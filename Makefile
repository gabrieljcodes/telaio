VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo v0.1.0)
LDFLAGS := -s -w -X main.version=$(VERSION)

.PHONY: dev test test-race web-install web-typecheck web-build web-test build build-arm64 build-windows release run-mock clean

dev:
	@echo "Starting telaio mock backend (127.0.0.1:7860) + Vite HMR frontend (127.0.0.1:5173)..."
	@trap 'kill 0' INT TERM EXIT; \
	CGO_ENABLED=0 go run -ldflags="$(LDFLAGS)" ./cmd/telaio --mock & \
	pnpm --dir web dev

test:
	CGO_ENABLED=0 go test -count=1 ./...
	pnpm --dir web typecheck
	pnpm --dir web test

test-race:
	go test -race -count=1 ./...

web-install:
	pnpm --dir web install

web-typecheck:
	pnpm --dir web typecheck

web-build:
	pnpm --dir web build

web-test:
	pnpm --dir web test

build: web-build
	CGO_ENABLED=0 go build -trimpath -ldflags="$(LDFLAGS)" -o dist/telaio ./cmd/telaio

build-arm64: web-build
	GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go build -trimpath -ldflags="$(LDFLAGS)" -o dist/telaio-linux-arm64 ./cmd/telaio

build-windows: web-build
	GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -ldflags="$(LDFLAGS)" -o dist/telaio.exe ./cmd/telaio

release: web-build
	@mkdir -p dist/release
	GOOS=linux   GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -ldflags="$(LDFLAGS)" -o dist/telaio ./cmd/telaio
	GOOS=linux   GOARCH=arm64 CGO_ENABLED=0 go build -trimpath -ldflags="$(LDFLAGS)" -o dist/telaio-linux-arm64 ./cmd/telaio
	GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -ldflags="$(LDFLAGS)" -o dist/telaio.exe ./cmd/telaio
	cp dist/telaio dist/release/telaio-linux-amd64
	cp dist/telaio-linux-arm64 dist/release/telaio-linux-arm64
	cp dist/telaio.exe dist/release/telaio-windows-amd64.exe
	tar -czf dist/release/telaio-$(VERSION)-linux-amd64.tar.gz -C dist telaio -C "$(CURDIR)" scripts/cloud-up.sh README.md LICENSE
	@mkdir -p /tmp/telaio-arm64-pkg && cp dist/telaio-linux-arm64 /tmp/telaio-arm64-pkg/telaio
	tar -czf dist/release/telaio-$(VERSION)-linux-arm64.tar.gz -C /tmp/telaio-arm64-pkg telaio -C "$(CURDIR)" scripts/cloud-up.sh README.md LICENSE
	@rm -rf /tmp/telaio-arm64-pkg
	go run ./scripts/zip_archive.go dist/release/telaio-$(VERSION)-windows-amd64.zip dist/telaio.exe README.md LICENSE
	cd dist/release && sha256sum \
		telaio-linux-amd64 \
		telaio-linux-arm64 \
		telaio-windows-amd64.exe \
		telaio-$(VERSION)-linux-amd64.tar.gz \
		telaio-$(VERSION)-linux-arm64.tar.gz \
		telaio-$(VERSION)-windows-amd64.zip > SHA256SUMS
	@cat dist/release/SHA256SUMS

run-mock:
	CGO_ENABLED=0 go run -ldflags="$(LDFLAGS)" ./cmd/telaio --mock

clean:
	rm -rf dist/ web/dist/* && printf "sentinel\n" > web/dist/keep.txt
