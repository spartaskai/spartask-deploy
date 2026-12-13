package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	nativeLogMaxBytes  = 10 << 20 // 10 MiB per log file (mirrors compose.yml logging options)
	nativeLogMaxBackup = 5
)

// rotatingLogWriter writes child process output to a size-bounded log file and rotates older logs.
type rotatingLogWriter struct {
	mu         sync.Mutex
	path       string
	maxBytes   int64
	maxBackups int
	file       *os.File
	written    int64
}

func newRotatingLogWriter(path string, maxBytes int64, maxBackups int) (*rotatingLogWriter, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, fmt.Errorf("create log dir: %w", err)
	}
	w := &rotatingLogWriter{path: path, maxBytes: maxBytes, maxBackups: maxBackups}
	if err := w.openLocked(); err != nil {
		return nil, err
	}
	return w, nil
}

func (w *rotatingLogWriter) openLocked() error {
	f, err := os.OpenFile(w.path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o640)
	if err != nil {
		return err
	}
	info, err := f.Stat()
	if err != nil {
		closeErr := f.Close()
		return errors.Join(err, closeErr)
	}
	w.file = f
	w.written = info.Size()
	return nil
}

func (w *rotatingLogWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.file == nil {
		if err := w.openLocked(); err != nil {
			return 0, err
		}
	}
	if w.maxBytes > 0 && w.written+int64(len(p)) > w.maxBytes {
		if err := w.rotateLocked(); err != nil {
			return 0, err
		}
	}
	n, err := w.file.Write(p)
	w.written += int64(n)
	return n, err
}

func (w *rotatingLogWriter) rotateLocked() error {
	if w.file != nil {
		if err := w.file.Close(); err != nil {
			return err
		}
		w.file = nil
	}
	for i := w.maxBackups; i >= 1; i-- {
		src := w.path
		if i > 1 {
			src = fmt.Sprintf("%s.%d", w.path, i-1)
		}
		dst := fmt.Sprintf("%s.%d", w.path, i)
		if i == w.maxBackups {
			if err := os.Remove(dst); err != nil && !errors.Is(err, os.ErrNotExist) {
				return fmt.Errorf("remove rotated log %s: %w", dst, err)
			}
		}
		if _, err := os.Stat(src); err == nil {
			if err := os.Rename(src, dst); err != nil {
				return fmt.Errorf("rotate log %s -> %s: %w", src, dst, err)
			}
		}
	}
	return w.openLocked()
}

func (w *rotatingLogWriter) Close() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.file == nil {
		return nil
	}
	err := w.file.Close()
	w.file = nil
	return err
}

// supervisedProc defines a long-running child process managed by superviseNative.
type supervisedProc struct {
	name            string
	bin             string
	args            []string
	dir             string
	env             []string
	logPath         string
	stdinEOFStop    bool                        // close stdin pipe to trigger clean shutdown
	gracefulStop    func(context.Context) error // optional external graceful stop command
	shutdownTimeout time.Duration
}

