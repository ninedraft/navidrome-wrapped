//go:build !unix

package storage

// PreparePrivateState leaves file protection to the host on non-Unix systems.
func PreparePrivateState(string) error {
	return nil
}

// ValidatePrivateState leaves file protection to the host on non-Unix systems.
func ValidatePrivateState(string) error {
	return nil
}
