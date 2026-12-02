/*
Copyright © 2026 Connor Merk <contact@connormerk.dev>
*/
package cmd

import (
	"nag/internal/reminder"

	"github.com/spf13/cobra"
)

// internalRemindCmd represents the internalRemind command
var internalRemindCmd = &cobra.Command{
	Use:    "_internal-remind",
	Hidden: true,
	Short:  "Internal command to fire a reminder",
	RunE:   reminder.Fire,
}

func init() {
	rootCmd.AddCommand(internalRemindCmd)

	// Here you will define your flags and configuration settings.

	// Cobra supports Persistent Flags which will work for this command
	// and all subcommands, e.g.:
	// internalRemindCmd.PersistentFlags().String("foo", "", "A help for foo")

	// Cobra supports local flags which will only run when this command
	// is called directly, e.g.:
	// internalRemindCmd.Flags().BoolP("toggle", "t", false, "Help message for toggle")
}
