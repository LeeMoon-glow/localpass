//go:build darwin

package core

/*
#cgo LDFLAGS: -framework LocalAuthentication -framework Foundation
#include <stdbool.h>
#include <stdlib.h>

bool authenticateUser(const char* reason);
*/
import "C"
import (
	"errors"
	"unsafe"
)

// AuthenticateBiometric prompts the user for Touch ID / Password
func AuthenticateBiometric(reason string) error {
	cReason := C.CString(reason)
	defer C.free(unsafe.Pointer(cReason))

	success := C.authenticateUser(cReason)
	if !success {
		return errors.New("authentication failed or canceled")
	}
	return nil
}

// IsBiometricSupported returns true if the OS is supported
func IsBiometricSupported() bool {
	return true
}
