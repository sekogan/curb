BIN_DIR := $(HOME)/.local/bin

.PHONY: curb install clean

curb:
	CGO_ENABLED=0 go build -o curb ./cmd/curb

install: curb
	install -d $(BIN_DIR)
	install -m 755 curb $(BIN_DIR)/curb

clean:
	rm -f curb
