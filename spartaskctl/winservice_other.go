//go:build !windows

package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"syscall"
	"time"
)

func configureChildProcess(cmd *exec.Cmd) {}

func killChildProcess(cmd *exec.Cmd, waitDone <-chan error, timeout time.Duration) error {
	if cmd.Process == nil {
		return nil
	}
	if err := cmd.Process.Signal(syscall.SIGTERM); err != nil && !errors.Is(err, os.ErrProcessDone) {
		return err
	}
	select {
	case <-waitDone:
		return nil
	case <-time.After(timeout):
		if err := cmd.Process.Kill(); err != nil && !errors.Is(err, os.ErrProcessDone) {
			return fmt.Errorf("kill process %d: %w", cmd.Process.Pid, err)
		}
		<-waitDone
		return nil
	}
}

func runWindowsService(s stack) error {
	return errors.New("Windows service mode runs on Windows only")
}

func winServiceInstall(ctx context.Context, exePath, dataDir string) error {
	return errors.New("Windows service management runs on Windows only")
}

func winServiceStart(ctx context.Context) error {
	return errors.New("Windows service management runs on Windows only")
}

func winServiceStop(ctx context.Context) error {
	return errors.New("Windows service management runs on Windows only")
}

func winServiceDelete(ctx context.Context) error {
	return errors.New("Windows service management runs on Windows only")
}

func winServiceState(ctx context.Context) (string, error) {
	return "", errors.New("Windows service management runs on Windows only")
}

func winFirewallAllowWeb(ctx context.Context) error           { return nil }
func winFirewallRemoveWeb(ctx context.Context) error          { return nil }
func winFirewallAllowLocalLAN(ctx context.Context, _ int) error { return nil }
func winFirewallRemoveLocalLAN(ctx context.Context) error     { return nil }
func winWarnIfPublicNetworkProfile(ctx context.Context)       {}
func winSystemMemoryBytes() (uint64, error)                   { return 0, nil }
func winFreeDiskBytes(_ string) (uint64, error)               { return 0, nil }
func winBackupTaskInstall(ctx context.Context, _, _ string) error { return nil }
func winBackupTaskRemove(ctx context.Context) error               { return nil }
func restrictNativeRootACL(ctx context.Context, _ string) error   { return nil }
func restrictNativeDirACL(ctx context.Context, _ string) error    { return nil }
func restrictNativeSecretACL(ctx context.Context, _ string) error { return nil }
func allowPublicReadFileACL(ctx context.Context, _ string) error  { return nil }
func grantTempCurrentUserPostgresAccess(ctx context.Context, _ ...string) (func(), error) {
	return func() {}, nil
}
