package cmd

import (
	"strings"

	"github.com/spf13/cobra"

	"github.com/B3llo/the-filebrowser/files"
)

func init() {
	flags := chownWorkerCmd.Flags()
	flags.String("root", ".", "server root directory")
	flags.String("allowed-owners", "", "comma-separated ownership allowlist")
	flags.String("extra-owners", "", "comma-separated implicit non-root owner specs")
	flags.Bool("allow-root", false, "allow uid/gid 0 ownership")
	rootCmd.AddCommand(chownWorkerCmd)
}

var chownWorkerCmd = &cobra.Command{
	Use:    "internal-chown-worker",
	Short:  "Internal isolated ownership worker process",
	Hidden: true,
	RunE: func(cmd *cobra.Command, _ []string) error {
		root, err := cmd.Flags().GetString("root")
		if err != nil {
			return err
		}
		allowedRaw, err := cmd.Flags().GetString("allowed-owners")
		if err != nil {
			return err
		}
		extraRaw, err := cmd.Flags().GetString("extra-owners")
		if err != nil {
			return err
		}
		allowRoot, err := cmd.Flags().GetBool("allow-root")
		if err != nil {
			return err
		}

		var extras []string
		for _, tok := range strings.Split(extraRaw, ",") {
			if t := strings.TrimSpace(tok); t != "" {
				extras = append(extras, t)
			}
		}

		allowlist, err := files.ParseChownAllowlist(allowedRaw, allowRoot, extras...)
		if err != nil {
			return err
		}
		return files.RunChownWorker(3, root, allowlist)
	},
}
