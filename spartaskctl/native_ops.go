package main

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

func nativeStart(ctx context.Context, s stack) error {
	env, err := loadInstalledEnv(s)
	if err != nil {
		return err
	}
	if err := winServiceStart(ctx); err != nil {
		return err
	}
	return waitNativeHealth(ctx, nativeAPIPort(env), 3*time.Minute)
}

func nativeStop(ctx context.Context) error {
	return winServiceStop(ctx)
}

func nativeRestart(ctx context.Context, s stack) error {
	env, err := loadInstalledEnv(s)
	if err != nil {
		return err
	}
	if err := winServiceStop(ctx); err != nil {
		return err
	}
	if err := winServiceStart(ctx); err != nil {
		return err
	}
	return waitNativeHealth(ctx, nativeAPIPort(env), 3*time.Minute)
}

const (
	minNativePreflightRAMBytes  uint64 = 2 << 30 // 2 GiB hard minimum
	recNativePreflightRAMBytes  uint64 = 4 << 30 // 4 GiB recommended
	minNativePreflightDiskBytes uint64 = 2 << 30 // 2 GiB hard minimum
	recNativePreflightDiskBytes uint64 = 10 << 30
	maxClockSkewWarning                = 10 * time.Minute
)

func runNativePreflight(ctx context.Context, s stack, args []string) error {
	fs := flag.NewFlagSet("native preflight", flag.ContinueOnError)
	mode := fs.String("mode", nativeModeLocal, `deployment mode: "local" or "server"`)
	port := fs.Int("port", defaultNativeLocalAPIPort, "HTTP port for local mode")
	lan := fs.Bool("lan", false, "check Windows network profile for private LAN access")
	licenseServer := fs.String("license-server", defaultNativeLicenseServer, "license server URL to check reachability and clock skew (empty to skip)")
	customerDB := fs.Bool("customer-db", false, "also check the built-in customer database's port (127.0.0.1:54330)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	m := strings.ToLower(strings.TrimSpace(*mode))
	if m != nativeModeLocal && m != nativeModeServer {
		return fmt.Errorf(`-mode must be "local" or "server" (got %q)`, *mode)
	}
	if *port < 1 || *port > 65535 {
		return fmt.Errorf("-port must be between 1 and 65535 (got %d)", *port)
	}
	if ram, err := winSystemMemoryBytes(); err == nil && ram > 0 {
		if ram < minNativePreflightRAMBytes {
			return fmt.Errorf("insufficient RAM: %.1f GB detected (at least 2 GB required, 4 GB recommended)", float64(ram)/(1<<30))
		}
		if ram < recNativePreflightRAMBytes {
			fmt.Fprintf(os.Stderr, "warning: %.1f GB RAM detected (4 GB recommended for smooth operation)\n", float64(ram)/(1<<30))
		}
	}
	if freeDisk, err := winFreeDiskBytes(s.dir); err == nil && freeDisk > 0 {
		if freeDisk < minNativePreflightDiskBytes {
			return fmt.Errorf("insufficient free disk space in %s: %.1f GB available (at least 2 GB required)", s.dir, float64(freeDisk)/(1<<30))
		}
		if freeDisk < recNativePreflightDiskBytes {
			fmt.Fprintf(os.Stderr, "warning: %.1f GB free disk space in %s (10 GB recommended)\n", float64(freeDisk)/(1<<30), s.dir)
		}
	}
	if err := checkNativeBasePorts(m); err != nil {
		return err
	}
	if *customerDB {
		if err := checkNativeCustomerDBPort(); err != nil {
			return err
		}
	}
	if m == nativeModeLocal {
		if err := checkPortFree(fmt.Sprintf("127.0.0.1:%d", *port)); err != nil {
			return fmt.Errorf("port %d is already in use: %w", *port, err)
		}
		if *lan {
			winWarnIfPublicNetworkProfile(ctx)
		}
	}
	if srv := strings.TrimSpace(*licenseServer); srv != "" {
		if warn := checkLicenseServerAndClock(ctx, srv, time.Now().UTC()); warn != "" {
			fmt.Fprintf(os.Stderr, "warning: %s\n", warn)
		}
	}
	fmt.Println("Preflight checks passed.")
	return nil
}

// checkLicenseServerAndClock probes the license server with a short HEAD request to verify
// outbound HTTPS connectivity and compare the machine clock against the server's HTTP Date header.
// Returns a non-empty warning message (never blocks offline/air-gapped installations).
func checkLicenseServerAndClock(ctx context.Context, serverURL string, now time.Time) string {
	probeCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(probeCtx, http.MethodHead, strings.TrimRight(serverURL, "/")+"/health", nil)
	if err != nil {
		return fmt.Sprintf("invalid license server URL %q: %v", serverURL, err)
	}
	client := &http.Client{Timeout: 5 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Sprintf("could not reach license server %s (offline install still works with manual code): %v", serverURL, err)
	}
	defer resp.Body.Close()
	if dateHdr := strings.TrimSpace(resp.Header.Get("Date")); dateHdr != "" {
		if srvTime, parseErr := http.ParseTime(dateHdr); parseErr == nil {
			skew := now.Sub(srvTime)
			if skew < 0 {
				skew = -skew
			}
			if skew > maxClockSkewWarning {
				return fmt.Sprintf("system clock differs from %s by %s; enable automatic NTP time sync to avoid license errors", serverURL, skew.Round(time.Second))
			}
		}
	}
	return ""
}

func runNativeLAN(ctx context.Context, s stack, args []string) error {
	if len(args) != 1 {
		return errors.New("usage: spartaskctl [-dir DIR] native lan enable|disable|status")
	}
	env, err := loadInstalledEnv(s)
	if err != nil {
		return err
	}
	if nativeMode(env) != nativeModeLocal {
		return errors.New("native lan applies only to local (localhost) mode; server mode already serves via HTTPS on ports 80/443")
	}
	switch strings.ToLower(strings.TrimSpace(args[0])) {
	case "status":
		if !nativeLocalLAN(env) {
			fmt.Println("LAN access: disabled (127.0.0.1 only)")
			return nil
		}
		fmt.Println("LAN access: enabled (0.0.0.0, Private Windows Firewall profile, LocalSubnet)")
		for _, u := range nativeLANURLs(env) {
			fmt.Printf("  %s\n", u)
		}
		return nil
	case "enable":
		env.Set("SPARTASK_LOCAL_LAN", "true")
		if err := saveNativeEnv(ctx, s.path(".env"), env); err != nil {
			return err
		}
		if err := winFirewallAllowLocalLAN(ctx, nativeAPIPort(env)); err != nil {
			return err
		}
		winWarnIfPublicNetworkProfile(ctx)
		state, err := winServiceState(ctx)
		if err != nil {
			return fmt.Errorf("query service state after enabling LAN: %w", err)
		}
		if state == "RUNNING" {
			if err := nativeRestart(ctx, s); err != nil {
				return err
			}
		}
		fmt.Println("LAN access enabled (Private network profile, LocalSubnet only).")
		for _, u := range nativeLANURLs(env) {
			fmt.Printf("  Mobile / Office Wi-Fi: %s\n", u)
		}
		return nil
	case "disable":
		env.Set("SPARTASK_LOCAL_LAN", "false")
		if err := saveNativeEnv(ctx, s.path(".env"), env); err != nil {
			return err
		}
		if err := winFirewallRemoveLocalLAN(ctx); err != nil {
			return err
		}
		state, err := winServiceState(ctx)
		if err != nil {
			return fmt.Errorf("query service state after disabling LAN: %w", err)
		}
		if state == "RUNNING" {
			if err := nativeRestart(ctx, s); err != nil {
				return err
			}
		}
		fmt.Println("LAN access disabled (127.0.0.1 only).")
		return nil
	default:
		return errors.New("usage: spartaskctl [-dir DIR] native lan enable|disable|status")
	}
}

func nativeStatus(ctx context.Context, s stack) error {
	env, err := loadInstalledEnv(s)
	if err != nil {
		return err
	}
	p, err := resolveNativePaths(s, env)
	if err != nil {
		return err
	}
	state, stateErr := winServiceState(ctx)
	if stateErr != nil {
		state = "ERROR (" + stateErr.Error() + ")"
	} else if state == "" {
		state = "NOT_INSTALLED"
	}
	fmt.Printf("SparTask %s (%s mode, native Windows)\n", env.Get("SPARTASK_VERSION"), nativeMode(env))
	fmt.Printf("  Address:  %s\n", nativePublicURL(env))
	if nativeMode(env) == nativeModeLocal {
		if nativeLocalLAN(env) {
			lanURLs := nativeLANURLs(env)
			if len(lanURLs) > 0 {
				fmt.Printf("  LAN:      enabled (%s)\n", strings.Join(lanURLs, ", "))
			} else {
				fmt.Printf("  LAN:      enabled (no active private IPv4 address found)\n")
			}
		} else {
			fmt.Printf("  LAN:      disabled (127.0.0.1 only; enable with `spartaskctl native lan enable`)\n")
		}
	}
	fmt.Printf("  Service:  %s (%s)\n", nativeServiceName, state)
	fmt.Printf("  Data dir: %s\n", p.dataDir)

	client := &http.Client{Timeout: 3 * time.Second}
	healthURL := fmt.Sprintf("http://127.0.0.1:%d/health", nativeAPIPort(env))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, healthURL, nil)
	if err == nil {
		resp, doErr := client.Do(req)
		if doErr == nil {
			if closeErr := resp.Body.Close(); closeErr != nil {
				fmt.Fprintf(os.Stderr, "warning: close health response: %v\n", closeErr)
			}
			fmt.Printf("  API:      healthy (HTTP %d on 127.0.0.1:%d)\n", resp.StatusCode, nativeAPIPort(env))
		} else {
			fmt.Printf("  API:      unreachable (%v)\n", doErr)
		}
	}
	if isNativePostgresReady(ctx, p, platformPGSpec(p, env)) {
		fmt.Printf("  Database: ready (PostgreSQL on 127.0.0.1:%d)\n", nativePGPort(env))
	} else {
		fmt.Printf("  Database: not ready (127.0.0.1:%d)\n", nativePGPort(env))
	}
	switch {
	case !nativeCustomerDBEnabled(env):
		fmt.Printf("  Customer DB: disabled\n")
	case isNativePostgresReady(ctx, p, customerPGSpec(p, env)):
		fmt.Printf("  Customer DB: ready (PostgreSQL on 127.0.0.1:%d)\n", nativeCustomerPGPort(env))
	default:
		fmt.Printf("  Customer DB: not ready (127.0.0.1:%d)\n", nativeCustomerPGPort(env))
	}
	return nil
}

