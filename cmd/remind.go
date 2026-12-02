/*
Copyright © 2026 Connor Merk <contact@connormerk.dev>
*/
package cmd

import (
	"nag/internal/reminder"

	"github.com/spf13/cobra"
)

// remindCmd represents the remind command
var remindCmd = &cobra.Command{
	Use:   "remind [time] [reminder]",
	Short: "Set a reminder. Takes an absolute or relative time.",
	Args:  cobra.ExactArgs(2),
	RunE:  reminder.Create,
}

func init() {
	rootCmd.AddCommand(remindCmd)

	// Here you will define your flags and configuration settings.

	// Cobra supports Persistent Flags which will work for this command
	// and all subcommands, e.g.:
	// remindCmd.PersistentFlags().String("foo", "", "A help for foo")

	// Cobra supports local flags which will only run when this command
	// is called directly, e.g.:
	// remindCmd.Flags().BoolP("toggle", "t", false, "Help message for toggle")
}
