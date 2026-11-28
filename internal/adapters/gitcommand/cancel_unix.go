//go:build unix

package gitcommand

import (
	"errors"
	"os"
	"os/exec"
	"syscall"
)

func configureCancellation(cmd *exec.Cmd) {
	// Setsid creates a new session and process group (pgid == pid) while
	// detaching /dev/tty so interactive SSH prompts fail fast instead of
	// stopping on SIGTTIN, without overriding user core.sshCommand config.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	cmd.Cancel = func() error {
		err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		if errors.Is(err, syscall.ESRCH) {
			return os.ErrProcessDone
		}
		return err
	}
}
