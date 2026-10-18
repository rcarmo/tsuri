//go:build !unix

package dirlock

import "os"

func lockOS(string) (func(), error) { return func() {}, nil }

// SyncDir is a no-op where directories cannot be synced.
func SyncDir(string) error { return nil }

// SyncDirFile is a no-op where directories cannot be synced.
func SyncDirFile(*os.File) error { return nil }