func nativeLogs(ctx context.Context, s stack, args []string) error {
	env, err := loadInstalledEnv(s)
	if err != nil {
		return err
	}
	p, err := resolveNativePaths(s, env)
	if err != nil {
		return err
	}
	service := "api"
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		service = args[0]
	}
	path := p.logPath(service)
	data, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("read %s: %w (available services: service, postgres, customer-postgres, nats, migrate, api, worker, scheduler, caddy)", path, err)
	}
	lines := strings.Split(strings.TrimRight(string(data), "\r\n"), "\n")
	if len(lines) > 200 {
		lines = lines[len(lines)-200:]
	}
	for _, line := range lines {
		fmt.Println(line)
	}
	return nil
}

func nativeBackup(ctx context.Context, s stack) (string, error) {
	env, err := loadInstalledEnv(s)
	if err != nil {
		return "", err
	}
	p, err := resolveNativePaths(s, env)
	if err != nil {
		return "", err
	}
	name := time.Now().UTC().Format(backupTimeFormat)
	dir := s.path("backups", name)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", fmt.Errorf("create backup directory: %w", err)
	}
	ok := false
	defer func() {
		if !ok {
			if rmErr := os.RemoveAll(dir); rmErr != nil {
				fmt.Fprintf(os.Stderr, "warning: remove partial backup %s: %v\n", dir, rmErr)
			}
		}
	}()
	var key []byte
	if value := env.Get("BACKUP_ENCRYPTION_KEY"); value != "" {
		key = []byte(value)
	} else {
		fmt.Println("WARNING: BACKUP_ENCRYPTION_KEY is empty, this backup is NOT encrypted.")
	}
	dbUser, dbName := envOr(env, "DB_USER", "spartask"), envOr(env, "DB_NAME", "spartask")
	if err := writeBackupFile(filepath.Join(dir, "spartask.dump"), key, func(w io.Writer) error {
		cmd := exec.CommandContext(ctx, p.pgBin("pg_dump"),
			"-h", "127.0.0.1",
			"-p", strconv.Itoa(nativePGPort(env)),
			"-U", dbUser,
			"-d", dbName,
			"-Fc",
		)
		cmd.Env = append(os.Environ(), "PGPASSWORD="+env.Get("DB_PASSWORD"))
		cmd.Stdout = w
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		configureChildProcess(cmd)
		if err := cmd.Run(); err != nil {
			return fmt.Errorf("pg_dump: %w: %s", err, strings.TrimSpace(stderr.String()))
		}
		return nil
	}); err != nil {
		return "", err
	}
	if err := writeBackupFile(filepath.Join(dir, "storage.tar.gz"), key, func(w io.Writer) error {
		return writeTar(w, p.storageDir(), []string{"."})
	}); err != nil {
		return "", err
	}
	configItems := []string{".env", "certs", ".secrets"}
	if err := writeBackupFile(filepath.Join(dir, "config.tar.gz"), key, func(w io.Writer) error {
		return writeTar(w, s.dir, configItems)
	}); err != nil {
		return "", err
	}
	if customerDBBackupEnabled(env) && nativeCustomerDBEnabled(env) {
		c := newCustomerDBBackup(env, nativeCustomerDBTool(p, env))
		if err := c.backup(ctx, dir, key); err != nil {
			return "", err
		}
	}
	ok = true
	keep, err := strconv.Atoi(envOr(env, "BACKUP_KEEP", "14"))
	if err != nil || keep < 1 {
		return dir, errors.New("BACKUP_KEEP must be a positive number")
	}
	if err := pruneBackups(s.path("backups"), keep); err != nil {
		return dir, err
	}
	return dir, nil
}

