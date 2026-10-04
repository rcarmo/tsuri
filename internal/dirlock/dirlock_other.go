//go:build !unix

package dirlock

func lockOS(string) (func(), error) { return func() {}, nil }

// SyncDir is a no-op where directories cannot be synced.
func SyncDir(string) error { return nil }
