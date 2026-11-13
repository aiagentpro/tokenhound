//go:build !unix

package config

import "os"

// openNoBlock opens name for reading; platforms without FIFOs cannot block here.
func openNoBlock(name string) (*os.File, error) {
	return os.Open(name)
}
