//go:build windows

package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/user"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"
)

const (
	winCreateNoWindow = 0x08000000

	serviceWin32OwnProcess = 0x00000010
	serviceStopped         = 0x00000001
	serviceStartPending    = 0x00000002
	serviceStopPending     = 0x00000003
	serviceRunning         = 0x00000004

	serviceAcceptStop     = 0x00000001
	serviceAcceptShutdown = 0x00000004

	serviceControlStop        = 0x00000001
	serviceControlInterrogate = 0x00000004
	serviceControlShutdown    = 0x00000005

	// Locale-independent Win32 exit codes returned by sc.exe.
	winErrServiceAlreadyRunning  = 1056
	winErrServiceDoesNotExist    = 1060
	winErrServiceNotActive       = 1062
	winErrServiceMarkedForDelete = 1072

	winFirewallRuleName         = "SparTask-Web"
	winFirewallLocalLANRuleName = "SparTask-Local-LAN"
	winBackupTaskName           = "SparTask Daily Backup"
)

var (
	advapi32                        = syscall.NewLazyDLL("advapi32.dll")
	procStartServiceCtrlDispatcherW = advapi32.NewProc("StartServiceCtrlDispatcherW")
	procRegisterServiceCtrlHandlerW = advapi32.NewProc("RegisterServiceCtrlHandlerExW")
	procSetServiceStatus            = advapi32.NewProc("SetServiceStatus")
)

type serviceTableEntry struct {
	serviceName *uint16
	serviceProc uintptr
}

type serviceStatus struct {
	serviceType             uint32
	currentState            uint32
	controlsAccepted        uint32
	win32ExitCode           uint32
	serviceSpecificExitCode uint32
	checkPoint              uint32
	waitHint                uint32
}

var (
	winSvcMu    sync.Mutex
	winSvcStack stack
	winSvcErr   error
)

func configureChildProcess(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: winCreateNoWindow,
	}
}

func killChildProcess(cmd *exec.Cmd, waitDone <-chan error, timeout time.Duration) error {
	if cmd.Process == nil {
		return nil
	}
	if err := cmd.Process.Kill(); err != nil && !errors.Is(err, os.ErrProcessDone) {
		return err
	}
	select {
	case <-waitDone:
		return nil
	case <-time.After(timeout):
		return fmt.Errorf("process %d did not exit after kill within %s", cmd.Process.Pid, timeout)
	}
}

func exitCodeOf(err error) int {
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return exitErr.ExitCode()
	}
	return -1
}

// runWindowsService connects to the Windows Service Control Manager and supervises the SparTask
// native stack for the lifetime of the service.
func runWindowsService(s stack) error {
	winSvcMu.Lock()
	winSvcStack = s
	winSvcErr = nil
	winSvcMu.Unlock()

	namePtr, err := syscall.UTF16PtrFromString(nativeServiceName)
	if err != nil {
		return err
	}
	table := [2]serviceTableEntry{
		{
			serviceName: namePtr,
			serviceProc: syscall.NewCallback(winServiceMain),
		},
		{},
	}
	r1, _, callErr := procStartServiceCtrlDispatcherW.Call(uintptr(unsafe.Pointer(&table[0])))
	if r1 == 0 {
		return fmt.Errorf("StartServiceCtrlDispatcher: %w (run `spartaskctl native run` for foreground console mode)", callErr)
	}
	winSvcMu.Lock()
	defer winSvcMu.Unlock()
	return winSvcErr
}