func nativeRestore(ctx context.Context, s stack, args []string) error {
	fs := flag.NewFlagSet("restore", flag.ContinueOnError)
	withConfig := fs.Bool("with-config", false, "also restore .env, certs/ and .secrets/")
	yes := fs.Bool("yes", false, "do not ask for confirmation")
	if err := fs.Parse(reorderFlags(args)); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return errors.New("usage: spartaskctl restore <backups/TIMESTAMP> [-with-config] [-yes]")
	}
	dir := fs.Arg(0)
	if !filepath.IsAbs(dir) {
		dir = s.path(dir)
	}
	if _, err := os.Stat(filepath.Join(dir, "spartask.dump")); err != nil && !backupIsEncrypted(dir) {
		return fmt.Errorf("%s is not a spartaskctl backup (spartask.dump missing)", dir)
	}
	if !*yes {
		pr := newPrompter(false)
		ok, err := pr.confirm(fmt.Sprintf("Replace all SparTask data in %s with backup %s?", s.dir, filepath.Base(dir)), false)
		if err != nil || !ok {
			if err != nil {
				return err
			}
			return errors.New("restore canceled")
		}
	}
	key, err := restoreKey(s, dir, !*yes)
	if err != nil {
		return err
	}
	// A backup with the built-in customer database restores only where it runs; checked before the
	// service stops (and again after -with-config brings back the backup's .env). Older backups and
	// installations without it skip this.
	withCustomerDB := backupHasCustomerDB(dir)
	if withCustomerDB && !*withConfig {
		current, err := loadInstalledEnv(s)
		if err != nil {
			return err
		}
		if !nativeCustomerDBEnabled(current) {
			return errCustomerDBDisabled
		}
	}

	fmt.Println("Stopping SparTask service...")
	if err := winServiceStop(ctx); err != nil {
		return err
	}
	if *withConfig {
		if err := untarBackup(dir, "config.tar.gz", key, s.dir); err != nil {
			return fmt.Errorf("restore config: %w", err)
		}
	}
	env, err := loadInstalledEnv(s)
	if err != nil {
		return err
	}
	if withCustomerDB && !nativeCustomerDBEnabled(env) {
		return errCustomerDBDisabled
	}
	p, err := resolveNativePaths(s, env)
	if err != nil {
		return err
	}
	servers := []nativePGSpec{platformPGSpec(p, env)}
	pgDirs := []string{p.pgDataDir(), p.logsDir()}
	if withCustomerDB {
		servers = append(servers, customerPGSpec(p, env))
		pgDirs = append(pgDirs, p.customerPGDataDir())
	}
	releasePGACL, err := grantTempCurrentUserPostgresAccess(ctx, pgDirs...)
	if err != nil {
		return err
	}
	defer releasePGACL()
	restoreErr := func() error {
		// Temporary PostgreSQL servers for the restore, stopped again before the service starts.
		for _, pg := range servers {
			if err := ensureNativePostgresCluster(ctx, p, pg); err != nil {
				return err
			}
			if err := startNativePostgres(ctx, p, pg); err != nil {
				return err
			}
			defer func() {
				stopCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
				defer cancel()
				if stopErr := stopNativePostgres(stopCtx, p, pg); stopErr != nil {
					fmt.Fprintf(os.Stderr, "warning: stop temporary %s after restore: %v\n", pg.label, stopErr)
				}
			}()
			if err := ensureNativePostgresDatabase(ctx, p, pg); err != nil {
				return err
			}
		}
		dbUser, dbName := envOr(env, "DB_USER", "spartask"), envOr(env, "DB_NAME", "spartask")
		dumpReader, err := openBackupFile(dir, "spartask.dump", key)
		if err != nil {
			return fmt.Errorf("open spartask.dump: %w", err)
		}
		defer dumpReader.Close()
		cmd := exec.CommandContext(ctx, p.pgBin("pg_restore"),
			"-h", "127.0.0.1",
			"-p", strconv.Itoa(nativePGPort(env)),
			"-U", dbUser,
			"-d", dbName,
			"--clean", "--if-exists", "--no-owner", "--no-privileges",
		)
		cmd.Env = append(os.Environ(), "PGPASSWORD="+env.Get("DB_PASSWORD"))
		cmd.Stdin = dumpReader
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		configureChildProcess(cmd)
		if err := cmd.Run(); err != nil {
			return fmt.Errorf("pg_restore: %w: %s", err, strings.TrimSpace(stderr.String()))
		}
		if err := os.RemoveAll(p.storageDir()); err != nil {
			return err
		}
		if err := os.MkdirAll(p.storageDir(), 0o755); err != nil {
			return err
		}
		if err := untarBackup(dir, "storage.tar.gz", key, p.storageDir()); err != nil {
			return err
		}
		if withCustomerDB {
			return newCustomerDBBackup(env, nativeCustomerDBTool(p, env)).restore(ctx, dir, key)
		}
		return nil
	}()
	if restoreErr != nil {
		return restoreErr
	}
	fmt.Println("Starting SparTask service...")
	if err := winServiceStart(ctx); err != nil {
		return err
	}
	return waitNativeHealth(ctx, nativeAPIPort(env), 3*time.Minute)
}

