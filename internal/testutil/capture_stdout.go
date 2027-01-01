package testutil

import (
	"io"
	"os"
	"testing"

	"github.com/stretchr/testify/require"
)

// CaptureStdout runs fn and returns everything it wrote to os.Stdout. ANSI styling is left
// in place; strip it in the caller if the output is matched against plain text.
//
// Not safe for parallel use: it swaps the process-wide os.Stdout.
func CaptureStdout(t *testing.T, fn func()) string {
	t.Helper()

	r, w, err := os.Pipe()
	require.NoError(t, err)
	orig := os.Stdout
	os.Stdout = w
	t.Cleanup(func() { os.Stdout = orig })

	// Drain concurrently so a large output cannot fill the pipe and block fn.
	done := make(chan string, 1)
	go func() {
		b, _ := io.ReadAll(r)
		done <- string(b)
	}()

	fn()

	require.NoError(t, w.Close())
	os.Stdout = orig
	return <-done
}