func winServiceMain(argc uint32, argv **uint16) uintptr {
	winSvcMu.Lock()
	s := winSvcStack
	winSvcMu.Unlock()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var (
		statusMu     sync.Mutex
		statusHandle uintptr
		stopPulseCh  = make(chan struct{})
		stopOnce     sync.Once
	)
	setStatus := func(state, controls, exitCode, waitHint, checkpoint uint32) {
		statusMu.Lock()
		defer statusMu.Unlock()
		if statusHandle == 0 {
			return
		}
		st := serviceStatus{
			serviceType:      serviceWin32OwnProcess,
			currentState:     state,
			controlsAccepted: controls,
			win32ExitCode:    exitCode,
			checkPoint:       checkpoint,
			waitHint:         waitHint,
		}
		_, _, _ = procSetServiceStatus.Call(statusHandle, uintptr(unsafe.Pointer(&st)))
	}

	namePtr, err := syscall.UTF16PtrFromString(nativeServiceName)
	if err != nil {
		winSvcMu.Lock()
		winSvcErr = err
		winSvcMu.Unlock()
		return 0
	}
	handler := syscall.NewCallback(func(control, eventType uint32, eventData, context uintptr) uintptr {
		switch control {
		case serviceControlStop, serviceControlShutdown:
			stopOnce.Do(func() {
				setStatus(serviceStopPending, 0, 0, 30000, 1)
				close(stopPulseCh)
				cancel()
			})
		case serviceControlInterrogate:
			// Status already reported.
		}
		return 0
	})
	h, _, _ := procRegisterServiceCtrlHandlerW.Call(uintptr(unsafe.Pointer(namePtr)), handler, 0)
	if h == 0 {
		winSvcMu.Lock()
		winSvcErr = errors.New("RegisterServiceCtrlHandlerEx failed")
		winSvcMu.Unlock()
		return 0
	}
	statusMu.Lock()
	statusHandle = h
	statusMu.Unlock()

	setStatus(serviceStartPending, 0, 0, 60000, 1)
	setStatus(serviceRunning, serviceAcceptStop|serviceAcceptShutdown, 0, 0, 0)

	// Heartbeat SERVICE_STOP_PENDING checkpoints while shutting down so SCM never times out
	// during full reverse-order drain (API/Worker/Scheduler + NATS + PostgreSQL).
	doneCh := make(chan struct{})
	var pulseWG sync.WaitGroup
	pulseWG.Add(1)
	go func() {
		defer pulseWG.Done()
		select {
		case <-stopPulseCh:
		case <-doneCh:
			return
		}
		ticker := time.NewTicker(5 * time.Second)
		defer ticker.Stop()
		var cp uint32 = 2
		for {
			select {
			case <-doneCh:
				return
			case <-ticker.C:
				setStatus(serviceStopPending, 0, 0, 30000, cp)
				cp++
			}
		}
	}()

	runErr := superviseNative(ctx, s)
	close(doneCh)
	pulseWG.Wait()

	if runErr != nil && !errors.Is(runErr, context.Canceled) {
		winSvcMu.Lock()
		winSvcErr = runErr
		winSvcMu.Unlock()
		setStatus(serviceStopped, 0, 1, 0, 0)
		return 0
	}
	setStatus(serviceStopped, 0, 0, 0, 0)
	return 0
}

func runSC(ctx context.Context, args ...string) (string, int, error) {
	cmd := exec.CommandContext(ctx, "sc.exe", args...)
	configureChildProcess(cmd)
	out, err := cmd.CombinedOutput()
	return strings.TrimSpace(string(out)), exitCodeOf(err), err
}

// winServiceInstall registers (or updates) the SparTask Windows Service to auto-start on boot.
func winServiceInstall(ctx context.Context, exePath, dataDir string) error {
	binPath := fmt.Sprintf(`"%s" -dir "%s" native service`, exePath, dataDir)
	state, err := winServiceState(ctx)
	if err != nil {
		return err
	}
	if state == "" {
		if out, _, err := runSC(ctx, "create", nativeServiceName,
			"binPath=", binPath,
			"start=", "auto",
			"DisplayName=", "SparTask Automation Platform",
		); err != nil {
			return fmt.Errorf("create Windows service: %w: %s", err, out)
		}
	} else {
		if out, _, err := runSC(ctx, "config", nativeServiceName,
			"binPath=", binPath,
			"start=", "auto",
			"DisplayName=", "SparTask Automation Platform",
		); err != nil {
			return fmt.Errorf("update Windows service: %w: %s", err, out)
		}
	}
	if out, _, err := runSC(ctx, "description", nativeServiceName, "SparTask workflow automation server (PostgreSQL, NATS, API, Worker, Scheduler)"); err != nil {
		fmt.Fprintf(os.Stderr, "warning: set service description: %v (%s)\n", err, out)
	}
	if out, _, err := runSC(ctx, "failure", nativeServiceName, "reset=", "86400", "actions=", "restart/5000/restart/15000/restart/30000"); err != nil {
		fmt.Fprintf(os.Stderr, "warning: set service recovery actions: %v (%s)\n", err, out)
	}
	return nil
}

