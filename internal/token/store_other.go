//go:build !darwin && !linux

package token

// New returns ErrUnsupported on platforms without a token backend.
func New(prefix string) (Store, error) {
	return nil, ErrUnsupported
}
