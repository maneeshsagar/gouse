package bench_test

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"runtime"
)

// fixtureServer starts an httptest server that serves the fixtures/ directory.
// It is used by integration benchmarks that require a real Chrome process
// (guarded by the "integration" build tag).
func fixtureServer() *httptest.Server {
	_, file, _, _ := runtime.Caller(0)
	fixturesDir := filepath.Join(filepath.Dir(file), "fixtures")
	return httptest.NewServer(http.FileServer(http.Dir(fixturesDir)))
}

// ensure fixtureServer is referenced so it isn't flagged as unused.
var _ = fixtureServer
