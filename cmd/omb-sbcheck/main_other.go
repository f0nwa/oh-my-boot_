//go:build !windows

package main

import (
	"fmt"
	"os"
)

func main() {
	fmt.Fprintln(os.Stderr, "omb-sbcheck: supported on Windows UEFI only")
	os.Exit(2)
}
