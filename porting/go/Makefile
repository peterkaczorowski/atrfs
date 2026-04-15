BINARY = atrfs
SYMLINK = atrrom
DIST = ../../dist
MODULE = atrfs/cmd/atrfs

PLATFORMS = \
	darwin/amd64 \
	darwin/arm64 \
	freebsd/386 \
	freebsd/amd64 \
	linux/amd64 \
	linux/arm64 \
	windows/amd64 \
	windows/arm64

.PHONY: build test clean dist

build:
	go build -o $(BINARY) $(MODULE)

test:
	go test ./...

clean:
	rm -f $(BINARY)
	rm -rf $(DIST)

dist:
	@mkdir -p $(DIST)
	@for platform in $(PLATFORMS); do \
		GOOS=$${platform%/*} GOARCH=$${platform#*/} ; \
		suffix="" ; \
		if [ "$$GOOS" = "windows" ]; then suffix=".exe"; fi ; \
		outname="$(BINARY)-$$GOOS-$$GOARCH$$suffix" ; \
		echo "Building $$outname..." ; \
		GOOS=$$GOOS GOARCH=$$GOARCH go build -o $(DIST)/$$outname $(MODULE) ; \
		if [ "$$GOOS" != "windows" ]; then \
			ln -sf $$outname $(DIST)/$(SYMLINK)-$$GOOS-$$GOARCH ; \
		fi ; \
	done
	@echo "Done. Binaries in $(DIST)/"
