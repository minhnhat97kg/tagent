//go:build !audiocpp

package main

import (
	"fmt"
	"os"
)

// Without the audiocpp tag there is no engine, but the package must still build for
// `go build ./...` and `go vet ./...`. Use the tts-server target in the Makefile.
func main() {
	fmt.Fprintln(os.Stderr, "tts-server: rebuild with -tags audiocpp (make tts-server)")
	os.Exit(1)
}
