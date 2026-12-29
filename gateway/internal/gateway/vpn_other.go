//go:build !windows && !darwin

package gateway

import "errors"

// Detect is only supported on Windows.
func Detect(string) Detector {
	return func() (Scan, error) {
		return Scan{}, errors.New("VPN detection works only on Windows (use -test-networks)")
	}
}
