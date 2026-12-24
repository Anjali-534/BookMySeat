package server_test

import (
	"bytes"
	"fmt"
	"os"
	"runtime/pprof"
	"strings"
	"testing"
	"time"

	"github.com/Anjali-534/bookmyseat/services/api/internal/testutil"
)

// TestMain fails the package if anything leaked after every test finished:
//   - database connections still checked out or transactions left open, and
//     seat-stream (SSE) per-IP slots never released (testutil.Leaks);
//   - goroutines still running our code, e.g. an SSE handler that never
//     returned or a job loop left running. Library goroutines (pgx pool health
//     checks, redis, net/http keep-alives) are ignored.
//
// It also drops the package's test database (testutil.Close).
func TestMain(m *testing.M) {
	code := m.Run()
	leaks := testutil.Leaks()
	testutil.Close()
	if code == 0 {
		for _, l := range leaks {
			fmt.Fprintln(os.Stderr, "FAIL: leaked after all tests: "+l)
			code = 1
		}
		if leaked := ourGoroutines(3 * time.Second); leaked != "" {
			fmt.Fprintln(os.Stderr, "FAIL: goroutines from this module still running after all tests:\n"+leaked)
			code = 1
		}
	}
	os.Exit(code)
}

func ourGoroutines(wait time.Duration) string {
	deadline := time.Now().Add(wait)
	for {
		var buf bytes.Buffer
		_ = pprof.Lookup("goroutine").WriteTo(&buf, 2)
		var leaked []string
		for _, g := range strings.Split(buf.String(), "\n\n") {
			if strings.Contains(g, "bookmyseat/services/api/internal/") && !strings.Contains(g, "server_test.TestMain") &&
				!strings.Contains(g, "server_test.ourGoroutines") {
				leaked = append(leaked, g)
			}
		}
		if len(leaked) == 0 || time.Now().After(deadline) {
			return strings.Join(leaked, "\n\n")
		}
		time.Sleep(100 * time.Millisecond)
	}
}