// superviseNative starts PostgreSQL, NATS, runs schema migrations, then supervises API, Worker,
// Scheduler and (in server mode) Caddy until ctx is canceled. On cancellation it stops the
// processes in reverse dependency order and shuts PostgreSQL down cleanly.
func superviseNative(ctx context.Context, s stack) error {
	env, err := loadInstalledEnv(s)
	if err != nil {
		return err
	}
	p, err := resolveNativePaths(s, env)
	if err != nil {
		return err
	}
	for _, dir := range []string{p.logsDir(), p.natsDataDir(), p.storageDir(), p.downloadsDir()} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return fmt.Errorf("create runtime dir %s: %w", dir, err)
		}
	}
	svcLog, err := newRotatingLogWriter(p.logPath("service"), nativeLogMaxBytes, nativeLogMaxBackup)
	if err != nil {
		return err
	}
	defer func() {
		if closeErr := svcLog.Close(); closeErr != nil {
			fmt.Fprintf(os.Stderr, "warning: close service log: %v\n", closeErr)
		}
	}()
	logf := func(format string, args ...any) {
		line := fmt.Sprintf("%s [supervisor] "+format+"\n", append([]any{time.Now().Format(time.RFC3339)}, args...)...)
		if _, wErr := io.WriteString(svcLog, line); wErr != nil {
			fmt.Fprintf(os.Stderr, "service log write error: %v\n", wErr)
		}
	}

	// 1. Initialize PostgreSQL data cluster (under SYSTEM when running as Windows service, or
	//    with temporary current-user SID grant when running interactively), start PostgreSQL, and
	//    ensure the configured application database exists.
	pgDirs := []string{p.pgDataDir(), p.logsDir()}
	if nativeCustomerDBEnabled(env) {
		pgDirs = append(pgDirs, p.customerPGDataDir())
	}
	releasePGACL, err := grantTempCurrentUserPostgresAccess(ctx, pgDirs...)
	if err != nil {
		logf("PostgreSQL ACL setup failed: %v", err)
		return err
	}
	defer releasePGACL()

	servers := []nativePGSpec{platformPGSpec(p, env)}
	// The built-in customer database is a PostgreSQL server of its own (own data directory and
	// port), never a database on the platform's server.
	if nativeCustomerDBEnabled(env) {
		servers = append(servers, customerPGSpec(p, env))
	}
	for _, pg := range servers {
		logf("ensuring %s cluster is initialized", pg.label)
		if err := ensureNativePostgresCluster(ctx, p, pg); err != nil {
			logf("%s cluster init failed: %v", pg.label, err)
			return err
		}
		logf("starting %s on 127.0.0.1:%d", pg.label, pg.port)
		if err := startNativePostgres(ctx, p, pg); err != nil {
			logf("%s start failed: %v", pg.label, err)
			return err
		}
		defer func() {
			logf("stopping %s", pg.label)
			stopCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			if stopErr := stopNativePostgres(stopCtx, p, pg); stopErr != nil {
				logf("%s stop warning: %v", pg.label, stopErr)
			}
		}()
		if err := ensureNativePostgresDatabase(ctx, p, pg); err != nil {
			logf("%s database check/create failed: %v", pg.label, err)
			return err
		}
	}

	// 2. Start NATS. On Unix we can send `--signal quit=<pidfile>`; on Windows `--signal` expects
	//    a Windows service name rather than a PID file, so we stop NATS directly after api/worker/
	//    scheduler have already drained and closed their connections.
	childCtx, cancelChildren := context.WithCancel(ctx)
	defer cancelChildren()
	var wg sync.WaitGroup

	natsToken := strings.TrimSpace(env.Get("NATS_AUTH_TOKEN"))
	natsArgs := []string{"-a", "127.0.0.1", "-p", strconv.Itoa(nativeNATSPort(env)), "-js", "-sd", p.natsDataDir()}
	if natsToken != "" {
		natsArgs = append(natsArgs, "--auth", natsToken)
	}
	natsProc := supervisedProc{
		name:            "nats",
		bin:             p.natsBin(),
		args:            natsArgs,
		dir:             p.dataDir,
		logPath:         p.logPath("nats"),
		shutdownTimeout: 2 * time.Second,
	}
	if runtime.GOOS != "windows" {
		natsPidFile := filepath.Join(p.logsDir(), "nats.pid")
		natsProc.args = append(natsProc.args, "-P", natsPidFile)
		natsProc.shutdownTimeout = 10 * time.Second
		natsProc.gracefulStop = func(stopCtx context.Context) error {
			cmd := exec.CommandContext(stopCtx, p.natsBin(), "--signal", "quit="+natsPidFile)
			configureChildProcess(cmd)
			return cmd.Run()
		}
	}
	natsCtx, cancelNATS := context.WithCancel(context.Background())
	var natsWG sync.WaitGroup
	natsWG.Add(1)
	go func() {
		defer natsWG.Done()
		runSupervisedLoop(natsCtx, natsProc, logf)
	}()
	defer func() {
		logf("stopping NATS")
		cancelNATS()
		natsWG.Wait()
	}()
	if err := waitTCP(ctx, fmt.Sprintf("127.0.0.1:%d", nativeNATSPort(env)), 30*time.Second); err != nil {
		logf("NATS did not become ready: %v", err)
		return fmt.Errorf("wait for NATS: %w", err)
	}

	// 3. Run pending schema migrations before starting API / Worker / Scheduler.
	migrateEnv := nativeAppEnvFor(p, env, nativeProcMigrate)
	logf("running schema migrations")
	if err := runNativeMigrate(ctx, p, migrateEnv); err != nil {
		logf("migrations failed: %v", err)
		return err
	}

	// 4. Start API, Worker, Scheduler, and (in server mode) Caddy.
	procs := []supervisedProc{
		{name: "api", bin: p.appBin("api"), dir: p.dataDir, env: nativeAppEnvFor(p, env, nativeProcAPI), logPath: p.logPath("api"), stdinEOFStop: true, shutdownTimeout: 20 * time.Second},
		{name: "worker", bin: p.appBin("worker"), dir: p.dataDir, env: nativeAppEnvFor(p, env, nativeProcWorker), logPath: p.logPath("worker"), stdinEOFStop: true, shutdownTimeout: 20 * time.Second},
		{name: "scheduler", bin: p.appBin("scheduler"), dir: p.dataDir, env: nativeAppEnvFor(p, env, nativeProcScheduler), logPath: p.logPath("scheduler"), stdinEOFStop: true, shutdownTimeout: 15 * time.Second},
	}
	if nativeMode(env) == nativeModeServer {
		caddyfile, err := renderNativeCaddyfile(p, env)
		if err != nil {
			return err
		}
		if err := os.MkdirAll(filepath.Dir(p.caddyfilePath()), 0o755); err != nil {
			return err
		}
		if err := os.MkdirAll(p.caddyDataDir(), 0o755); err != nil {
			return err
		}
		if err := os.MkdirAll(p.caddyConfigDir(), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(p.caddyfilePath(), []byte(caddyfile), 0o644); err != nil {
			return fmt.Errorf("write Caddyfile: %w", err)
		}
		caddyEnv := append(os.Environ(),
			"XDG_DATA_HOME="+p.caddyDataDir(),
			"XDG_CONFIG_HOME="+p.caddyConfigDir(),
		)
		procs = append(procs, supervisedProc{
			name:            "caddy",
			bin:             p.caddyBin(),
			args:            []string{"run", "--config", p.caddyfilePath(), "--adapter", "caddyfile"},
			dir:             p.dataDir,
			env:             caddyEnv,
			logPath:         p.logPath("caddy"),
			shutdownTimeout: 10 * time.Second,
			gracefulStop: func(stopCtx context.Context) error {
				cmd := exec.CommandContext(stopCtx, p.caddyBin(), "stop")
				cmd.Env = caddyEnv
				configureChildProcess(cmd)
				return cmd.Run()
			},
		})
	}

	for _, proc := range procs {
		pr := proc
		wg.Add(1)
		go func() {
			defer wg.Done()
			runSupervisedLoop(childCtx, pr, logf)
		}()
	}

	logf("SparTask native stack is running (%s)", nativePublicURL(env))
	<-ctx.Done()
	logf("shutdown signal received; stopping services")
	cancelChildren()
	wg.Wait()
	return nil
}

