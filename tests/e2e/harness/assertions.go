//go:build e2e

package harness

import (
	"context"
	"fmt"
	"testing"
)

// ExitCodeArgs holds the inputs for RequireExitCode.
type ExitCodeArgs struct {
	Result CLIResult
	Want   int
}

// RequireExitCode fails the test when a CLI result has an unexpected exit code.
func RequireExitCode(t *testing.T, args ExitCodeArgs) {
	t.Helper()
	if args.Result.ExitCode != args.Want {
		t.Fatalf("exit code = %d, want %d\nstdout:\n%s\nstderr:\n%s", args.Result.ExitCode, args.Want, args.Result.Stdout, args.Result.Stderr)
	}
}

// LogArgs holds the inputs for RequireLog.
type LogArgs struct {
	Result  CLIResult
	Message string
}

// RequireLog returns a structured log entry or fails the test.
func RequireLog(t *testing.T, args LogArgs) map[string]any {
	t.Helper()
	entry := args.Result.FindLog(args.Message)
	if entry == nil {
		t.Fatalf("missing log %q\nstdout:\n%s\nstderr:\n%s", args.Message, args.Result.Stdout, args.Result.Stderr)
	}
	return entry
}

// objectBucket is the subset of a bucket handle used by assertions. Both the
// S3 and GCS harness buckets implement it.
type objectBucket interface {
	StatObject(context.Context, StatObjectArgs) (int64, error)
	ObjectExists(context.Context, ObjectArgs) (bool, error)
}

// ObjectExistsArgs holds the inputs for RequireObject.
type ObjectExistsArgs struct {
	Context context.Context
	Bucket  objectBucket
	Key     string
	Size    int64
}

// RequireObject fails the test when an object is missing or has a different size.
func RequireObject(t *testing.T, args ObjectExistsArgs) {
	t.Helper()
	size, err := args.Bucket.StatObject(args.Context, StatObjectArgs{Key: args.Key})
	if err != nil {
		t.Fatalf("stat %s: %v", args.Key, err)
	}
	if args.Size >= 0 && size != args.Size {
		t.Fatalf("object %s size = %d, want %d", args.Key, size, args.Size)
	}
}

// ObjectMissingArgs holds the inputs for RequireObjectMissing.
type ObjectMissingArgs struct {
	Context context.Context
	Bucket  objectBucket
	Key     string
}

// RequireObjectMissing fails the test when an object exists.
func RequireObjectMissing(t *testing.T, args ObjectMissingArgs) {
	t.Helper()
	exists, err := args.Bucket.ObjectExists(args.Context, ObjectArgs{Key: args.Key})
	if err != nil {
		t.Fatalf("check %s: %v", args.Key, err)
	}
	if exists {
		t.Fatalf("object %s exists, want missing", args.Key)
	}
}

// QueryArgs holds the inputs for RequireQuery.
type QueryArgs struct {
	Context      context.Context
	Environment  *Environment
	DatabaseName string
	SQL          string
	Want         string
}

// RequireQuery fails the test when a scalar query does not return the expected value.
func RequireQuery(t *testing.T, args QueryArgs) {
	t.Helper()
	got, err := args.Environment.QueryTargetScalar(args.Context, QueryTargetScalarArgs{Database: args.DatabaseName, SQL: args.SQL})
	if err != nil {
		t.Fatalf("query %s: %v", args.DatabaseName, err)
	}
	if got != args.Want {
		t.Fatalf("query result = %q, want %q", got, args.Want)
	}
}

// RequireNoError fails the test when err is not nil.
func RequireNoError(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

// RequireValue fails the test when got differs from want.
func RequireValue(t *testing.T, got, want any) {
	t.Helper()
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("value = %v, want %v", got, want)
	}
}
