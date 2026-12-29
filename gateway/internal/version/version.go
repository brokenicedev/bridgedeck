// Package version tells which bridgedeck.exe is newer.
package version

import "strconv"

// exe is set at build time by scripts/exe-version.sh: when the sources of
// bridgedeck.exe last changed. The Mac engine carries the one of the exe inside its app.
var exe string

// Exe returns 0 when the program was built without a version.
func Exe() int64 {
	n, _ := strconv.ParseInt(exe, 10, 64)
	return n
}
