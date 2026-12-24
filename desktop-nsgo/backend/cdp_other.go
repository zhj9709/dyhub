//go:build !windows

package backend

import (
	"os/exec"
	"strconv"
)

func configureHidden(cmd *exec.Cmd, hide bool) {}

func killPIDTreeSync(pid int) {
	_ = exec.Command("kill", "-9", strconv.Itoa(pid)).Run()
}

func killPIDTree(pid int) {
	killPIDTreeSync(pid)
}
