// Package notification provides a small wrapper around
// github.com/esiqveland/notify for sending desktop notifications that follow
// the freedesktop.org Desktop Notifications specification, including support
// for action buttons that trigger Go callbacks.
//
// Basic usage:
//
//	n, err := notification.New("myapp")
//	if err != nil { ... }
//	defer n.Shutdown()
//
//	id, err := n.Send(notification.Notification{
//		Title: "Reminder",
//		Body:  "Stand up and stretch",
//		Actions: []notification.Action{
//			{Key: "snooze", Label: "Snooze", Callback: func() { ... }},
//			{Key: "done", Label: "Done", Callback: func() { ... }},
//		},
//	})
package notification

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/esiqveland/notify"
	"github.com/godbus/dbus/v5"
)

// Urgency is the urgency level of a notification. The zero value is
// UrgencyNormal.
type Urgency int

const (
	UrgencyNormal Urgency = iota
	UrgencyLow
	UrgencyCritical
)

func (u Urgency) toNotify() notify.Urgency {
	switch u {
	case UrgencyLow:
		return notify.UrgencyLow
	case UrgencyCritical:
		return notify.UrgencyCritical
	default:
		return notify.UrgencyNormal
	}
}

// CloseReason is the reason a notification was closed.
type CloseReason = notify.Reason

const (
	ReasonExpired         = notify.ReasonExpired
	ReasonDismissedByUser = notify.ReasonDismissedByUser
	ReasonClosedByCall    = notify.ReasonClosedByCall
	ReasonUnknown         = notify.ReasonUnknown
)

// Timeout values with special meaning for Notification.Timeout.
const (
	// TimeoutDefault lets the notification server decide (the default when Timeout is 0).
	TimeoutDefault = notify.ExpireTimeoutSetByNotificationServer
	// TimeoutNever keeps the notification open until it is dismissed.
	// Note: a zero Timeout means TimeoutDefault, so use this constant explicitly.
	TimeoutNever time.Duration = -2
)

// DefaultActionKey is the action key servers send when the notification body
// itself is clicked (if supported by the server).
const DefaultActionKey = "default"

// ErrClosed is returned when using a Notifier after Shutdown.
var ErrClosed = errors.New("notification: notifier is shut down")

// Action is a button shown on the notification. Callback runs in its own
// goroutine when the user clicks the button.
type Action struct {
	// Key identifies the action. Use DefaultActionKey to handle clicks on the
	// notification body itself.
	Key string
	// Label is the text shown on the button.
	Label string
	// Callback is invoked when the action is triggered. May be nil.
	Callback func()
}

// Notification describes a notification to send.
type Notification struct {
	// AppName overrides the Notifier's application name. Optional.
	AppName string
	// Title is the notification summary.
	Title string
	// Body is the notification body. Many servers support basic markup.
	Body string
	// Icon is a freedesktop icon name or an absolute file path. Optional.
	Icon string
	// Urgency of the notification. Defaults to UrgencyNormal.
	Urgency Urgency
	// Timeout controls how long the notification is shown. Zero means
	// TimeoutDefault; use TimeoutNever to keep it until dismissed.
	Timeout time.Duration
	// ReplacesID replaces an existing notification with this ID. Optional.
	ReplacesID uint32
	// Actions are buttons displayed on the notification.
	Actions []Action
	// OnClosed is called (in its own goroutine) when the notification closes.
	// Optional.
	OnClosed func(reason CloseReason)
	// Hints are extra freedesktop hints. Optional.
	Hints map[string]dbus.Variant
}

// closeGracePeriod is how long action callbacks stay registered after a
// notification closes. Some servers emit NotificationClosed before
// ActionInvoked, so a click can arrive shortly after the close signal.
const closeGracePeriod = 250 * time.Millisecond

// Result describes how a notification finished.
type Result struct {
	// Action is the key of the action the user clicked, or "" if the
	// notification closed without an action being invoked.
	Action string
	// Reason is why the notification closed. It is only set when Action is
	// ""; servers usually also close the notification after an action, but
	// that close is not reported here.
	Reason CloseReason
}

