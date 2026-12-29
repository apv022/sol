TEST_PACKAGES := ./... github.com/apv022/sol-files/... github.com/apv022/sol-notes/... github.com/apv022/sol-photos/... github.com/apv022/sol-tasks/... github.com/apv022/sol-calendar/... github.com/apv022/sol-nostr/...

.PHONY: icons build build-bundled fetch-tor windows check test fmt browser-test ui-e2e

build:                ## bin/sol
	go build -trimpath -ldflags "-X github.com/apv022/sol/internal/daemon.Version=$$(git describe --tags --always --dirty 2>/dev/null || echo dev)" -o bin/sol ./cmd/sol

fetch-tor:            ## download + verify the bundled tor (Tor Browser expert bundles) into internal/runtime/bin
	sh scripts/fetch-tor.sh

build-bundled:        ## bin/sol with tor embedded (fetches it first when this platform's folder is missing)
	@[ -d internal/runtime/bin/$$(go env GOOS)-$$(go env GOARCH) ] || sh scripts/fetch-tor.sh
	go build -trimpath -tags bundled -o bin/sol ./cmd/sol

test:
	go test -race $(TEST_PACKAGES)

windows:              ## bin/Sol.exe: the Windows launcher with the Linux sol and Alpine inside (design/WINDOWS.md)
	sh scripts/build-windows.sh

check:                ## must pass before a ticket is done
	@out=$$(gofmt -l .); if [ -n "$$out" ]; then echo "$$out"; echo "gofmt needed"; exit 1; fi
	go vet ./...
	GOOS=darwin go vet ./...
	GOOS=windows go vet ./cmd/solwin ./internal/hostlink
	go test -race $(TEST_PACKAGES)

fmt:
	gofmt -w .

# Browser suites run in one fixed zone (it has a DST change, which date tests rely on) and in a
# Firefox profile with no network (scripts/test-firefox.sh). SOL_BROWSER overrides the browser.
BROWSER_ENV := TZ=America/Los_Angeles SOL_BROWSER="$${SOL_BROWSER:-$(CURDIR)/scripts/test-firefox.sh}"

browser-test:         ## browser JS suites in headless Firefox (no Node)
	$(BROWSER_ENV) go run ./cmd/browsertest
	$(BROWSER_ENV) sh scripts/bundle-browser.sh

ui-e2e:               ## the Sol app against two real daemons in headless Firefox (SOL_UI_SHOTS=dir saves screenshots)
	$(BROWSER_ENV) SOL_UI_E2E=1 go test -count=1 -v ./test/uie2e

icons:                ## re-render the app icons (pass MANIFESTS="../sol-notes/app.json" for app icons, ui/home/icon-*.png) with headless Firefox
	go run ./cmd/iconrender $(MANIFESTS)
