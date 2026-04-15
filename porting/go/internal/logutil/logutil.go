// Package logutil provides leveled logging to stderr.
package logutil

import (
	"fmt"
	"os"
)

// Level controls verbosity: 0=warn only, 1=info, 2=debug.
var Level int

// Warn always prints to stderr.
func Warn(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "WARN: "+format+"\n", args...)
}

// Info prints to stderr when Level >= 1.
func Info(format string, args ...any) {
	if Level >= 1 {
		fmt.Fprintf(os.Stderr, "INFO: "+format+"\n", args...)
	}
}

// Debug prints to stderr when Level >= 2.
func Debug(format string, args ...any) {
	if Level >= 2 {
		fmt.Fprintf(os.Stderr, "DEBUG: "+format+"\n", args...)
	}
}