// Dismissed reports whether the user closed the notification without
// clicking an action.
func (r Result) Dismissed() bool {
	return r.Action == "" && r.Reason == ReasonDismissedByUser
}

type pending struct {
	actions  map[string]func()
	onClosed func(CloseReason)
	// result is set before done is closed. Guarded by Notifier.mu.
	result Result

	// done is closed once the notification is finished (an action was
	// invoked, or it closed and the grace period passed). finished is
	// guarded by Notifier.mu.
	done     chan struct{}
	finished bool
	// callbacks tracks running callbacks so Wait can block until they return.
	callbacks sync.WaitGroup
}

// finish records the result and marks p finished. The entry stays in
// n.pending until Wait collects it. Caller must hold n.mu.
func (n *Notifier) finish(p *pending, res Result) {
	if p.finished {
		return
	}
	p.result = res
	p.finished = true
	close(p.done)
}

// Notifier sends notifications over the D-Bus session bus and dispatches
// action and close callbacks. It is safe for concurrent use.
type Notifier struct {
	appName  string
	conn     *dbus.Conn
	notifier notify.Notifier

	mu      sync.Mutex
	pending map[uint32]*pending
	closed  bool
}

// New connects to the session bus and returns a Notifier that uses appName
// as the default application name.
func New(appName string) (*Notifier, error) {
	conn, err := dbus.SessionBusPrivate()
	if err != nil {
		return nil, fmt.Errorf("notification: connect to session bus: %w", err)
	}
	if err := conn.Auth(nil); err != nil {
		conn.Close()
		return nil, fmt.Errorf("notification: authenticate session bus: %w", err)
	}
	if err := conn.Hello(); err != nil {
		conn.Close()
		return nil, fmt.Errorf("notification: session bus hello: %w", err)
	}

	n := &Notifier{
		appName: appName,
		conn:    conn,
		pending: make(map[uint32]*pending),
	}

	inner, err := notify.New(conn,
		notify.WithOnAction(n.handleAction),
		notify.WithOnClosed(n.handleClosed),
	)
	if err != nil {
		conn.Close()
		return nil, fmt.Errorf("notification: create notifier: %w", err)
	}
	n.notifier = inner
	return n, nil
}

// Send displays a notification and returns its server-assigned ID.
func (n *Notifier) Send(note Notification) (uint32, error) {
	appName := note.AppName
	if appName == "" {
		appName = n.appName
	}

	timeout := note.Timeout
	switch {
	case timeout == 0:
		timeout = TimeoutDefault
	case timeout == TimeoutNever:
		timeout = notify.ExpireTimeoutNever
	}

	msg := notify.Notification{
		AppName:       appName,
		ReplacesID:    note.ReplacesID,
		AppIcon:       note.Icon,
		Summary:       note.Title,
		Body:          note.Body,
		ExpireTimeout: timeout,
	}
	for k, v := range note.Hints {
		msg.AddHint(notify.Hint{ID: k, Variant: v})
	}
	msg.SetUrgency(note.Urgency.toNotify())

	p := &pending{
		actions:  make(map[string]func()),
		onClosed: note.OnClosed,
		done:     make(chan struct{}),
	}
	for _, a := range note.Actions {
		if a.Key == "" {
			return 0, errors.New("notification: action key must not be empty")
		}
		msg.Actions = append(msg.Actions, notify.Action{Key: a.Key, Label: a.Label})
		if a.Callback != nil {
			p.actions[a.Key] = a.Callback
		}
	}

	// Hold the lock while sending so that signals for this ID, which may
	// arrive before SendNotification returns, wait until callbacks are
	// registered.
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.closed {
		return 0, ErrClosed
	}

	id, err := n.notifier.SendNotification(msg)
	if err != nil {
		return 0, fmt.Errorf("notification: send: %w", err)
	}
	if old, ok := n.pending[id]; ok {
		// ID reused via ReplacesID: release anyone waiting on the old one.
		n.finish(old, Result{Reason: ReasonClosedByCall})
	}
	n.pending[id] = p
	return id, nil
}

