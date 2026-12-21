export PATH := /var/lib/openbot/OpenBot/Shared/toolchains/go/bin:/var/lib/openbot/OpenBot/Shared/toolchains/node/bin:$(PATH)

BINARY := dist/tuxdrive
VERSION := 1.4.4

LDFLAGS := -s -w
ifneq ($(strip $(TUXDRIVE_OAUTH_CLIENT_ID)),)
LDFLAGS += -X 'github.com/tuxdrive/tuxdrive/internal/config.BuiltinOAuthClientID=$(TUXDRIVE_OAUTH_CLIENT_ID)'
endif
ifneq ($(strip $(TUXDRIVE_OAUTH_CLIENT_SECRET)),)
LDFLAGS += -X 'github.com/tuxdrive/tuxdrive/internal/config.BuiltinOAuthClientSecret=$(TUXDRIVE_OAUTH_CLIENT_SECRET)'
endif

.PHONY: all build test build-web embed-web package-deb clean

all: test embed-web build package-deb

test:
	go test -v ./...

build-web:
	@if [ -f web/package.json ]; then \
		cd web && npm install --no-audit --no-fund && npm run build; \
	else \
		echo "web/package.json ausente; mantendo fallback HTML embarcado."; \
	fi

embed-web:
	@if [ -f web/dist/index.html ]; then \
		rm -rf internal/webassets/dist && mkdir -p internal/webassets/dist && cp -r web/dist/* internal/webassets/dist/; \
		echo "Assets de web/dist embarcados em internal/webassets/dist."; \
	else \
		echo "web/dist/index.html não encontrado; usando fallback HTML."; \
	fi

build:
	@mkdir -p dist
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="$(LDFLAGS)" -o $(BINARY) ./cmd/tuxdrive

package-deb: build
	bash packaging/deb/build-deb.sh

clean:
	rm -rf dist/
