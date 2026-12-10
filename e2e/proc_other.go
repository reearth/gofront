//go:build !linux

package e2e

import "syscall"

// sysProcAttr is nil: only Linux can tie a child's life to its parent's
// without more machinery (process groups, Windows job objects).
func sysProcAttr() *syscall.SysProcAttr { return nil }
