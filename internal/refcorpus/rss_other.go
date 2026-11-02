//go:build !linux && !darwin && !freebsd

package refcorpus

import "os"

func peakRSS(*os.ProcessState) *int64 { return nil }
