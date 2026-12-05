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

.PHONY: help build run test test-race fmt vet verify clean docker-build up down

help:
	@echo Available targets: build, run, test, test-race, fmt, vet, verify, clean, docker-build, up, down

build:
	$(MKDIR_BIN)
	$(GO) build -trimpath -o $(BINARY) ./src/cmd/pulse

run:
	$(GO) run ./src/cmd/pulse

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
	docker compose up --build -d

down:
	docker compose down
