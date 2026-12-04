BINARY_DIR := bin
DIST_DIR := dist
LDFLAGS := -s -w

.PHONY: all build web test clean build-rpi build-rpi-armv7 package-rpi package-rpi-armv7

all: web build

## Build local vaultd and vault binaries
build:
	@mkdir -p $(BINARY_DIR)
	go build -ldflags="$(LDFLAGS)" -o $(BINARY_DIR)/vaultd ./cmd/vaultd
	go build -ldflags="$(LDFLAGS)" -o $(BINARY_DIR)/vault ./cmd/vault

## Build React/Vite frontend into web/dist
web:
	@if [ ! -d web/node_modules ]; then (cd web && npm ci); fi
	cd web && npm run build

## Run Go tests and Web UI lint/build verification
test:
	go vet ./cmd/... ./internal/...
	go test -race ./cmd/... ./internal/api/... ./internal/cas/... ./internal/config/... ./internal/daemon/... ./internal/store/...
	cd web && npm run lint && npm run build

## Cross-compile static Linux ARM64 binaries for Raspberry Pi 4 (64-bit OS)
build-rpi:
	@mkdir -p $(BINARY_DIR)
	CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -ldflags="$(LDFLAGS)" -o $(BINARY_DIR)/vaultd-linux-arm64 ./cmd/vaultd
	CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -ldflags="$(LDFLAGS)" -o $(BINARY_DIR)/vault-linux-arm64 ./cmd/vault

## Cross-compile static Linux ARMv7 binaries for Raspberry Pi (32-bit OS)
build-rpi-armv7:
	@mkdir -p $(BINARY_DIR)
	CGO_ENABLED=0 GOOS=linux GOARCH=arm GOARM=7 go build -ldflags="$(LDFLAGS)" -o $(BINARY_DIR)/vaultd-linux-armv7 ./cmd/vaultd
	CGO_ENABLED=0 GOOS=linux GOARCH=arm GOARM=7 go build -ldflags="$(LDFLAGS)" -o $(BINARY_DIR)/vault-linux-armv7 ./cmd/vault

## Create a self-contained offline deployment tarball for Raspberry Pi 4 (64-bit)
package-rpi: web build-rpi
	@rm -rf $(DIST_DIR)/stage-arm64
	@mkdir -p $(DIST_DIR)/stage-arm64/web $(DIST_DIR)/stage-arm64/deploy $(DIST_DIR)/stage-arm64/scripts
	cp $(BINARY_DIR)/vaultd-linux-arm64 $(DIST_DIR)/stage-arm64/vaultd
	cp $(BINARY_DIR)/vault-linux-arm64 $(DIST_DIR)/stage-arm64/vault
	cp -R web/dist $(DIST_DIR)/stage-arm64/web/dist
	cp deploy/vaultd.service deploy/config.rpi.yaml deploy/README-RPI.md $(DIST_DIR)/stage-arm64/deploy/
	cp scripts/install-rpi.sh $(DIST_DIR)/stage-arm64/scripts/
	chmod +x $(DIST_DIR)/stage-arm64/scripts/install-rpi.sh
	tar -czf $(DIST_DIR)/resilient-linux-arm64.tar.gz -C $(DIST_DIR)/stage-arm64 .
	@rm -rf $(DIST_DIR)/stage-arm64
	@echo "Packaged $(DIST_DIR)/resilient-linux-arm64.tar.gz"

## Create a self-contained offline deployment tarball for Raspberry Pi (32-bit ARMv7)
package-rpi-armv7: web build-rpi-armv7
	@rm -rf $(DIST_DIR)/stage-armv7
	@mkdir -p $(DIST_DIR)/stage-armv7/web $(DIST_DIR)/stage-armv7/deploy $(DIST_DIR)/stage-armv7/scripts
	cp $(BINARY_DIR)/vaultd-linux-armv7 $(DIST_DIR)/stage-armv7/vaultd
	cp $(BINARY_DIR)/vault-linux-armv7 $(DIST_DIR)/stage-armv7/vault
	cp -R web/dist $(DIST_DIR)/stage-armv7/web/dist
	cp deploy/vaultd.service deploy/config.rpi.yaml deploy/README-RPI.md $(DIST_DIR)/stage-armv7/deploy/
	cp scripts/install-rpi.sh $(DIST_DIR)/stage-armv7/scripts/
	chmod +x $(DIST_DIR)/stage-armv7/scripts/install-rpi.sh
	tar -czf $(DIST_DIR)/resilient-linux-armv7.tar.gz -C $(DIST_DIR)/stage-armv7 .
	@rm -rf $(DIST_DIR)/stage-armv7
	@echo "Packaged $(DIST_DIR)/resilient-linux-armv7.tar.gz"

clean:
	rm -rf $(BINARY_DIR) $(DIST_DIR)