func winServiceStart(ctx context.Context) error {
	state, err := winServiceState(ctx)
	if err != nil {
		return err
	}
	if state == "RUNNING" {
		return nil
	}
	if out, code, err := runSC(ctx, "start", nativeServiceName); err != nil && code != winErrServiceAlreadyRunning {
		return fmt.Errorf("start Windows service %s (code %d): %w: %s", nativeServiceName, code, err, out)
	}
	deadline := time.Now().Add(60 * time.Second)
	for time.Now().Before(deadline) {
		st, stateErr := winServiceState(ctx)
		if stateErr == nil {
			if st == "RUNNING" {
				return nil
			}
			if st == "STOPPED" {
				return fmt.Errorf("Windows service %s stopped immediately after start (check logs\\service.log)", nativeServiceName)
			}
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Second):
		}
	}
	return fmt.Errorf("Windows service %s did not reach RUNNING state within 60s", nativeServiceName)
}

func winServiceStop(ctx context.Context) error {
	state, err := winServiceState(ctx)
	if err != nil {
		return err
	}
	if state == "" || state == "STOPPED" {
		return nil
	}
	if out, code, err := runSC(ctx, "stop", nativeServiceName); err != nil && code != winErrServiceNotActive && code != winErrServiceDoesNotExist {
		return fmt.Errorf("stop Windows service %s (code %d): %w: %s", nativeServiceName, code, err, out)
	}
	deadline := time.Now().Add(75 * time.Second)
	for time.Now().Before(deadline) {
		st, stateErr := winServiceState(ctx)
		if stateErr == nil && (st == "" || st == "STOPPED") {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Second):
		}
	}
	return fmt.Errorf("Windows service %s did not stop within 75s", nativeServiceName)
}

func winServiceDelete(ctx context.Context) error {
	if err := winServiceStop(ctx); err != nil {
		return err
	}
	state, err := winServiceState(ctx)
	if err != nil {
		return err
	}
	if state == "" {
		return nil
	}
	if out, code, err := runSC(ctx, "delete", nativeServiceName); err != nil && code != winErrServiceDoesNotExist && code != winErrServiceMarkedForDelete {
		return fmt.Errorf("delete Windows service %s (code %d): %w: %s", nativeServiceName, code, err, out)
	}
	return nil
}

// winServiceState returns RUNNING, STOPPED, START_PENDING, STOP_PENDING, or "" if not installed.
// sc.exe prints the STATE keyword and state token in English across Windows locales.
func winServiceState(ctx context.Context) (string, error) {
	out, code, err := runSC(ctx, "query", nativeServiceName)
	if err != nil {
		if code == winErrServiceDoesNotExist {
			return "", nil
		}
		return "", fmt.Errorf("query Windows service %s (code %d): %w: %s", nativeServiceName, code, err, out)
	}
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(strings.ToUpper(line), "STATE") {
			fields := strings.Fields(line)
			if len(fields) >= 4 {
				return strings.ToUpper(fields[3]), nil
			}
		}
	}
	return "UNKNOWN", nil
}

