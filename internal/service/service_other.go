//go:build !darwin && !linux

package service

// Install is unsupported on this platform.
func Install(opts Options) error { return ErrUnsupported }

// Uninstall is unsupported on this platform.
func Uninstall(label string) error { return ErrUnsupported }

// Status is unsupported on this platform.
func Status(label string) (AgentStatus, error) { return AgentStatus{}, ErrUnsupported }

// Start is unsupported on this platform.
func Start(label string) error { return ErrUnsupported }
