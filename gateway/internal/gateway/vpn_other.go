//go:build !windows

package gateway

import "errors"

// FortiClient is only supported on Windows.
func FortiClient(string) Detector {
	return func() (VPN, error) {
		return VPN{}, errors.New("FortiClient detection works only on Windows (use -test-networks)")
	}
}
