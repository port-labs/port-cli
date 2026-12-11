package commands

import (
	"context"
	"time"
)

type contextKey string

const (
	globalFlagsKey contextKey = "globalFlags"
	watchClockKey  contextKey = "watchClock"
)

// GlobalFlags holds global CLI flags.
type GlobalFlags struct {
	ConfigFile         string
	ClientID           string
	ClientSecret       string
	APIURL             string
	TargetClientID     string
	TargetClientSecret string
	TargetAPIURL       string
	Debug              bool
	NoColor            bool
	Quiet              bool
	Verbose            bool
	Yes                bool
	NoEnvFile          bool
}

// WithGlobalFlags adds global flags to the context.
func WithGlobalFlags(ctx context.Context, flags GlobalFlags) context.Context {
	return context.WithValue(ctx, globalFlagsKey, flags)
}

// GetGlobalFlags retrieves global flags from context.
func GetGlobalFlags(ctx context.Context) GlobalFlags {
	flags, ok := ctx.Value(globalFlagsKey).(GlobalFlags)
	if !ok {
		return GlobalFlags{}
	}
	return flags
}

// watchClock is the time source of a command that polls: now reads the time, and sleep waits for d or until
// ctx is done, returning ctx.Err() then.
type watchClock struct {
	now   func() time.Time
	sleep func(ctx context.Context, d time.Duration) error
}

// withWatchClock adds a watch clock to the context, so tests can poll without real waits.
func withWatchClock(ctx context.Context, clock watchClock) context.Context {
	return context.WithValue(ctx, watchClockKey, clock)
}

// getWatchClock retrieves the watch clock from context, or real time when none is set.
func getWatchClock(ctx context.Context) watchClock {
	if clock, ok := ctx.Value(watchClockKey).(watchClock); ok {
		return clock
	}
	return watchClock{now: time.Now, sleep: sleepContext}
}

// sleepContext waits for d, or until ctx is done.
func sleepContext(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
