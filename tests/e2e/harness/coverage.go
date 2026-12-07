//go:build e2e

package harness

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// CoverageSummary reports the merged unit and E2E coverage.
type CoverageSummary struct {
	Percent float64
	Profile string
}

// WriteCoverage converts the CLI coverage data into a Go profile, merges it
// with the unit profile when present, and returns the combined percentage.
func (e *Environment) WriteCoverage(ctx context.Context) (CoverageSummary, error) {
	e2eProfile := filepath.Join(e.RepoRoot, "coverage-e2e.out")
	command := exec.CommandContext(ctx, "go", "tool", "covdata", "textfmt",
		"-i="+e.Coverage,
		"-o="+e2eProfile,
	)
	command.Dir = e.RepoRoot
	if output, err := command.CombinedOutput(); err != nil {
		return CoverageSummary{}, fmt.Errorf("convert E2E coverage: %w: %s", err, strings.TrimSpace(string(output)))
	}

	profiles := []string{e2eProfile}
	unitProfile := filepath.Join(e.RepoRoot, "coverage-unit.out")
	if _, err := os.Stat(unitProfile); err == nil {
		profiles = append(profiles, unitProfile)
	}

	mergedProfile := filepath.Join(e.RepoRoot, "coverage.out")
	if err := mergeCoverageProfiles(mergeCoverageProfilesArgs{
		Inputs: profiles,
		Output: mergedProfile,
	}); err != nil {
		return CoverageSummary{}, err
	}

	percent, err := coveragePercent(ctx, coveragePercentArgs{
		RepoRoot: e.RepoRoot,
		Profile:  mergedProfile,
	})
	if err != nil {
		return CoverageSummary{}, err
	}
	return CoverageSummary{Percent: percent, Profile: mergedProfile}, nil
}

type mergeCoverageProfilesArgs struct {
	Inputs []string
	Output string
}

type coverageBlock struct {
	statements int
	covered    bool
}

func mergeCoverageProfiles(args mergeCoverageProfilesArgs) error {
	blocks := map[string]coverageBlock{}
	for _, input := range args.Inputs {
		if err := readCoverageProfile(readCoverageProfileArgs{
			Path:   input,
			Blocks: blocks,
		}); err != nil {
			return err
		}
	}

	keys := make([]string, 0, len(blocks))
	for key := range blocks {
		keys = append(keys, key)
	}
	sort.Strings(keys)

	var output strings.Builder
	output.WriteString("mode: set\n")
	for _, key := range keys {
		block := blocks[key]
		count := 0
		if block.covered {
			count = 1
		}
		fmt.Fprintf(&output, "%s %d %d\n", key, block.statements, count)
	}
	if err := os.WriteFile(args.Output, []byte(output.String()), 0o644); err != nil {
		return fmt.Errorf("write merged coverage profile: %w", err)
	}
	return nil
}

type readCoverageProfileArgs struct {
	Path   string
	Blocks map[string]coverageBlock
}

func readCoverageProfile(args readCoverageProfileArgs) error {
	file, err := os.Open(args.Path)
	if err != nil {
		return fmt.Errorf("open coverage profile %s: %w", args.Path, err)
	}
	defer file.Close()

	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "mode:") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) != 3 {
			return fmt.Errorf("invalid coverage line %q in %s", line, args.Path)
		}
		statements, err := strconv.Atoi(fields[1])
		if err != nil {
			return fmt.Errorf("invalid coverage statement count %q: %w", fields[1], err)
		}
		count, err := strconv.Atoi(fields[2])
		if err != nil {
			return fmt.Errorf("invalid coverage execution count %q: %w", fields[2], err)
		}
		block := args.Blocks[fields[0]]
		block.statements = statements
		block.covered = block.covered || count > 0
		args.Blocks[fields[0]] = block
	}
	if err := scanner.Err(); err != nil {
		return fmt.Errorf("read coverage profile %s: %w", args.Path, err)
	}
	return nil
}

type coveragePercentArgs struct {
	RepoRoot string
	Profile  string
}

func coveragePercent(ctx context.Context, args coveragePercentArgs) (float64, error) {
	command := exec.CommandContext(ctx, "go", "tool", "cover", "-func="+args.Profile)
	command.Dir = args.RepoRoot
	output, err := command.CombinedOutput()
	if err != nil {
		return 0, fmt.Errorf("read coverage percentage: %w: %s", err, strings.TrimSpace(string(output)))
	}

	lines := strings.Split(strings.TrimSpace(string(output)), "\n")
	for index := len(lines) - 1; index >= 0; index-- {
		line := strings.TrimSpace(lines[index])
		if !strings.HasPrefix(line, "total:") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) == 0 {
			break
		}
		value := strings.TrimSuffix(fields[len(fields)-1], "%")
		percent, err := strconv.ParseFloat(value, 64)
		if err != nil {
			return 0, fmt.Errorf("parse coverage percentage %q: %w", value, err)
		}
		return percent, nil
	}
	return 0, fmt.Errorf("coverage total not found in go tool cover output")
}
