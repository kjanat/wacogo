module github.com/kjanat/wacogo

go 1.27.0

toolchain go1.27.5

require (
	github.com/kjanat/go-modules v0.13.1
	github.com/kjanat/wazero v1.12.4
	golang.org/x/mod v0.44.0
	golang.org/x/sys v0.51.0
	golang.org/x/tools v0.54.0
	mvdan.cc/gofumpt v0.12.0
)

require github.com/coreos/go-semver v0.3.1 // indirect

// v0.3.6 traps guests on body read errors. v0.3.7 also panics on valid components and forbids Content-Length.
retract [v0.3.6, v0.3.7]