func runSupervisedLoop(ctx context.Context, proc supervisedProc, logf func(string, ...any)) {
	w, err := newRotatingLogWriter(proc.logPath, nativeLogMaxBytes, nativeLogMaxBackup)
	if err != nil {
		logf("%s: cannot open log %s: %v", proc.name, proc.logPath, err)
		return
	}
	defer func() {
		if closeErr := w.Close(); closeErr != nil {
			logf("%s: close log warning: %v", proc.name, closeErr)
		}
	}()

	stopTimeout := proc.shutdownTimeout
	if stopTimeout <= 0 {
		stopTimeout = 10 * time.Second
	}

	backoff := time.Second
	for {
		if ctx.Err() != nil {
			return
		}
		started := time.Now()
		cmd := exec.Command(proc.bin, proc.args...)
		cmd.Dir = proc.dir
		if len(proc.env) > 0 {
			cmd.Env = proc.env
		}
		cmd.Stdout = w
		cmd.Stderr = w
		configureChildProcess(cmd)

		var stdinPipe io.WriteCloser
		if proc.stdinEOFStop {
			var pipeErr error
			stdinPipe, pipeErr = cmd.StdinPipe()
			if pipeErr != nil {
				logf("%s: stdin pipe error: %v", proc.name, pipeErr)
			}
		}

		if err := cmd.Start(); err != nil {
			if stdinPipe != nil {
				if closeErr := stdinPipe.Close(); closeErr != nil {
					logf("%s: close stdin pipe: %v", proc.name, closeErr)
				}
			}
			logf("%s: failed to start: %v", proc.name, err)
		} else {
			logf("%s: started (pid %d)", proc.name, cmd.Process.Pid)
			waitDone := make(chan error, 1)
			go func() { waitDone <- cmd.Wait() }()
			select {
			case err = <-waitDone:
				if stdinPipe != nil {
					if closeErr := stdinPipe.Close(); closeErr != nil && !errors.Is(closeErr, os.ErrClosed) {
						logf("%s: close stdin pipe: %v", proc.name, closeErr)
					}
				}
				if ctx.Err() != nil {
					return
				}
				logf("%s: exited unexpectedly (%v); restarting in %s", proc.name, err, backoff)
			case <-ctx.Done():
				stopChildGracefully(proc, cmd, stdinPipe, waitDone, stopTimeout, logf)
				logf("%s: stopped", proc.name)
				return
			}
		}
		if time.Since(started) > time.Minute {
			backoff = time.Second
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(backoff):
		}
		if backoff < 30*time.Second {
			backoff *= 2
		}
	}
}