// ErrUnknownID is returned by Wait for an ID that was not sent by this
// Notifier or whose result was already collected.
var ErrUnknownID = errors.New("notification: unknown notification ID")

// Wait blocks until the notification with the given ID is finished, meaning
// the user clicked an action or the notification was closed, and any
// callbacks it triggered have returned. It reports what happened.
//
// It returns ctx.Err() if ctx is cancelled and ErrClosed if the Notifier is
// shut down first. Each ID's result can be collected once.
//
// Callbacks only fire while the Notifier is alive, so short-lived programs
// (for example a CLI command that sends one notification) must call Wait
// before Shutdown, or button clicks will be lost.
func (n *Notifier) Wait(ctx context.Context, id uint32) (Result, error) {
	n.mu.Lock()
	p, ok := n.pending[id]
	n.mu.Unlock()
	if !ok {
		return Result{}, ErrUnknownID
	}
	select {
	case <-p.done:
	case <-ctx.Done():
		return Result{}, ctx.Err()
	}
	p.callbacks.Wait()

	n.mu.Lock()
	defer n.mu.Unlock()
	if n.pending[id] == p {
		delete(n.pending, id)
	}
	if p.result == (Result{}) {
		return Result{}, ErrClosed
	}
	return p.result, nil
}

// Close asks the server to close the notification with the given ID.
func (n *Notifier) Close(id uint32) error {
	n.mu.Lock()
	closed := n.closed
	n.mu.Unlock()
	if closed {
		return ErrClosed
	}
	if _, err := n.notifier.CloseNotification(id); err != nil {
		return fmt.Errorf("notification: close %d: %w", id, err)
	}
	return nil
}

// Capabilities returns the capabilities reported by the notification server
// (for example "actions", "body-markup").
func (n *Notifier) Capabilities() ([]string, error) {
	return n.notifier.GetCapabilities()
}

// SupportsActions reports whether the server can display action buttons.
func (n *Notifier) SupportsActions() bool {
	caps, err := n.Capabilities()
	if err != nil {
		return false
	}
	for _, c := range caps {
		if c == "actions" {
			return true
		}
	}
	return false
}

// Shutdown stops listening for signals and closes the D-Bus connection.
// Pending callbacks will no longer fire.
func (n *Notifier) Shutdown() error {
	n.mu.Lock()
	if n.closed {
		n.mu.Unlock()
		return nil
	}
	n.closed = true
	for _, p := range n.pending {
		n.finish(p, Result{}) // empty result makes Wait return ErrClosed
	}
	n.mu.Unlock()

	err := n.notifier.Close()
	if cerr := n.conn.Close(); err == nil {
		err = cerr
	}
	return err
}

func (n *Notifier) handleAction(sig *notify.ActionInvokedSignal) {
	n.mu.Lock()
	defer n.mu.Unlock()
	p, ok := n.pending[sig.ID]
	if !ok || p.finished {
		return
	}
	if cb := p.actions[sig.ActionKey]; cb != nil {
		p.callbacks.Add(1)
		go func() {
			defer p.callbacks.Done()
			cb()
		}()
	}
	n.finish(p, Result{Action: sig.ActionKey})
}

func (n *Notifier) handleClosed(sig *notify.NotificationClosedSignal) {
	n.mu.Lock()
	defer n.mu.Unlock()
	p, ok := n.pending[sig.ID]
	if !ok {
		return
	}
	if p.onClosed != nil && !p.finished {
		p.callbacks.Add(1)
		go func() {
			defer p.callbacks.Done()
			p.onClosed(sig.Reason)
		}()
	}
	if p.finished {
		return
	}
	// Keep action callbacks around briefly in case ActionInvoked follows.
	time.AfterFunc(closeGracePeriod, func() {
		n.mu.Lock()
		n.finish(p, Result{Reason: sig.Reason})
		n.mu.Unlock()
	})
}
