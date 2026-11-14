//go:build windows

package netx

import "syscall"

// wsaeconnrefused is WSAECONNREFUSED, which Windows returns for a refused connection.
const wsaeconnrefused = syscall.Errno(10061)

var refusedErrs = []error{syscall.ECONNREFUSED, wsaeconnrefused}