func stopChildGracefully(proc supervisedProc, cmd *exec.Cmd, stdinPipe io.WriteCloser, waitDone <-chan error, timeout time.Duration, logf func(string, ...any)) {
	// 1. Trigger cooperative shutdown via stdin EOF or dedicated stop command.
	if stdinPipe != nil {
		if err := stdinPipe.Close(); err != nil && !errors.Is(err, os.ErrClosed) {
			logf("%s: close stdin pipe warning: %v", proc.name, err)
		}
	}
	if proc.gracefulStop != nil {
		stopCtx, cancel := context.WithTimeout(context.Background(), timeout)
		if err := proc.gracefulStop(stopCtx); err != nil {
			logf("%s: graceful stop command returned: %v", proc.name, err)
		}
		cancel()
	}
	if stdinPipe == nil && proc.gracefulStop == nil {
		if err := killChildProcess(cmd, waitDone, 5*time.Second); err != nil {
			logf("%s: stop warning: %v", proc.name, err)
		}
		return
	}
	// 2. Wait for clean exit up to timeout before falling back to hard kill.
	select {
	case <-waitDone:
		return
	case <-time.After(timeout):
		logf("%s: did not exit gracefully within %s; terminating", proc.name, timeout)
		if err := killChildProcess(cmd, waitDone, 5*time.Second); err != nil {
			logf("%s: kill warning: %v", proc.name, err)
		}
	}
}

func startNativePostgres(ctx context.Context, p nativePaths, pg nativePGSpec) error {
	if isNativePostgresReady(ctx, p, pg) {
		return nil
	}
	opts := fmt.Sprintf("-h 127.0.0.1 -p %d", pg.port)
	// Redirect pg_ctl stdout/stderr to a real file rather than CombinedOutput(): on Windows,
	// pg_ctl spawns postgres.exe which inherits pipe handles, causing os/exec.CombinedOutput
	// to block forever waiting for EOF after pg_ctl itself has exited.
	ctlLogPath := p.logPath(pg.ctlLog)
	ctlLog, err := os.OpenFile(ctlLogPath, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o640)
	if err != nil {
		return fmt.Errorf("open %s: %w", ctlLogPath, err)
	}
	cmd := exec.CommandContext(ctx, p.pgBin("pg_ctl"),
		"start",
		"-D", pg.dataDir,
		"-l", p.logPath(pg.logName),
		"-o", opts,
		"-w",
		"-t", "60",
	)
	cmd.Stdout = ctlLog
	cmd.Stderr = ctlLog
	configureChildProcess(cmd)
	runErr := cmd.Run()
	closeErr := ctlLog.Close()
	if runErr != nil {
		out, readErr := os.ReadFile(ctlLogPath)
		if readErr != nil {
			return fmt.Errorf("pg_ctl start (%s): %w", pg.label, errors.Join(runErr, closeErr))
		}
		return fmt.Errorf("pg_ctl start (%s): %w: %s", pg.label, errors.Join(runErr, closeErr), strings.TrimSpace(string(out)))
	}
	if closeErr != nil {
		return fmt.Errorf("close %s: %w", ctlLogPath, closeErr)
	}
	return waitNativePostgres(ctx, p, pg, 30*time.Second)
}

func stopNativePostgres(ctx context.Context, p nativePaths, pg nativePGSpec) error {
	cmd := exec.CommandContext(ctx, p.pgBin("pg_ctl"),
		"stop",
		"-D", pg.dataDir,
		"-m", "fast",
		"-w",
		"-t", "30",
	)
	configureChildProcess(cmd)
	out, err := cmd.CombinedOutput()
	if err != nil {
		// Check pg_ctl status to avoid relying on localized error strings.
		statusCmd := exec.CommandContext(ctx, p.pgBin("pg_ctl"), "status", "-D", pg.dataDir)
		configureChildProcess(statusCmd)
		if statusErr := statusCmd.Run(); statusErr != nil {
			// pg_ctl status exits 3 when no server is running.
			var exitErr *exec.ExitError
			if errors.As(statusErr, &exitErr) && exitErr.ExitCode() == 3 {
				return nil
			}
		}
		return fmt.Errorf("pg_ctl stop (%s): %w: %s", pg.label, err, strings.TrimSpace(string(out)))
	}
	return nil
}

