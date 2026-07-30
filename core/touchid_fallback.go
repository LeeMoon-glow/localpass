//go:build !darwin

package core

import "errors"

// AuthenticateBiometric prompts the user for Touch ID / Password
func AuthenticateBiometric(reason string) error {
	return errors.New("biometrics not supported on this platform")
}

// IsBiometricSupported returns true if the OS is supported
func IsBiometricSupported() bool {
	return false
}
