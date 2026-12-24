// Command migrate applies the embedded SQL migrations.
//
//	go run ./cmd/migrate up
//	go run ./cmd/migrate down 1     (roll back one step; "down all" rolls back everything)
//	go run ./cmd/migrate version
//	go run ./cmd/migrate force 1    (clear a dirty state after fixing a failed migration)
//
// Only DATABASE_URL is required (read from the environment or .env).
package main

import (
	"fmt"
	"os"
	"strconv"

	"github.com/joho/godotenv"

	"github.com/Anjali-534/bookmyseat/services/api/internal/platform/store"
)

func main() {
	_ = godotenv.Load()
	url := os.Getenv("DATABASE_URL")
	if url == "" {
		fail("DATABASE_URL is not set")
	}
	if len(os.Args) < 2 {
		fail("usage: migrate up | down <n|all> | version | force <version>")
	}
	switch os.Args[1] {
	case "up":
		check(store.MigrateUp(url))
		printVersion(url)
	case "down":
		if len(os.Args) < 3 {
			fail("usage: migrate down <n|all>")
		}
		steps := 0
		if os.Args[2] != "all" {
			n, err := strconv.Atoi(os.Args[2])
			if err != nil || n < 1 {
				fail("down needs a positive number or 'all'")
			}
			steps = n
		}
		check(store.MigrateDown(url, steps))
		printVersion(url)
	case "version":
		printVersion(url)
	case "force":
		if len(os.Args) < 3 {
			fail("usage: migrate force <version>")
		}
		v, err := strconv.Atoi(os.Args[2])
		if err != nil {
			fail("force needs a version number")
		}
		check(store.MigrateForce(url, v))
		printVersion(url)
	default:
		fail("unknown command " + os.Args[1])
	}
}

func printVersion(url string) {
	v, dirty, err := store.MigrateVersion(url)
	check(err)
	fmt.Printf("schema version %d (dirty=%v)\n", v, dirty)
}

func check(err error) {
	if err != nil {
		fail(err.Error())
	}
}

func fail(msg string) {
	fmt.Fprintln(os.Stderr, "migrate:", msg)
	os.Exit(1)
}
