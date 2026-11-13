//go:build !windows

package netx

import "syscall"

var refusedErrs = []error{syscall.ECONNREFUSED}
