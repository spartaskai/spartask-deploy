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
	if isNativePostgresReady(ctx, p, env) {
		fmt.Printf("  Database: ready (PostgreSQL on 127.0.0.1:%d)\n", nativePGPort(env))
	} else {
		fmt.Printf("  Database: not ready (127.0.0.1:%d)\n", nativePGPort(env))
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
		return fmt.Errorf("read %s: %w (available services: service, postgres, nats, migrate, api, worker, scheduler, caddy)", path, err)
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
	p, err := resolveNativePaths(s, env)
	if err != nil {
		return err
	}
	releasePGACL, err := grantTempCurrentUserPostgresAccess(ctx, p.pgDataDir(), p.logsDir())
	if err != nil {
		return err
	}
	defer releasePGACL()
	if err := startNativePostgres(ctx, p, env); err != nil {
		return err
	}
	restoreErr := func() error {
		defer func() {
			stopCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			if stopErr := stopNativePostgres(stopCtx, p); stopErr != nil {
				fmt.Fprintf(os.Stderr, "warning: stop temporary PostgreSQL after restore: %v\n", stopErr)
			}
		}()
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
		return untarBackup(dir, "storage.tar.gz", key, p.storageDir())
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
	appEnv := nativeAppEnv(p, env)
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
	cmd.Env = nativeAppEnv(p, env)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	configureChildProcess(cmd)
	return cmd.Run()
}
