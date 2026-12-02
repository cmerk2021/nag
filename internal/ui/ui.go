package ui

import "charm.land/lipgloss/v2"

var (
	successStyle = lipgloss.NewStyle().
			Bold(true).
			Foreground(lipgloss.Green)

	errorStyle = lipgloss.NewStyle().
			Bold(true).
			Foreground(lipgloss.Red)
)

func PrintSuccess(msg string) {
	lipgloss.Println(successStyle.Render(msg))
}

func PrintError(msg string) {
	lipgloss.Println(errorStyle.Render(msg))
}
