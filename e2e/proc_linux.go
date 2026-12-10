package e2e

import "syscall"

// sysProcAttr has Linux kill the program when the test binary dies, as on a
// go test timeout, so that it does not keep its port.
func sysProcAttr() *syscall.SysProcAttr {
	return &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL}
}
