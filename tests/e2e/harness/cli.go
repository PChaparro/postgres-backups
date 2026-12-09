//go:build e2e

package harness

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"strings"
)

// CLIArgs holds the inputs for RunCLI.
type CLIArgs struct {
	Args    []string
	Env     map[string]string
	Dir     string
	OnStart func(process *os.Process) error
}

// CLIResult is the observable result of one CLI execution.
type CLIResult struct {
	Args     []string
	Stdout   string
	Stderr   string
	ExitCode int
}

// RunCLI executes the instrumented CLI and captures its streams.
func (e *Environment) RunCLI(ctx context.Context, args CLIArgs) (*CLIResult, error) {
	directory := args.Dir
	if directory == "" {
		directory = e.TempRoot
	}

	environment := map[string]string{
		"ENVIRONMENT":              "test",
		"TMPDIR":                   directory,
		"GOCOVERDIR":               e.Coverage,
		"ALLOW_INSECURE_TRANSPORT": "true",
	}
	for key, value := range args.Env {
		environment[key] = value
	}

	command := exec.CommandContext(ctx, e.CLI, args.Args...)
	command.Dir = directory
	command.Env = baseEnv(environment)

	var stdout bytes.Buffer
	var stderr bytes.Buffer
	command.Stdout = &stdout
	command.Stderr = &stderr

	if err := command.Start(); err != nil {
		return nil, err
	}
	if args.OnStart != nil {
		if err := args.OnStart(command.Process); err != nil {
			_ = command.Process.Kill()
			_ = command.Wait()
			return nil, err
		}
	}

	err := command.Wait()
	result := &CLIResult{
		Args:   append([]string(nil), args.Args...),
		Stdout: stdout.String(),
		Stderr: stderr.String(),
	}
	if err == nil {
		return result, nil
	}

	var exitError *exec.ExitError
	if errors.As(err, &exitError) {
		result.ExitCode = exitError.ExitCode()
		return result, nil
	}
	return result, err
}

// Logs parses structured log lines from stdout and stderr.
func (r *CLIResult) Logs() []map[string]any {
	lines := strings.Split(r.Stdout+"\n"+r.Stderr, "\n")
	logs := make([]map[string]any, 0, len(lines))
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var entry map[string]any
		if err := json.Unmarshal([]byte(line), &entry); err != nil {
			continue
		}
		if _, ok := entry["message"]; !ok {
			continue
		}
		logs = append(logs, entry)
	}
	return logs
}

// FindLog returns the first structured log with the given message.
func (r *CLIResult) FindLog(message string) map[string]any {
	for _, entry := range r.Logs() {
		if value, ok := entry["message"].(string); ok && value == message {
			return entry
		}
	}
	return nil
}

// HasLog reports whether a structured log with the given message exists.
func (r *CLIResult) HasLog(message string) bool {
	return r.FindLog(message) != nil
}

// StringField returns one string field from a structured log.
func StringField(entry map[string]any, key string) string {
	value, _ := entry[key].(string)
	return value
}

// FloatField returns one numeric field from a structured log.
func FloatField(entry map[string]any, key string) float64 {
	value, _ := entry[key].(float64)
	return value
}
