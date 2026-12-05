ifeq ($(OS),Windows_NT)
	BINARY := bin/pulse.exe
	MKDIR_BIN := if not exist bin mkdir bin
	RM_BIN := if exist bin rmdir /s /q bin
else
	BINARY := bin/pulse
	MKDIR_BIN := mkdir -p bin
	RM_BIN := rm -rf bin
endif

GO ?= go
GOTOOLCHAIN ?= local
export GOTOOLCHAIN

.PHONY: help build run simulate simulate-docker web-test web-build test test-race fmt vet verify clean docker-build up down

help:
	@echo Available targets: build, run, simulate, simulate-docker, web-test, web-build, test, test-race, fmt, vet, verify, clean, docker-build, up, down

build:
	$(MKDIR_BIN)
	$(GO) build -trimpath -o $(BINARY) ./src/cmd/pulse

run:
	$(GO) run ./src/cmd/pulse

simulate:
	$(GO) run ./src/cmd/pulse -simulate -regime=full-cycle -ticks=504 -workers=6

simulate-docker:
	docker compose --env-file .env up -d postgres --wait
	docker compose --env-file .env run --rm pulse -simulate -regime=full-cycle -ticks=504 -workers=6

web-test:
	cd web && npm ci && npm run typecheck && npm test

web-build:
	cd web && npm ci && npm run build

test:
	$(GO) test -v ./...

test-race:
	$(GO) test -race -v ./...

fmt:
	$(GO) fmt ./...

vet:
	$(GO) vet ./...

verify:
	$(GO) mod verify
	$(GO) vet ./...
	$(GO) test -race ./...

clean:
	$(RM_BIN)

docker-build:
	docker build -t pulse:local .

up:
	docker compose --env-file .env up --build -d

down:
	docker compose --env-file .env down
