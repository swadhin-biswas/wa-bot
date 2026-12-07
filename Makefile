BIN := wa-bot
LDFLAGS := -s -w

.PHONY: all build test vet check cross clean

all: check build

build:
	go build -o $(BIN) .

test:
	go test ./...

vet:
	go vet ./...

check: vet test

# Static Android/Termux and desktop builds (pure Go, no cgo).
cross:
	CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath -ldflags="$(LDFLAGS)" -o wa-bot-android-arm64 .
	CGO_ENABLED=0 GOOS=linux GOARCH=arm   go build -trimpath -ldflags="$(LDFLAGS)" -o wa-bot-android-armv7 .
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="$(LDFLAGS)" -o wa-bot-linux-amd64 .

clean:
	rm -f $(BIN) wa-bot-android-* wa-bot-linux-* wa-bot-darwin-* wa-bot-windows-*
