.PHONY: build test cross

build:
	mkdir -p bin
	go build -trimpath -buildvcs=false -o bin/mac-gc-lens.new .
	mv bin/mac-gc-lens.new bin/mac-gc-lens

test:
	go test -race ./...
	go vet ./...
	node --test web_test.cjs

cross:
	mkdir -p dist
	CGO_ENABLED=0 GOOS=darwin GOARCH=arm64 go build -trimpath -buildvcs=false -o dist/mac-gc-lens-darwin-arm64 .
	CGO_ENABLED=0 GOOS=darwin GOARCH=amd64 go build -trimpath -buildvcs=false -o dist/mac-gc-lens-darwin-amd64 .
