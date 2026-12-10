//go:build !windows

package cli

// enableANSI is only needed on Windows; every other terminal understands the codes.
func enableANSI() bool {
	return true
}
