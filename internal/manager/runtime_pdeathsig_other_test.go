//go:build !linux

package manager

import (
	"fmt"
	"os"
)

// pdeathsigHelper вне Linux недоступен: Pdeathsig есть только в Linux.
func pdeathsigHelper() {
	fmt.Fprintln(os.Stderr, "pdeathsig helper поддерживается только в Linux")
	os.Exit(2)
}