func winFirewallAllowWeb(ctx context.Context) error {
	if err := winFirewallRemoveWeb(ctx); err != nil {
		fmt.Fprintf(os.Stderr, "warning: clean previous firewall rule: %v\n", err)
	}
	cmd := exec.CommandContext(ctx, "netsh.exe", "advfirewall", "firewall", "add", "rule",
		"name="+winFirewallRuleName,
		"dir=in",
		"action=allow",
		"protocol=TCP",
		"localport=80,443",
	)
	configureChildProcess(cmd)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("add firewall rule: %w: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

func winFirewallRemoveWeb(ctx context.Context) error {
	return winFirewallRemoveRule(ctx, winFirewallRuleName)
}

// winFirewallAllowLocalLAN opens the local-mode HTTP port strictly on the Windows Private network
// profile (office/home Wi-Fi) and only for peers on the local subnet, never on Public networks.
func winFirewallAllowLocalLAN(ctx context.Context, port int) error {
	if err := winFirewallRemoveLocalLAN(ctx); err != nil {
		fmt.Fprintf(os.Stderr, "warning: clean previous LAN firewall rule: %v\n", err)
	}
	cmd := exec.CommandContext(ctx, "netsh.exe", "advfirewall", "firewall", "add", "rule",
		"name="+winFirewallLocalLANRuleName,
		"dir=in",
		"action=allow",
		"protocol=TCP",
		fmt.Sprintf("localport=%d", port),
		"profile=private",
		"remoteip=LocalSubnet",
	)
	configureChildProcess(cmd)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("add private LAN firewall rule: %w: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

// winWarnIfPublicNetworkProfile warns the operator if Windows currently classifies the active
// network as Public (in which case the Private-only firewall rule blocks LAN phones).
func winWarnIfPublicNetworkProfile(ctx context.Context) {
	cmd := exec.CommandContext(ctx, "netsh.exe", "advfirewall", "show", "currentprofile")
	configureChildProcess(cmd)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return
	}
	text := strings.ToLower(string(out))
	if strings.Contains(text, "public profile") && !strings.Contains(text, "private profile") && !strings.Contains(text, "domain profile") {
		fmt.Fprintln(os.Stderr, "WARNING: Windows network profile is currently 'Public'. The LAN firewall rule only allows 'Private' networks.")
		fmt.Fprintln(os.Stderr, "         Switch your Wi-Fi / Ethernet network profile to 'Private' in Windows Settings so phones on the same Wi-Fi can connect.")
	}
}

type winMemoryStatusEx struct {
	Length               uint32
	MemoryLoad           uint32
	TotalPhys            uint64
	AvailPhys            uint64
	TotalPageFile        uint64
	AvailPageFile        uint64
	TotalVirtual         uint64
	AvailVirtual         uint64
	AvailExtendedVirtual uint64
}

// winSystemMemoryBytes returns total physical RAM in bytes via GlobalMemoryStatusEx.
func winSystemMemoryBytes() (uint64, error) {
	var st winMemoryStatusEx
	st.Length = uint32(unsafe.Sizeof(st))
	k32 := syscall.NewLazyDLL("kernel32.dll")
	proc := k32.NewProc("GlobalMemoryStatusEx")
	r1, _, err := proc.Call(uintptr(unsafe.Pointer(&st)))
	if r1 == 0 {
		return 0, fmt.Errorf("GlobalMemoryStatusEx: %w", err)
	}
	return st.TotalPhys, nil
}

// winFreeDiskBytes returns available free bytes on the volume containing dir via GetDiskFreeSpaceExW.
func winFreeDiskBytes(dir string) (uint64, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		// Fallback to volume root or parent if dir cannot be created yet.
		dir = "."
	}
	p, err := syscall.UTF16PtrFromString(dir)
	if err != nil {
		return 0, err
	}
	var freeAvail, totalBytes, totalFree uint64
	k32 := syscall.NewLazyDLL("kernel32.dll")
	proc := k32.NewProc("GetDiskFreeSpaceExW")
	r1, _, callErr := proc.Call(
		uintptr(unsafe.Pointer(p)),
		uintptr(unsafe.Pointer(&freeAvail)),
		uintptr(unsafe.Pointer(&totalBytes)),
		uintptr(unsafe.Pointer(&totalFree)),
	)
	if r1 == 0 {
		return 0, fmt.Errorf("GetDiskFreeSpaceExW(%s): %w", dir, callErr)
	}
	return freeAvail, nil
}

func winFirewallRemoveLocalLAN(ctx context.Context) error {
	return winFirewallRemoveRule(ctx, winFirewallLocalLANRuleName)
}

func winFirewallRemoveRule(ctx context.Context, name string) error {
	cmd := exec.CommandContext(ctx, "netsh.exe", "advfirewall", "firewall", "delete", "rule",
		"name="+name,
	)
	configureChildProcess(cmd)
	if out, err := cmd.CombinedOutput(); err != nil {
		// Exit code 1 means the rule was not present.
		if exitCodeOf(err) == 1 {
			return nil
		}
		return fmt.Errorf("delete firewall rule %s: %w: %s", name, err, strings.TrimSpace(string(out)))
	}
	return nil
}

func winBackupTaskInstall(ctx context.Context, exePath, dataDir string) error {
	taskCmd := fmt.Sprintf(`"%s" -dir "%s" backup`, exePath, dataDir)
	cmd := exec.CommandContext(ctx, "schtasks.exe", "/Create", "/F",
		"/TN", winBackupTaskName,
		"/SC", "DAILY",
		"/ST", "03:30",
		"/RU", "SYSTEM",
		"/RL", "HIGHEST",
		"/TR", taskCmd,
	)
	configureChildProcess(cmd)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("create daily backup task: %w: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

func winBackupTaskRemove(ctx context.Context) error {
	cmd := exec.CommandContext(ctx, "schtasks.exe", "/Delete", "/F", "/TN", winBackupTaskName)
	configureChildProcess(cmd)
	if out, err := cmd.CombinedOutput(); err != nil {
		// Exit code 1 means the scheduled task does not exist.
		if exitCodeOf(err) == 1 {
			return nil
		}
		return fmt.Errorf("delete daily backup task: %w: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

// restrictNativeRootACL resets ownership to Administrators and locks down the root
// ProgramData\SparTask directory so standard users cannot create files, overwrite rollback bins,
// or read temporary files during .env writes. It grants non-inheriting traverse-only (X) on the
// root folder so standard users can open the explicitly readable install-url.txt via Start Menu.
func restrictNativeRootACL(ctx context.Context, rootDir string) error {
	ownCmd := exec.CommandContext(ctx, "icacls.exe", rootDir, "/setowner", "*S-1-5-32-544", "/T", "/C")
	configureChildProcess(ownCmd)
	if out, err := ownCmd.CombinedOutput(); err != nil {
		return fmt.Errorf("set owner on %s: %w: %s", rootDir, err, strings.TrimSpace(string(out)))
	}
	aclCmd := exec.CommandContext(ctx, "icacls.exe", rootDir, "/inheritance:r",
		"/grant:r", "*S-1-5-32-544:(OI)(CI)F", "*S-1-5-18:(OI)(CI)F", "*S-1-5-32-545:(X)")
	configureChildProcess(aclCmd)
	if out, err := aclCmd.CombinedOutput(); err != nil {
		return fmt.Errorf("restrict root ACL on %s: %w: %s", rootDir, err, strings.TrimSpace(string(out)))
	}
	return nil
}

// restrictNativeDirACL resets ownership to Administrators and locks down a sensitive directory
// (data, certs, .secrets, backups, logs) with inheritance onto all children to Administrators and
// SYSTEM only.
func restrictNativeDirACL(ctx context.Context, dir string) error {
	ownCmd := exec.CommandContext(ctx, "icacls.exe", dir, "/setowner", "*S-1-5-32-544", "/T", "/C")
	configureChildProcess(ownCmd)
	if out, err := ownCmd.CombinedOutput(); err != nil {
		return fmt.Errorf("set owner on %s: %w: %s", dir, err, strings.TrimSpace(string(out)))
	}
	cmd := exec.CommandContext(ctx, "icacls.exe", dir, "/inheritance:r",
		"/grant:r", "*S-1-5-32-544:(OI)(CI)F", "*S-1-5-18:(OI)(CI)F")
	configureChildProcess(cmd)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("restrict directory ACL on %s: %w: %s", dir, err, strings.TrimSpace(string(out)))
	}
	return nil
}

// restrictNativeSecretACL limits a single secret file (.env, install-state.json) to Administrators
// and SYSTEM only.
func restrictNativeSecretACL(ctx context.Context, path string) error {
	cmd := exec.CommandContext(ctx, "icacls.exe", path, "/inheritance:r",
		"/grant:r", "*S-1-5-32-544:F", "*S-1-5-18:F")
	configureChildProcess(cmd)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("restrict ACL on %s: %w: %s", path, err, strings.TrimSpace(string(out)))
	}
	return nil
}

// allowPublicReadFileACL grants read-only access to BUILTIN\Users on a single non-secret file
// (install-url.txt) while keeping Administrators and SYSTEM as full-control owners.
func allowPublicReadFileACL(ctx context.Context, path string) error {
	cmd := exec.CommandContext(ctx, "icacls.exe", path, "/inheritance:r",
		"/grant:r", "*S-1-5-32-544:F", "*S-1-5-18:F", "*S-1-5-32-545:R")
	configureChildProcess(cmd)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("set public read ACL on %s: %w: %s", path, err, strings.TrimSpace(string(out)))
	}
	return nil
}

// grantTempCurrentUserPostgresAccess grants the current administrator's own SID temporary access to
// the PostgreSQL data and logs directories when PostgreSQL is started interactively outside the
// SYSTEM service (e.g. during `spartaskctl restore` or `native run`). PostgreSQL drops the
// Administrators group (USE_FOR_DENY_ONLY) when invoked by an admin account, so it relies on the
// user's own SID; the returned cleanup explicitly removes that SID recursively and restores strict
// Administrators + SYSTEM ACLs.
func grantTempCurrentUserPostgresAccess(ctx context.Context, dirs ...string) (func(), error) {
	u, err := user.Current()
	if err != nil {
		return func() {}, fmt.Errorf("resolve current user SID: %w", err)
	}
	// When running as LocalSystem (S-1-5-18), SYSTEM already owns full access.
	if strings.EqualFold(u.Uid, "S-1-5-18") {
		return func() {}, nil
	}
	userSID := "*" + u.Uid
	var granted []string
	for _, dir := range dirs {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return func() {}, err
		}
		cmd := exec.CommandContext(ctx, "icacls.exe", dir, "/grant", userSID+":(OI)(CI)F", "/T", "/C")
		configureChildProcess(cmd)
		if out, err := cmd.CombinedOutput(); err != nil {
			return func() {}, fmt.Errorf("grant temporary postgres ACL on %s: %w: %s", dir, err, strings.TrimSpace(string(out)))
		}
		granted = append(granted, dir)
	}
	return func() {
		cleanCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		for _, dir := range granted {
			rmCmd := exec.CommandContext(cleanCtx, "icacls.exe", dir, "/remove:g", userSID, "/T", "/C")
			configureChildProcess(rmCmd)
			if out, err := rmCmd.CombinedOutput(); err != nil {
				fmt.Fprintf(os.Stderr, "warning: remove temporary user ACL on %s: %v (%s)\n", dir, err, strings.TrimSpace(string(out)))
			}
			if err := restrictNativeDirACL(cleanCtx, dir); err != nil {
				fmt.Fprintf(os.Stderr, "warning: restore ACL on %s: %v\n", dir, err)
			}
		}
	}, nil
}
