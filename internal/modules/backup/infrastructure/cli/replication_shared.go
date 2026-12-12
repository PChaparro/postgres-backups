package cli

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"io"
	"strings"

	backupUseCases "github.com/PChaparro/postgres-backups/internal/modules/backup/application/use_cases"
	sharedDefinitions "github.com/PChaparro/postgres-backups/internal/modules/shared/domain/definitions"
	sharedCLI "github.com/PChaparro/postgres-backups/internal/modules/shared/infrastructure/cli"
	"github.com/PChaparro/postgres-backups/internal/modules/shared/infrastructure/config"
	"github.com/PChaparro/postgres-backups/internal/modules/shared/utils/logging"
	"github.com/spf13/cobra"
)

// ReplicationDependencies provides the adapters used by replication commands.
type ReplicationDependencies struct {
	// NewStore builds an object store for one target.
	NewStore func(context.Context, config.StorageTarget) (sharedDefinitions.ObjectStore, error)
}

// loadReplicationConfigArgs holds the inputs for loadReplicationConfig.
type loadReplicationConfigArgs struct {
	Command   *cobra.Command
	Retention config.RetentionOverrides
}

// loadReplicationConfig loads configuration that does not consume the source
// database, recipients, or a private identity.
func loadReplicationConfig(args loadReplicationConfigArgs) (*config.Config, error) {
	return config.Load(config.LoadArgs{
		Requirements: config.Requirements{Retention: true},
		Overrides: config.Overrides{
			AllowInsecureTransport: sharedCLI.BoolFlagOverride(sharedCLI.BoolFlagOverrideArgs{
				Command: args.Command,
				Name:    sharedCLI.AllowInsecureTransportFlag,
			}),
			Retention: args.Retention,
		},
	})
}

// configureReplicationLoggerArgs holds the inputs for configureReplicationLogger.
type configureReplicationLoggerArgs struct {
	Config     *config.Config
	JSONOutput bool
}

// configureReplicationLogger routes logs to stderr when stdout carries JSON.
func configureReplicationLogger(args configureReplicationLoggerArgs) error {
	return logging.Configure(logging.Options{
		Level:      args.Config.LogLevel,
		Format:     args.Config.LogFormat,
		StderrOnly: args.JSONOutput,
	})
}

// selectReplicationTargetsArgs holds the inputs for selectReplicationTargets.
type selectReplicationTargetsArgs struct {
	Targets []config.StorageTarget
	Name    string
}

// selectReplicationTargets returns all replicas or the one named target.
func selectReplicationTargets(args selectReplicationTargetsArgs) ([]config.StorageTarget, error) {
	selected := strings.TrimSpace(args.Name)
	if selected == "" {
		if len(args.Targets) == 0 {
			return nil, fmt.Errorf("STORAGE_TARGETS must contain at least one replica target")
		}
		return args.Targets, nil
	}

	for _, target := range args.Targets {
		if target.Name() == selected {
			return []config.StorageTarget{target}, nil
		}
	}

	names := make([]string, 0, len(args.Targets))
	for _, target := range args.Targets {
		names = append(names, target.Name())
	}

	return nil, fmt.Errorf(
		"target %q is not a configured replica (configured replicas: %s)",
		selected,
		strings.Join(names, ", "),
	)
}

// buildReplicaTargets creates one object store per selected replica.
func buildReplicaTargets(args buildReplicaTargetsArgs) ([]backupUseCases.ReplicaTarget, error) {
	replicas := make([]backupUseCases.ReplicaTarget, 0, len(args.Targets))
	for _, target := range args.Targets {
		store, err := args.NewStore(args.Context, target)
		if err != nil {
			return nil, fmt.Errorf("creating replica store %q: %w", target.Name(), err)
		}
		replicas = append(replicas, backupUseCases.ReplicaTarget{
			Name:   target.Name(),
			Prefix: target.Prefix(),
			Store:  store,
		})
	}

	return replicas, nil
}

// buildReplicaTargetsArgs holds the inputs for buildReplicaTargets.
type buildReplicaTargetsArgs struct {
	Context  context.Context
	Targets  []config.StorageTarget
	NewStore func(context.Context, config.StorageTarget) (sharedDefinitions.ObjectStore, error)
}

// writeJSONArgs holds the inputs for writeJSON.
type writeJSONArgs struct {
	Writer io.Writer
	Value  any
}

// writeJSON writes one indented JSON document followed by a newline.
func writeJSON(args writeJSONArgs) error {
	if err := json.MarshalWrite(args.Writer, args.Value, jsontext.WithIndent("  ")); err != nil {
		return fmt.Errorf("encoding JSON output: %w", err)
	}
	if _, err := fmt.Fprintln(args.Writer); err != nil {
		return fmt.Errorf("writing JSON output: %w", err)
	}

	return nil
}
