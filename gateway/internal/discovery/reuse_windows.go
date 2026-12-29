package discovery

import "syscall"

// Windows only announces.
func reusePort(_, _ string, _ syscall.RawConn) error { return nil }
