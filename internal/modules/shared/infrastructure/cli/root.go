// Package cli contains the shared command-line root.
package cli

import (
	"github.com/spf13/cobra"
)

// NewRootCommand returns the base command. Feature commands are attached by
// the composition root so this package does not depend on feature modules.
func NewRootCommand(version string) *cobra.Command {
	root := &cobra.Command{
		Use:           "postgres-backups",
		Short:         "Encrypted PostgreSQL backups for S3-compatible storage",
		Version:       version,
		SilenceUsage:  true,
		SilenceErrors: true,
	}
	root.PersistentFlags().Bool(
		AllowInsecureTransportFlag,
		false,
		"allow plaintext HTTP storage endpoints and PostgreSQL sslmode values below require",
	)

	return root
}
