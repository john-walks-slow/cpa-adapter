PLUGIN_NAME := cpa-adapter
BIN_DIR     := bin

ifeq ($(OS),Windows_NT)
    EXT := .dll
else
    UNAME_S := $(shell uname -s)
    ifeq ($(UNAME_S),Darwin)
        EXT := .dylib
    else
        EXT := .so
    endif
endif

.PHONY: build test vet clean

build:
	CGO_ENABLED=1 go build -buildmode=c-shared -o $(BIN_DIR)/$(PLUGIN_NAME)$(EXT) ./plugin

test:
	go test ./... -race

vet:
	go vet ./...

clean:
	rm -rf $(BIN_DIR)
