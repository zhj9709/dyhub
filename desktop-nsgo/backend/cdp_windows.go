//go:build windows

package backend

import (
	"os/exec"
	"syscall"
)

const createNoWindow = 0x08000000

func configureHidden(cmd *exec.Cmd, hide bool) {
	if hide {
		cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: createNoWindow}
	}
}

func killPIDTreeSync(pid int) {
	cmd := exec.Command("taskkill", "/PID", itoa(pid), "/T", "/F")
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: createNoWindow}
	_ = cmd.Run()
}

func killPIDTree(pid int) {
	killPIDTreeSync(pid)
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}