// isNativePostgresReady probes PostgreSQL with an authenticated `SELECT 1` via psql rather than
// pg_isready: libpq's PQping drops the connection during scram-sha-256 negotiation without sending
// a password, which leaves spurious "FATAL: password authentication failed" lines in postgres.log.
func isNativePostgresReady(ctx context.Context, p nativePaths, pg nativePGSpec) bool {
	cmd := exec.CommandContext(ctx, p.pgBin("psql"),
		"-h", "127.0.0.1",
		"-p", strconv.Itoa(pg.port),
		"-U", pg.user,
		"-d", "postgres",
		"-tAc", "SELECT 1",
	)
	cmd.Env = append(os.Environ(),
		"PGPASSWORD="+pg.password,
		"PGCONNECT_TIMEOUT=3",
	)
	configureChildProcess(cmd)
	return cmd.Run() == nil
}

func waitNativePostgres(ctx context.Context, p nativePaths, pg nativePGSpec, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for {
		if isNativePostgresReady(ctx, p, pg) {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("%s on 127.0.0.1:%d did not become ready within %s", pg.label, pg.port, timeout)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Second):
		}
	}
}

func runNativeMigrate(ctx context.Context, p nativePaths, appEnv []string) error {
	w, err := newRotatingLogWriter(p.logPath("migrate"), nativeLogMaxBytes, nativeLogMaxBackup)
	if err != nil {
		return err
	}
	defer func() {
		if closeErr := w.Close(); closeErr != nil {
			fmt.Fprintf(os.Stderr, "warning: close migrate log: %v\n", closeErr)
		}
	}()
	cmd := exec.CommandContext(ctx, p.appBin("migrate"))
	cmd.Dir = p.dataDir
	cmd.Env = appEnv
	cmd.Stdout = w
	cmd.Stderr = w
	configureChildProcess(cmd)
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("migrate failed (see %s): %w", p.logPath("migrate"), err)
	}
	return nil
}

func waitTCP(ctx context.Context, addr string, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for {
		d := net.Dialer{Timeout: time.Second}
		conn, err := d.DialContext(ctx, "tcp", addr)
		if err == nil {
			if closeErr := conn.Close(); closeErr != nil {
				return closeErr
			}
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("%s not reachable after %s: %w", addr, timeout, err)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(500 * time.Millisecond):
		}
	}
}

func waitNativeHealth(ctx context.Context, apiPort int, timeout time.Duration) error {
	client := &http.Client{Timeout: 3 * time.Second}
	healthURL := fmt.Sprintf("http://127.0.0.1:%d/health", apiPort)
	deadline := time.Now().Add(timeout)
	var lastErr error
	for {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, healthURL, nil)
		if err != nil {
			return err
		}
		resp, err := client.Do(req)
		if err == nil {
			closeErr := resp.Body.Close()
			if resp.StatusCode == http.StatusOK && closeErr == nil {
				return nil
			}
			lastErr = fmt.Errorf("HTTP %d", resp.StatusCode)
			if closeErr != nil {
				lastErr = errors.Join(lastErr, closeErr)
			}
		} else {
			lastErr = err
		}
		// Fail fast if the Windows service exited (e.g. initdb or migrate failed) instead of
		// waiting out the full 3-minute health timeout.
		if runtime.GOOS == "windows" {
			if st, stErr := winServiceState(ctx); stErr == nil && (st == "" || st == "STOPPED") {
				return fmt.Errorf("SparTask Windows service stopped during startup (check logs\\service.log and logs\\migrate.log); last health error: %w", lastErr)
			}
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("API health check (%s) failed after %s: %w", healthURL, timeout, lastErr)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(2 * time.Second):
		}
	}
}

// checkPortFree verifies no process is already listening on tcp addr (e.g. ":80", "127.0.0.1:8080").
func checkPortFree(addr string) error {
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return fmt.Errorf("port %s is already in use: %w", addr, err)
	}
	return ln.Close()
}
