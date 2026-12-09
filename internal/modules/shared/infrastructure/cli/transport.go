package cli

import (
	"strconv"

	"github.com/spf13/cobra"
)

// AllowInsecureTransportFlag is the persistent flag that permits plaintext
// storage endpoints and PostgreSQL TLS modes below require.
const AllowInsecureTransportFlag = "allow-insecure-transport"

// BoolFlagOverrideArgs holds a command and the name of a boolean flag.
type BoolFlagOverrideArgs struct {
	Command *cobra.Command
	Name    string
}

// BoolFlagOverride returns the override value when the flag was explicitly
// set, including an explicit false. It returns nil when the flag is absent or
// was not provided.
func BoolFlagOverride(args BoolFlagOverrideArgs) *bool {
	flag := args.Command.Flag(args.Name)
	if flag == nil || !flag.Changed {
		return nil
	}

	value, err := strconv.ParseBool(flag.Value.String())
	if err != nil {
		return nil
	}

	return &value
}
