//go:build linux || darwin || freebsd

package refcorpus

import (
	"os"
	"runtime"
	"syscall"
)

func peakRSS(state *os.ProcessState) *int64 {
	usage, ok := state.SysUsage().(*syscall.Rusage)
	if !ok {
		return nil
	}
	value := int64(usage.Maxrss)
	if runtime.GOOS != "darwin" {
		value *= 1024
	}
	return &value
}
