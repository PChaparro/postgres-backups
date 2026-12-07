//go:build e2e

package e2e

import (
	"context"
	"log"
	"os"
	"testing"
	"time"

	"github.com/PChaparro/postgres-backups/tests/e2e/harness"
)

var testEnvironment *harness.Environment

func TestMain(m *testing.M) {
	pgVersion := os.Getenv("E2E_PG_MAJOR")
	if pgVersion == "" {
		pgVersion = "18"
	}

	startCtx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	var err error
	testEnvironment, err = harness.Start(startCtx, harness.StartArgs{PGVersion: pgVersion})
	cancel()
	if err != nil {
		log.Fatalf("start e2e environment: %v", err)
	}

	code := m.Run()

	coverageCtx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	summary, coverageErr := testEnvironment.WriteCoverage(coverageCtx)
	cancel()
	if coverageErr != nil {
		log.Printf("write coverage: %v", coverageErr)
	} else {
		log.Printf("coverage: %.2f%% (%s)", summary.Percent, summary.Profile)
	}

	testEnvironment.Close(context.Background())
	os.Exit(code)
}