func nativeLicense(ctx context.Context, s stack, args []string) error {
	env, err := loadInstalledEnv(s)
	if err != nil {
		return err
	}
	p, err := resolveNativePaths(s, env)
	if err != nil {
		return err
	}
	appEnv := nativeAppEnvFor(p, env, nativeProcAdmin)
	switch {
	case len(args) == 1 && (args[0] == "show" || args[0] == "renew"):
		cmd := exec.CommandContext(ctx, p.appBin("spartask-admin"), "license", args[0])
		cmd.Dir = p.dataDir
		cmd.Env = appEnv
		cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
		configureChildProcess(cmd)
		return licenseAdmin(cmd.Run())
	case len(args) == 2 && args[0] == "install":
		data, err := readLicenseFile(args[1])
		if err != nil {
			return err
		}
		cmd := exec.CommandContext(ctx, p.appBin("spartask-admin"), "license", "install", "-f", "-")
		cmd.Dir = p.dataDir
		cmd.Env = appEnv
		cmd.Stdin = bytes.NewReader(data)
		cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
		configureChildProcess(cmd)
		return licenseAdmin(cmd.Run())
	default:
		return errors.New(licenseUsage)
	}
}

func nativeSystemProcesses(ctx context.Context, s stack, args []string) error {
	if len(args) != 1 || args[0] != "sync" {
		return errors.New(systemProcessesUsage)
	}
	env, err := loadInstalledEnv(s)
	if err != nil {
		return err
	}
	p, err := resolveNativePaths(s, env)
	if err != nil {
		return err
	}
	cmd := exec.CommandContext(ctx, p.appBin("spartask-admin"), "system-processes", "sync")
	cmd.Dir = p.dataDir
	cmd.Env = nativeAppEnvFor(p, env, nativeProcAdmin)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	configureChildProcess(cmd)
	return cmd.Run()
}
