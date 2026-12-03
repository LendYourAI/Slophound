//go:build windows

package upgrade

import (
	"fmt"
	"os/exec"
	"syscall"
)

func defaultScheduleWindowsSelfDelete(exePath string) error {
	args, err := BuildWindowsSelfDeleteArgs(exePath)
	if err != nil {
		return err
	}
	cmd := exec.Command("cmd.exe")
	cmd.SysProcAttr = &syscall.SysProcAttr{
		CmdLine: fmt.Sprintf("cmd.exe %s %s", args[0], args[1]),
	}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("schedule self-delete: %w", err)
	}
	return nil
}
