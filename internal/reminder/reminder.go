package reminder

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"io"
	"nag/internal/notification"
	"nag/internal/ui"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/cobra"
)

type Reminder struct {
	ID      string `json:"id"`
	Time    int64  `json:"time"`
	Message string `json:"message"`
}

func generateUUIDv4() (string, error) {
	uuid := make([]byte, 16)
	if _, err := io.ReadFull(rand.Reader, uuid); err != nil {
		return "", err
	}

	// Set version (4) in the high nibble of byte 6
	uuid[6] = (uuid[6] & 0x0f) | 0x40
	// Set variant (RFC 4122: 10xx) in the high bits of byte 8
	uuid[8] = (uuid[8] & 0x3f) | 0x80

	return fmt.Sprintf("%x-%x-%x-%x-%x",
		uuid[0:4],
		uuid[4:6],
		uuid[6:8],
		uuid[8:10],
		uuid[10:16],
	), nil
}

func loadReminder(uuid string) (Reminder, string, error) {
	configDir, err := os.UserConfigDir()
	if err != nil {
		return Reminder{}, "", err
	}

	reminderPath := filepath.Join(configDir, "nag", "reminders", uuid+".json")

	var reminder Reminder

	data, err := os.ReadFile(reminderPath)
	if err != nil {
		return Reminder{}, "", err
	}

	err = json.Unmarshal(data, &reminder)
	if err != nil {
		return Reminder{}, "", err
	}

	return reminder, reminderPath, nil
}

func snooze(r Reminder) error {

	nagPath, err := os.Executable()
	if err != nil {
		return err
	}

	timer := exec.Command(
		"systemd-run",
		"--user",
		"--on-active=10m",
		"--timer-property=AccuracySec=1s",
		"--collect",
		"--expand-environment=no",
		"--",
		nagPath,
		"_internal-remind",
		r.ID,
	)

	if out, err := timer.CombinedOutput(); err != nil {
		return fmt.Errorf("failed to schedule reminder: %w: %s", err, out)
	}

	return nil
}

func parseTime(t string) (time.Time, error) {
	now := time.Now()
	relativeTime, err := time.ParseDuration(t)

	if err != nil {
		absoluteTime, err := time.Parse(time.Kitchen, t)
		if err != nil {
			return time.Time{}, fmt.Errorf("failed to parse time, it must be a relative string (5m, 1h) or absolute string (11:30PM): %w", err)
		}

		reminderTime := time.Date(now.Year(), now.Month(), now.Day(), absoluteTime.Hour(), absoluteTime.Minute(), 0, 0, now.Location())

		if now.After(reminderTime) {
			return reminderTime.AddDate(0, 0, 1), nil
		}

		return reminderTime, nil
	}

	if relativeTime < 0 {
		return time.Time{}, fmt.Errorf("time cannot be negative")
	}

	return now.Add(relativeTime), nil
}

func Create(cmd *cobra.Command, args []string) error {
	reminderId, err := generateUUIDv4()

	if err != nil {
		return err
	}

	reminderTime, err := parseTime(args[0])
	if err != nil {
		return err
	}

	reminderMessage := args[1]
	if strings.TrimSpace(reminderMessage) == "" {
		return fmt.Errorf("reminder message cannot be empty")
	}

	configDir, err := os.UserConfigDir()
	if err != nil {
		return err
	}

	r := Reminder{
		ID:      reminderId,
		Time:    reminderTime.Unix(),
		Message: reminderMessage,
	}

	reminderPath := filepath.Join(configDir, "nag", "reminders", reminderId+".json")

	reminderJson, err := json.Marshal(r)
	if err != nil {
		return err
	}

	if err := os.MkdirAll(filepath.Dir(reminderPath), 0o755); err != nil {
		return err
	}

	err = os.WriteFile(reminderPath, reminderJson, 0o644)
	if err != nil {
		return err
	}

	nagPath, err := os.Executable()
	if err != nil {
		return err
	}

	timer := exec.Command(
		"systemd-run",
		"--user",
		fmt.Sprintf("--on-calendar=@%d", reminderTime.Unix()),
		"--timer-property=AccuracySec=1s",
		"--collect",
		"--expand-environment=no",
		"--",
		nagPath,
		"_internal-remind",
		reminderId,
	)

	if out, err := timer.CombinedOutput(); err != nil {
		return fmt.Errorf("failed to schedule reminder: %w: %s", err, out)
	}

	ui.PrintSuccess("Reminder created successfully")

	return nil
}

func Fire(cmd *cobra.Command, args []string) error {
	r, rPath, err := loadReminder(args[0])
	if err != nil {
		return err
	}

	n, err := notification.New("nag")
	if err != nil {
		return err
	}
	defer n.Shutdown()

	id, err := n.Send(notification.Notification{
		Title:   "Reminder",
		Body:    r.Message,
		Urgency: notification.UrgencyCritical,
		Timeout: notification.TimeoutNever,
		Actions: []notification.Action{
			{Key: "snooze", Label: "Snooze 10m", Callback: func() {
				snooze(r)
			}},
		},
	})
	if err != nil {
		return err
	}

	res, err := n.Wait(context.Background(), id)
	if err != nil {
		return err
	}

	if res.Dismissed() {
		err = os.Remove(rPath)
		if err != nil {
			return err
		}
	}

	return nil
}
