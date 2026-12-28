package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

const nativeUsage = `usage:
  spartaskctl [-dir DIR] native install [options]          install SparTask natively as a Windows service
  spartaskctl [-dir DIR] native upgrade [options]          backup, update binaries/config, migrate and start
  spartaskctl [-dir DIR] native uninstall [-purge]         stop and remove the Windows service, task and firewall rule
  spartaskctl [-dir DIR] native preflight [options]        check required ports before installing
  spartaskctl [-dir DIR] native start|stop|restart         control the SparTask Windows service
  spartaskctl [-dir DIR] native lan enable|disable|status  toggle or inspect private-LAN access in local mode
  spartaskctl [-dir DIR] native run                        run the supervisor in the foreground (diagnostics)
  spartaskctl [-dir DIR] native service                    Windows Service Control Manager entrypoint`

type nativeInstallOptions struct {
	mode          string // server, local or auto
	localLAN      bool
	webSetup      bool
	programDir    string
	version       string
	activation    string
	licenseServer string
	domain        string
	port          int
	tls           string // acme, files, internal (server mode)
	certFile      string
	keyFile       string
	companyID     string
	admin         adminAccount
	backupJob     bool
	assumeYes     bool
	// customerDB runs the built-in customer database (a second PostgreSQL server on
	// 127.0.0.1:54330) for the first company; off by default.
	customerDB bool
}

func runNative(ctx context.Context, s stack, args []string) error {
	if len(args) == 0 {
		return errors.New(nativeUsage)
	}
	switch args[0] {
	case "install":
		defer disableQuickEdit()()
		return withNativeInstallLog(ctx, s, "install", func() error {
			return runNativeInstall(ctx, s, args[1:])
		})
	case "upgrade":
		defer disableQuickEdit()()
		return withNativeInstallLog(ctx, s, "upgrade", func() error {
			return runNativeUpgrade(ctx, s, args[1:])
		})
	case "uninstall":
		return runNativeUninstall(ctx, s, args[1:])
	case "preflight":
		return runNativePreflight(ctx, s, args[1:])
	case "start":
		return nativeStart(ctx, s)
	case "stop":
		return nativeStop(ctx)
	case "restart":
		return nativeRestart(ctx, s)
	case "lan":
		return runNativeLAN(ctx, s, args[1:])
	case "run":
		return superviseNative(ctx, s)
	case "service":
		return runWindowsService(s)
	default:
		return errors.New(nativeUsage)
	}
}

func parseNativeInstallFlags(args []string) (nativeInstallOptions, error) {
	fs := flag.NewFlagSet("native install", flag.ContinueOnError)
	var o nativeInstallOptions
	fs.StringVar(&o.mode, "mode", nativeModeServer, `deployment mode: "server" (domain + HTTPS 80/443), "local" (localhost HTTP) or "auto" (detect from activation code)`)
	fs.BoolVar(&o.localLAN, "lan", false, "in local mode, bind 0.0.0.0 and allow Private Windows Firewall access for phones/PCs on the same Wi-Fi")
	fs.BoolVar(&o.webSetup, "web-setup", false, "skip activation/admin prompts and complete initial setup in the browser via a one-time setup token")
	fs.StringVar(&o.programDir, "program-dir", "", "directory holding SparTask binaries and deps (default: spartaskctl's directory)")
	fs.StringVar(&o.version, "version", "", "SparTask version installed (default: tool version)")
	fs.StringVar(&o.activation, "activation", "", "activation code from accounts.spartask.ai/onprem")
	fs.StringVar(&o.licenseServer, "license-server", defaultNativeLicenseServer, "license service address")
	fs.StringVar(&o.domain, "domain", "", "domain (server mode without -activation)")
	fs.IntVar(&o.port, "port", defaultNativeLocalAPIPort, "HTTP port for local mode (default: 8080)")
	fs.StringVar(&o.tls, "tls", tlsACME, `TLS mode for server mode: "acme", "files" or "internal"`)
	fs.StringVar(&o.certFile, "cert", "", "certificate file (PEM, full chain) when -tls files")
	fs.StringVar(&o.keyFile, "key", "", "private key file (PEM) when -tls files")
	fs.StringVar(&o.companyID, "company-id", "", "optional company address id (default: derived from company name)")
	fs.StringVar(&o.admin.email, "admin-email", "", "administrator e-mail address")
	fs.StringVar(&o.admin.name, "admin-name", "", "administrator full name")
	fs.BoolVar(&o.backupJob, "backup-job", true, "install the daily 03:30 Windows Task Scheduler backup job")
	fs.BoolVar(&o.assumeYes, "y", false, "non-interactive: use flags and SPARTASK_ADMIN_PASSWORD")
	fs.BoolVar(&o.customerDB, "customer-db", false, "also run the built-in customer database (PostgreSQL on 127.0.0.1:54330) and give the first company its database")
	if err := fs.Parse(args); err != nil {
		return o, err
	}
	o.mode = strings.ToLower(strings.TrimSpace(o.mode))
	if o.mode != nativeModeServer && o.mode != nativeModeLocal && o.mode != nativeModeAuto {
		return o, fmt.Errorf(`-mode must be "server", "local" or "auto" (got %q)`, o.mode)
	}
	if o.mode == nativeModeAuto && strings.TrimSpace(o.activation) == "" {
		return o, errors.New(`-mode auto requires -activation`)
	}
	if o.webSetup && strings.TrimSpace(o.activation) != "" {
		return o, errors.New(`-web-setup cannot be combined with -activation`)
	}
	if o.webSetup && o.mode == nativeModeAuto {
		return o, errors.New(`-web-setup requires -mode local or -mode server`)
	}
	if o.port < 1 || o.port > 65535 {
		return o, fmt.Errorf("-port must be between 1 and 65535 (got %d)", o.port)
	}
	if o.version == "" {
		o.version = strings.TrimPrefix(defaultVersion, "v")
	}
	if o.version == "" {
		o.version = strings.TrimPrefix(toolVersion, "v")
	}
	if o.version == "" || o.version == "dev" {
		o.version = "1.0.0"
	}
	return o, nil
}

// lockNativeLogDirs applies production ACLs to the data root and logs folder before writing
// install.log. Tests override this hook so non-admin Windows test runs do not lock t.TempDir().
var lockNativeLogDirs = func(ctx context.Context, rootDir, logsDir string) {
	if err := restrictNativeRootACL(ctx, rootDir); err != nil {
		fmt.Fprintf(os.Stderr, "warning: restrict root ACL before logging: %v\n", err)
	}
	if err := restrictNativeDirACL(ctx, logsDir); err != nil {
		fmt.Fprintf(os.Stderr, "warning: restrict logs ACL before logging: %v\n", err)
	}
}

// withNativeInstallLog tees stdout, stderr and the final error of native install/upgrade into
// <dataDir>\logs\install.log so GUI installers (Inno Setup) and operators can inspect the exact
// cause of any failure even when spartaskctl runs without a visible console window.
func withNativeInstallLog(ctx context.Context, s stack, action string, fn func() error) error {
	if err := os.MkdirAll(s.dir, 0o755); err != nil {
		fmt.Fprintf(os.Stderr, "warning: create data dir for install log %s: %v\n", s.dir, err)
		return fn()
	}
	logsDir := filepath.Join(s.dir, "logs")
	if err := os.MkdirAll(logsDir, 0o700); err != nil {
		fmt.Fprintf(os.Stderr, "warning: create logs dir for install log %s: %v\n", logsDir, err)
		return fn()
	}
	lockNativeLogDirs(ctx, s.dir, logsDir)
	logPath := filepath.Join(logsDir, "install.log")
	logFile, err := os.OpenFile(logPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o640)
	if err != nil {
		fmt.Fprintf(os.Stderr, "warning: open install log %s: %v\n", logPath, err)
		return fn()
	}
	defer func() {
		if closeErr := logFile.Close(); closeErr != nil {
			fmt.Fprintf(os.Stderr, "warning: close %s: %v\n", logPath, closeErr)
		}
	}()

	var logMu sync.Mutex
	writeLog := func(b []byte) {
		logMu.Lock()
		defer logMu.Unlock()
		if _, wErr := logFile.Write(b); wErr != nil {
			// Best effort: console still receives output.
			return
		}
	}
	writeLog([]byte(fmt.Sprintf("\n=== %s spartaskctl native %s ===\n", time.Now().Format(time.RFC3339), action)))

	origOut, origErr := os.Stdout, os.Stderr
	outR, outW, outPipeErr := os.Pipe()
	errR, errW, errPipeErr := os.Pipe()
	if outPipeErr != nil || errPipeErr != nil {
		for _, f := range []*os.File{outR, outW, errR, errW} {
			if f != nil {
				if closeErr := f.Close(); closeErr != nil {
					fmt.Fprintf(origErr, "warning: close pipe: %v\n", closeErr)
				}
			}
		}
		runErr := fn()
		if runErr != nil {
			writeInstallErrorSummary(writeLog, runErr)
		}
		return runErr
	}

	os.Stdout, os.Stderr = outW, errW
	var wg sync.WaitGroup
	pump := func(r *os.File, orig *os.File) {
		defer wg.Done()
		buf := make([]byte, 4096)
		for {
			n, rErr := r.Read(buf)
			if n > 0 {
				chunk := buf[:n]
				writeLog(chunk)
				if orig != nil {
					if _, wErr := orig.Write(chunk); wErr != nil {
						// Hidden GUI runs (SW_HIDE) have no console handle; stop retrying the console,
						// install.log already received chunk.
						orig = nil
					}
				}
			}
			if rErr != nil {
				return
			}
		}
	}
	wg.Add(2)
	go pump(outR, origOut)
	go pump(errR, origErr)

	runErr := fn()

	os.Stdout, os.Stderr = origOut, origErr
	for _, f := range []*os.File{outW, errW} {
		if closeErr := f.Close(); closeErr != nil {
			fmt.Fprintf(origErr, "warning: close pipe writer: %v\n", closeErr)
		}
	}
	wg.Wait()
	for _, f := range []*os.File{outR, errR} {
		if closeErr := f.Close(); closeErr != nil {
			fmt.Fprintf(origErr, "warning: close pipe reader: %v\n", closeErr)
		}
	}

	if runErr != nil {
		writeInstallErrorSummary(writeLog, runErr)
	} else {
		writeLog([]byte(fmt.Sprintf("=== %s native %s completed ===\n", time.Now().Format(time.RFC3339), action)))
	}
	return runErr
}

func writeInstallErrorSummary(writeLog func([]byte), err error) {
	msg := strings.TrimSpace(err.Error())
	if msg == "" {
		return
	}
	firstLine, rest, hasMore := strings.Cut(msg, "\n")
	if hasMore && strings.TrimSpace(rest) != "" {
		writeLog([]byte(msg + "\n"))
	}
	// Final single-line ERROR: entry is read by SparTask.iss for the user-facing error dialog.
	writeLog([]byte("ERROR: " + strings.TrimSpace(firstLine) + "\n"))
}

func saveNativeEnv(ctx context.Context, path string, env *envFile) error {
	if err := env.Save(path); err != nil {
		return err
	}
	if err := restrictNativeSecretACL(ctx, path); err != nil {
		return fmt.Errorf("restrict permissions on %s: %w", path, err)
	}
	return nil
}

func saveNativeState(ctx context.Context, s stack, state *installState) error {
	if err := state.save(s); err != nil {
		return err
	}
	if err := restrictNativeSecretACL(ctx, s.path(installStateFile)); err != nil {
		return fmt.Errorf("restrict permissions on %s: %w", installStateFile, err)
	}
	return nil
}

// restrictNativeSensitiveDirs locks down the root ProgramData\SparTask folder (resetting
// ownership to Administrators and blocking Users write/read inheritance, with non-inheriting
// traverse only so install-url.txt can be read) and locks down all sensitive subdirectories.
func restrictNativeSensitiveDirs(ctx context.Context, dataDir string) error {
	if err := restrictNativeRootACL(ctx, dataDir); err != nil {
		return err
	}
	for _, sub := range []string{"data", "certs", ".secrets", "backups", "logs"} {
		dir := filepath.Join(dataDir, sub)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return fmt.Errorf("create %s: %w", dir, err)
		}
		if err := restrictNativeDirACL(ctx, dir); err != nil {
			return err
		}
	}
	return nil
}

func runNativeInstall(ctx context.Context, s stack, args []string) error {
	o, err := parseNativeInstallFlags(args)
	if err != nil {
		return err
	}
	if o.programDir == "" {
		exe, err := os.Executable()
		if err != nil {
			return fmt.Errorf("locate spartaskctl: %w", err)
		}
		o.programDir = filepath.Dir(exe)
	}
	o.programDir, err = filepath.Abs(o.programDir)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(s.dir, 0o755); err != nil {
		return fmt.Errorf("create data directory %s: %w", s.dir, err)
	}
	if err := restrictNativeSensitiveDirs(ctx, s.dir); err != nil {
		return err
	}
	p := nativePaths{programDir: o.programDir, dataDir: s.dir}
	if err := verifyNativeBundle(p, o.mode); err != nil {
		return err
	}

	// Continue unfinished installation or refuse already installed directory.
	if _, err := os.Stat(s.path(".env")); err == nil {
		if _, stErr := os.Stat(s.path(installStateFile)); errors.Is(stErr, os.ErrNotExist) {
			return errors.New(".env already exists: SparTask is already installed here (use `spartaskctl native upgrade` to upgrade)")
		}
		return continueNativeInstall(ctx, s, p, o)
	}

	// Prompt / validate inputs.
	pr := newPrompter(o.assumeYes)
	if err := validateOrAskNativeOptions(pr, &o); err != nil {
		return err
	}

	// Verify base internal ports (and 80/443 in server mode; local port is checked after activation
	// too in case the registered localhost URL specifies a different port).
	if err := checkNativeBasePorts(o.mode); err != nil {
		return err
	}
	if o.customerDB {
		if err := checkNativeCustomerDBPort(); err != nil {
			return err
		}
	}
	if o.mode == nativeModeLocal && o.activation == "" {
		if err := checkPortFree(fmt.Sprintf("127.0.0.1:%d", o.port)); err != nil {
			return fmt.Errorf("selected SparTask port %d is in use (choose another port): %w", o.port, err)
		}
	}

	// Build .env from template with generated secrets.
	env, err := buildNativeEnv(p, o)
	if err != nil {
		return err
	}
	for _, dir := range []string{p.logsDir(), p.certsDir(), p.storageDir(), p.downloadsDir(), p.natsDataDir(), filepath.Join(s.dir, "backups")} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return fmt.Errorf("create %s: %w", dir, err)
		}
	}
	if o.mode == nativeModeServer && o.tls == tlsFiles {
		if err := copyNativeCertificates(s, o.certFile, o.keyFile); err != nil {
			return err
		}
	}

	state := newInstallState(installOptions{
		activation:    o.activation,
		licenseServer: o.licenseServer,
		companyID:     o.companyID,
		admin:         o.admin,
		backupCron:    o.backupJob,
		customerDB:    o.customerDB,
	})
	if err := saveNativeState(ctx, s, state); err != nil {
		return err
	}
	if err := saveNativeEnv(ctx, s.path(".env"), env); err != nil {
		return err
	}
	fmt.Printf("Configuration written to %s\n", s.path(".env"))

	return completeNativeInstall(ctx, s, p, pr, env, state, o.admin.password)
}

func continueNativeInstall(ctx context.Context, s stack, p nativePaths, o nativeInstallOptions) error {
	state, err := readInstallState(s)
	if err != nil {
		return err
	}
	env, err := loadInstalledEnv(s)
	if err != nil {
		return err
	}
	if state.Activation != nil && o.activation != "" {
		state.Activation.Code = o.activation
	}
	if o.certFile != "" && o.keyFile != "" {
		if err := copyNativeCertificates(s, o.certFile, o.keyFile); err != nil {
			return err
		}
	}
	pr := newPrompter(o.assumeYes)
	changed, err := state.correctCompany(pr, env, o.companyID, o.admin)
	if err != nil {
		return err
	}
	if changed {
		// .env first: the state decides whether .env still has to change.
		if err := saveNativeEnv(ctx, s.path(".env"), env); err != nil {
			return err
		}
		if err := saveNativeState(ctx, s, state); err != nil {
			return err
		}
		// A service started by the stopped run still has the old settings; it is started below.
		if err := winServiceStop(ctx); err != nil {
			return err
		}
	}
	password := os.Getenv(adminPasswordVariable)
	return completeNativeInstall(ctx, s, p, pr, env, state, password)
}

func completeNativeInstall(ctx context.Context, s stack, p nativePaths, pr *prompter, env *envFile, state *installState, password string) error {
	again := func(err error) error {
		return fmt.Errorf("%w\nConfiguration is saved in %s. After fixing the cause, run the installer again to continue", err, s.dir)
	}
	// 1. Exchange activation code (if any) using local spartask-admin.exe.
	if state.Activation != nil {
		company, err := nativeActivate(ctx, p, env, *state.Activation)
		if err != nil {
			return again(err)
		}
		if err := saveNativeEnv(ctx, s.path(".env"), env); err != nil {
			return err
		}
		state.Activation, state.Company = nil, company
		if err := saveNativeState(ctx, s, state); err != nil {
			return err
		}
	}

	svcState, svcStateErr := winServiceState(ctx)
	if svcStateErr != nil {
		fmt.Fprintf(os.Stderr, "warning: check existing Windows service state: %v\n", svcStateErr)
	}
	serviceAlreadyRunning := svcState == "RUNNING"

	// Verify the final HTTP/HTTPS ports now that activation may have resolved mode or port.
	// Skip when retrying after our own SparTask service already started and holds the port.
	if !serviceAlreadyRunning {
		switch nativeMode(env) {
		case nativeModeLocal:
			apiPort := nativeAPIPort(env)
			if err := checkPortFree(fmt.Sprintf("127.0.0.1:%d", apiPort)); err != nil {
				return again(fmt.Errorf("registered SparTask port %d is already in use: %w", apiPort, err))
			}
		case nativeModeServer:
			if err := verifyNativeBundle(p, nativeModeServer); err != nil {
				return again(err)
			}
			for _, port := range []int{80, 443} {
				if err := checkPortFree(fmt.Sprintf(":%d", port)); err != nil {
					return again(fmt.Errorf("port %d is already in use (stop IIS or another web server first): %w", port, err))
				}
			}
		}
	}

	// Verify server-mode certificates after activation resolved the domain.
	if nativeMode(env) == nativeModeServer && tlsMode(env) == tlsFiles {
		if err := checkCertificate(s, servedNames(env), time.Now()); err != nil {
			return again(err)
		}
	}

	// 2. Register and start the Windows Service. The service runs as LocalSystem and initializes
	//    PostgreSQL (initdb + CREATE DATABASE), starts NATS, applies migrations, and launches
	//    API/Worker/Scheduler (+ Caddy in server mode).
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if !serviceAlreadyRunning {
		fmt.Println("Installing and starting the SparTask Windows service (initializing PostgreSQL)...")
		if err := winServiceInstall(ctx, exe, s.dir); err != nil {
			return again(err)
		}
		if err := winServiceStart(ctx); err != nil {
			return again(err)
		}
	} else {
		fmt.Println("SparTask Windows service is already running; resuming installation...")
	}
	fmt.Println("Waiting for SparTask API to become healthy...")
	if err := waitNativeHealth(ctx, nativeAPIPort(env), 3*time.Minute); err != nil {
		return again(fmt.Errorf("%w (inspect logs in %s)", err, p.logsDir()))
	}

	// 4. Install license and create initial company & administrator.
	if state.Company != nil {
		if err := completeNativeCompany(ctx, s, p, pr, env, state, password); err != nil {
			return again(err)
		}
	}

	// 5. Open Windows Firewall for 80/443 in server mode, or Private LAN port in local-LAN mode, and schedule daily backups.
	if nativeMode(env) == nativeModeServer {
		if err := winFirewallAllowWeb(ctx); err != nil {
			fmt.Fprintf(os.Stderr, "warning: could not add Windows Firewall rule for ports 80/443: %v\n", err)
		}
	} else if nativeLocalLAN(env) {
		if err := winFirewallAllowLocalLAN(ctx, nativeAPIPort(env)); err != nil {
			fmt.Fprintf(os.Stderr, "warning: could not add Private LAN Windows Firewall rule for port %d: %v\n", nativeAPIPort(env), err)
		}
		winWarnIfPublicNetworkProfile(ctx)
	}
	if state.BackupJob {
		if err := winBackupTaskInstall(ctx, exe, s.dir); err != nil {
			fmt.Fprintf(os.Stderr, "warning: could not create daily backup scheduled task: %v\n", err)
		}
	}

	if err := removeInstallState(s); err != nil {
		return err
	}
	publicURL := nativePublicURL(env)
	setupToken := strings.TrimSpace(env.Get("SPARTASK_SETUP_TOKEN"))
	openURL := publicURL
	if setupToken != "" && state.Company == nil {
		openURL = publicURL + "/setup?token=" + setupToken
	}
	urlMarkerPath := s.path(nativeInstallURLMarker)
	if err := os.WriteFile(urlMarkerPath, []byte(openURL+"\n"), 0o644); err != nil {
		fmt.Fprintf(os.Stderr, "warning: could not write %s: %v\n", nativeInstallURLMarker, err)
	} else if setupToken != "" && state.Company == nil {
		if err := restrictNativeSecretACL(ctx, urlMarkerPath); err != nil {
			fmt.Fprintf(os.Stderr, "warning: could not restrict permission on %s: %v\n", nativeInstallURLMarker, err)
		}
	} else if err := allowPublicReadFileACL(ctx, urlMarkerPath); err != nil {
		fmt.Fprintf(os.Stderr, "warning: could not set read permission on %s: %v\n", nativeInstallURLMarker, err)
	}

	fmt.Printf("\nSparTask %s is running at %s\n", env.Get("SPARTASK_VERSION"), publicURL)
	if setupToken != "" && state.Company == nil {
		fmt.Printf("Complete initial setup in your browser:\n  %s\n", openURL)
	}
	for _, lanURL := range nativeLANURLs(env) {
		fmt.Printf("LAN (Mobile / Office Wi-Fi): %s\n", lanURL)
	}
	if state.Company != nil {
		fmt.Printf("Company: %s | Administrator: %s\n", state.Company.Name, state.Company.AdminEmail)
	}
	fmt.Printf("Data directory: %s\n", s.dir)
	return nil
}

func runNativeUpgrade(ctx context.Context, s stack, args []string) error {
	fs := flag.NewFlagSet("native upgrade", flag.ContinueOnError)
	programDir := fs.String("program-dir", "", "directory holding updated SparTask binaries")
	rollbackBin := fs.String("rollback-bin", "", "optional backup directory of previous bin/ to restore on failure")
	version := fs.String("version", "", "new SparTask version")
	noBackup := fs.Bool("no-backup", false, "skip pre-upgrade backup")
	if err := fs.Parse(args); err != nil {
		return err
	}
	envPath := s.path(".env")
	prevEnvBytes, err := os.ReadFile(envPath)
	if err != nil {
		return fmt.Errorf("read %s: %w", envPath, err)
	}
	env := parseEnv(prevEnvBytes)
	prevVersion := env.Get("SPARTASK_VERSION")

	if *programDir == "" {
		exe, err := os.Executable()
		if err != nil {
			return err
		}
		*programDir = filepath.Dir(exe)
	}
	*programDir, err = filepath.Abs(*programDir)
	if err != nil {
		return err
	}
	p := nativePaths{programDir: *programDir, dataDir: s.dir}
	if err := verifyNativeBundle(p, nativeMode(env)); err != nil {
		return err
	}

	backupHint := "Use your pre-upgrade backup in " + filepath.Join(s.dir, "backups") + " if database migrations already ran."
	if !*noBackup {
		fmt.Println("Creating pre-upgrade encrypted backup...")
		dir, err := nativeBackup(ctx, s)
		if err != nil {
			return fmt.Errorf("pre-upgrade backup failed (pass -no-backup to skip): %w", err)
		}
		fmt.Println("Backup saved to", dir)
		backupHint = "If database migrations already ran, restore with: spartaskctl -dir " + s.dir + " restore " + dir
	}

	fmt.Println("Stopping SparTask service...")
	if err := winServiceStop(ctx); err != nil {
		return err
	}

	// Ensure sensitive data directory ACLs remain locked down across upgrades.
	if err := restrictNativeSensitiveDirs(ctx, s.dir); err != nil {
		return err
	}

	// Sync any newly added template settings without clobbering existing values.
	if tmpl, err := readEnvFile(p.templateEnv()); err == nil {
		if rules, err := readRules(p.templateEnv()); err == nil {
			if _, err := syncEnv(".env", env, rules, tmpl, false); err != nil {
				return fmt.Errorf("sync .env with template: %w", err)
			}
		}
	}
	env.Set("SPARTASK_PROGRAM_DIR", *programDir)
	if v := strings.TrimPrefix(strings.TrimSpace(*version), "v"); v != "" {
		env.Set("SPARTASK_VERSION", v)
	}
	if err := saveNativeEnv(ctx, envPath, env); err != nil {
		return err
	}

	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if err := winServiceInstall(ctx, exe, s.dir); err != nil {
		return err
	}

	rollback := func(cause error) error {
		fmt.Fprintf(os.Stderr, "Upgrade failed (%v); rolling back to %s...\n", cause, prevVersion)
		if stopErr := winServiceStop(ctx); stopErr != nil {
			fmt.Fprintf(os.Stderr, "warning: stop service during rollback: %v\n", stopErr)
		}
		if writeErr := writeSecretFile(envPath, prevEnvBytes); writeErr != nil {
			return errors.Join(cause, fmt.Errorf("restore previous .env: %w", writeErr))
		}
		if aclErr := restrictNativeSecretACL(ctx, envPath); aclErr != nil {
			fmt.Fprintf(os.Stderr, "warning: restore .env ACL: %v\n", aclErr)
		}
		if *rollbackBin != "" {
			if copyErr := copyDirFiles(*rollbackBin, filepath.Join(*programDir, "bin")); copyErr != nil {
				return errors.Join(cause, fmt.Errorf("restore previous binaries from %s: %w", *rollbackBin, copyErr))
			}
		}
		if startErr := winServiceStart(ctx); startErr != nil {
			return errors.Join(cause, fmt.Errorf("restart previous release %s failed (%w). %s", prevVersion, startErr, backupHint))
		}
		return fmt.Errorf("upgrade failed and was rolled back to %s: %w. %s", prevVersion, cause, backupHint)
	}

	fmt.Println("Starting upgraded SparTask service (migrations run automatically)...")
	if err := winServiceStart(ctx); err != nil {
		return rollback(err)
	}
	if err := waitNativeHealth(ctx, nativeAPIPort(env), 3*time.Minute); err != nil {
		return rollback(fmt.Errorf("upgraded SparTask did not become healthy: %w (check %s)", err, p.logsDir()))
	}
	if *rollbackBin != "" {
		if rmErr := os.RemoveAll(*rollbackBin); rmErr != nil {
			fmt.Fprintf(os.Stderr, "warning: remove rollback directory %s: %v\n", *rollbackBin, rmErr)
		}
	}
	fmt.Printf("SparTask %s -> %s upgrade completed successfully (%s)\n", prevVersion, env.Get("SPARTASK_VERSION"), nativePublicURL(env))
	return nil
}

func copyDirFiles(srcDir, dstDir string) error {
	entries, err := os.ReadDir(srcDir)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dstDir, 0o755); err != nil {
		return err
	}
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		if err := copySingleFile(filepath.Join(srcDir, entry.Name()), filepath.Join(dstDir, entry.Name())); err != nil {
			return err
		}
	}
	return nil
}

func copySingleFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		closeErr := out.Close()
		return errors.Join(err, closeErr)
	}
	return out.Close()
}

func runNativeUninstall(ctx context.Context, s stack, args []string) error {
	fs := flag.NewFlagSet("native uninstall", flag.ContinueOnError)
	purge := fs.Bool("purge", false, "also delete all SparTask data, database, configuration and backups")
	if err := fs.Parse(args); err != nil {
		return err
	}
	fmt.Println("Stopping and removing SparTask Windows service...")
	if err := winServiceDelete(ctx); err != nil {
		return err
	}
	if err := winBackupTaskRemove(ctx); err != nil {
		fmt.Fprintf(os.Stderr, "warning: remove daily backup task: %v\n", err)
	}
	if err := winFirewallRemoveWeb(ctx); err != nil {
		fmt.Fprintf(os.Stderr, "warning: remove firewall rule: %v\n", err)
	}
	if err := winFirewallRemoveLocalLAN(ctx); err != nil {
		fmt.Fprintf(os.Stderr, "warning: remove local LAN firewall rule: %v\n", err)
	}
	if *purge {
		fmt.Printf("Removing data directory %s ...\n", s.dir)
		if err := os.RemoveAll(s.dir); err != nil {
			return fmt.Errorf("remove %s: %w", s.dir, err)
		}
	} else {
		fmt.Printf("SparTask service removed. Your data and backups remain in %s\n", s.dir)
	}
	return nil
}

func verifyNativeBundle(p nativePaths, mode string) error {
	required := []string{
		p.appBin("api"),
		p.appBin("worker"),
		p.appBin("scheduler"),
		p.appBin("migrate"),
		p.appBin("spartask-admin"),
		p.pgBin("initdb"),
		p.pgBin("pg_ctl"),
		p.pgBin("pg_isready"),
		p.pgBin("pg_dump"),
		p.pgBin("pg_restore"),
		p.pgBin("psql"),
		p.natsBin(),
		p.templateEnv(),
	}
	if mode == nativeModeServer {
		required = append(required, p.caddyBin())
	}
	var missing []string
	for _, path := range required {
		if !fileExists(path) {
			missing = append(missing, path)
		}
	}
	if len(missing) > 0 {
		return fmt.Errorf("incomplete SparTask Windows installation bundle; missing files:\n  - %s", strings.Join(missing, "\n  - "))
	}
	return nil
}

func validateOrAskNativeOptions(pr *prompter, o *nativeInstallOptions) error {
	var err error
	if o.webSetup {
		o.licenseServer, err = licenseServerURL(o.licenseServer)
		if err != nil {
			return err
		}
		if o.mode == nativeModeServer {
			if o.domain, err = pr.ask("Domain (e.g. spartask.company.com)", o.domain, true); err != nil {
				return err
			}
			o.domain = strings.ToLower(strings.TrimSpace(o.domain))
			if !domainPattern.MatchString(o.domain) {
				return fmt.Errorf("invalid domain %q (no scheme, no port)", o.domain)
			}
		}
	} else if o.activation != "" {
		o.licenseServer, err = licenseServerURL(o.licenseServer)
		if err != nil {
			return err
		}
		if err := checkCompanyID(o.companyID); err != nil {
			return err
		}
		if err := askAdministrator(pr, "Administrator e-mail", &o.admin); err != nil {
			return err
		}
	} else if o.mode == nativeModeServer {
		if o.domain, err = pr.ask("Domain (e.g. spartask.company.com)", o.domain, true); err != nil {
			return err
		}
		o.domain = strings.ToLower(strings.TrimSpace(o.domain))
		if !domainPattern.MatchString(o.domain) {
			return fmt.Errorf("invalid domain %q (no scheme, no port)", o.domain)
		}
	}
	if o.mode == nativeModeServer {
		switch o.tls {
		case tlsACME:
			if o.admin.email == "" {
				if o.admin.email, err = pr.ask("Let's Encrypt contact e-mail", "", true); err != nil {
					return err
				}
			}
		case tlsFiles:
			if o.certFile == "" || o.keyFile == "" {
				return errors.New(`-tls files requires -cert <pem> and -key <pem>`)
			}
		case tlsInternal:
		default:
			return fmt.Errorf(`-tls must be "acme", "files" or "internal" (got %q)`, o.tls)
		}
	}
	return nil
}

func checkNativeBasePorts(mode string) error {
	if err := checkPortFree(fmt.Sprintf("127.0.0.1:%d", defaultNativePGPort)); err != nil {
		return fmt.Errorf("internal PostgreSQL port conflict: %w", err)
	}
	if err := checkPortFree(fmt.Sprintf("127.0.0.1:%d", defaultNativeNATSPort)); err != nil {
		return fmt.Errorf("internal NATS port conflict: %w", err)
	}
	if mode == nativeModeServer {
		for _, port := range []int{80, 443} {
			if err := checkPortFree(fmt.Sprintf(":%d", port)); err != nil {
				return fmt.Errorf("port %d is already in use (stop IIS or another web server first): %w", port, err)
			}
		}
		if err := checkPortFree(fmt.Sprintf("127.0.0.1:%d", defaultNativeServerAPIPort)); err != nil {
			return fmt.Errorf("internal API port conflict: %w", err)
		}
	}
	return nil
}

// checkNativeCustomerDBPort checks the built-in customer database's port before it is chosen.
func checkNativeCustomerDBPort() error {
	if err := checkPortFree(fmt.Sprintf("127.0.0.1:%d", defaultNativeCustomerPGPort)); err != nil {
		return fmt.Errorf("built-in customer database port conflict: %w", err)
	}
	return nil
}

func buildNativeEnv(p nativePaths, o nativeInstallOptions) (*envFile, error) {
	env, err := readEnvFile(p.templateEnv())
	if err != nil {
		return nil, err
	}
	rules, err := readRules(p.templateEnv())
	if err != nil {
		return nil, err
	}
	env.Set("SPARTASK_RUNTIME", runtimeNative)
	env.Set("SPARTASK_PROGRAM_DIR", p.programDir)
	env.Set("SPARTASK_NATIVE_MODE", o.mode)
	env.Set("SPARTASK_VERSION", o.version)
	env.Set("SPARTASK_PG_PORT", strconv.Itoa(defaultNativePGPort))
	env.Set("SPARTASK_NATS_PORT", strconv.Itoa(defaultNativeNATSPort))

	if o.mode == nativeModeLocal {
		env.Set("SPARTASK_API_PORT", strconv.Itoa(o.port))
		env.Set("SPARTASK_DOMAIN", "localhost")
		env.Set("SPARTASK_SITES", "localhost")
		env.Set("SPARTASK_TLS", tlsInternal)
		addr := fmt.Sprintf("http://localhost:%d", o.port)
		if o.port == 80 {
			addr = "http://localhost"
		}
		env.Set("SPARTASK_WEB_BASE_URL", addr)
		env.Set("SPARTASK_EGRESS_ALLOW_PRIVATE", "true")
		if o.localLAN {
			env.Set("SPARTASK_LOCAL_LAN", "true")
		} else {
			env.Set("SPARTASK_LOCAL_LAN", "false")
		}
	} else {
		env.Set("SPARTASK_API_PORT", strconv.Itoa(defaultNativeServerAPIPort))
		env.Set("SPARTASK_DOMAIN", o.domain)
		if o.mode == nativeModeAuto && o.localLAN {
			env.Set("SPARTASK_LOCAL_LAN", "true")
		} else {
			env.Set("SPARTASK_LOCAL_LAN", "false")
		}
		switch o.tls {
		case tlsInternal:
			env.Set("SPARTASK_TLS", tlsInternal)
		case tlsACME:
			env.Set("SPARTASK_TLS", o.admin.email)
		default:
			env.Set("SPARTASK_TLS", certificateFilesValue)
		}
	}
	if o.webSetup {
		setupToken, err := randomHex(32)
		if err != nil {
			return nil, fmt.Errorf("generate setup token: %w", err)
		}
		env.Set("SPARTASK_SETUP_TOKEN", setupToken)
		env.Set("SPARTASK_LICENSE_SERVER", o.licenseServer)
		env.Set("SPARTASK_SIGNUP_MODE", "closed")
		if o.mode == nativeModeServer {
			env.Set("SPARTASK_SITES", o.domain)
			env.Set("SPARTASK_WEB_BASE_URL", "https://"+o.domain)
			env.Set("SPARTASK_EGRESS_ALLOW_PRIVATE", "true")
		}
	}
	if o.customerDB {
		if err := enableNativeCustomerDBEnv(env); err != nil {
			return nil, err
		}
	}
	if _, err := syncEnv(".env", env, rules, nil, true); err != nil {
		return nil, err
	}
	return env, nil
}

func copyNativeCertificates(s stack, certSrc, keySrc string) error {
	for _, pair := range []struct{ src, dst string }{
		{certSrc, s.path("certs", "cert.pem")},
		{keySrc, s.path("certs", "key.pem")},
	} {
		data, err := os.ReadFile(pair.src)
		if err != nil {
			return fmt.Errorf("read certificate file %s: %w", pair.src, err)
		}
		if err := writeSecretFile(pair.dst, data); err != nil {
			return err
		}
	}
	return nil
}

func nativeActivate(ctx context.Context, p nativePaths, env *envFile, a pendingActivation) (*companyState, error) {
	fmt.Printf("Activating with %s ...\n", a.LicenseServer)
	cmd := exec.CommandContext(ctx, p.appBin("spartask-admin"),
		"license", "activate", "-code", a.Code, "-server", a.LicenseServer)
	cmd.Dir = p.dataDir
	cmd.Env = append(os.Environ(), installationKeyVariable+"="+env.Get(installationKeyVariable))
	configureChildProcess(cmd)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("activation failed (%s): %w", strings.TrimSpace(stderr.String()), err)
	}
	var answer activationAnswer
	if err := json.Unmarshal(stdout.Bytes(), &answer); err != nil {
		return nil, fmt.Errorf("parse activation answer: %w", err)
	}
	return applyNativeActivation(env, a, answer)
}

func applyNativeActivation(env *envFile, a pendingActivation, answer activationAnswer) (*companyState, error) {
	ep, err := parseNativeEndpoint(answer.BaseURL)
	if err != nil {
		return nil, err
	}
	mode := nativeMode(env)
	if mode == nativeModeAuto {
		env.Set("SPARTASK_NATIVE_MODE", ep.Mode)
		if ep.Mode == nativeModeLocal {
			env.Set("SPARTASK_TLS", tlsInternal)
			env.Set("SPARTASK_EGRESS_ALLOW_PRIVATE", "true")
		} else {
			env.Set("SPARTASK_API_PORT", strconv.Itoa(defaultNativeServerAPIPort))
			env.Set("SPARTASK_LOCAL_LAN", "false")
			if strings.TrimSpace(env.Get("SPARTASK_TLS")) == "" && a.AdminEmail != "" {
				env.Set("SPARTASK_TLS", a.AdminEmail)
			}
		}
	} else if mode == nativeModeServer && ep.Mode != nativeModeServer {
		return nil, fmt.Errorf("activation code is registered for %s (local), not an https server domain", answer.BaseURL)
	} else if mode == nativeModeLocal && ep.Mode != nativeModeLocal {
		return nil, fmt.Errorf("activation code is registered for %s (server), not http://localhost", answer.BaseURL)
	}
	id := a.CompanyID
	if id == "" {
		id = companyIDFromName(answer.OrganizationName)
	}
	if err := checkCompanyID(id); err != nil {
		return nil, err
	}
	if answer.License == "" || answer.OrganizationName == "" {
		return nil, errors.New("activation answer is incomplete")
	}
	env.Set("SPARTASK_DOMAIN", ep.Host)
	env.Set("SPARTASK_SITES", ep.Host)
	env.Set("SPARTASK_WEB_BASE_URL", ep.Address)
	if ep.Mode == nativeModeLocal {
		env.Set("SPARTASK_API_PORT", strconv.Itoa(ep.Port))
	}
	env.Set("SPARTASK_ROOT_TENANT", id)
	env.Set("SPARTASK_SIGNUP_MODE", "closed")
	env.Set("SPARTASK_PLATFORM_TENANT_IDS", id)
	env.Set("SPARTASK_LICENSE_SERVER", a.LicenseServer)
	if err := applyMarketplace(env, answer); err != nil {
		return nil, err
	}
	return &companyState{
		ID:         id,
		Name:       answer.OrganizationName,
		Address:    ep.Address,
		AdminEmail: a.AdminEmail,
		AdminName:  a.AdminName,
		License:    answer.License,
	}, nil
}

func completeNativeCompany(ctx context.Context, s stack, p nativePaths, pr *prompter, env *envFile, state *installState, password string) error {
	c := state.Company
	appEnv := nativeAppEnvFor(p, env, nativeProcAdmin)
	if !c.LicenseInstalled {
		cmd := exec.CommandContext(ctx, p.appBin("spartask-admin"), "license", "install", "-f", "-")
		cmd.Dir = p.dataDir
		cmd.Env = appEnv
		cmd.Stdin = strings.NewReader(c.License + "\n")
		cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
		configureChildProcess(cmd)
		if err := cmd.Run(); err != nil {
			return fmt.Errorf("install license: %w", err)
		}
		c.LicenseInstalled = true
		if err := saveNativeState(ctx, s, state); err != nil {
			return err
		}
	}
	if !c.Created {
		if password == "" {
			var err error
			if password, err = askAdminPassword(pr); err != nil {
				return err
			}
		}
		cmd := exec.CommandContext(ctx, p.appBin("spartask-admin"), companyCreateArgs(c, state.CustomerDB)...)
		cmd.Dir = p.dataDir
		cmd.Env = appEnv
		cmd.Stdin = strings.NewReader(password + "\n")
		cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
		configureChildProcess(cmd)
		createErr := cmd.Run()
		if createErr != nil && !companyCreatedWithoutManagedDB(createErr) {
			return fmt.Errorf("create company %s: %w", c.Name, createErr)
		}
		c.Created, c.ManagedDBPending = true, createErr != nil
		if err := saveNativeState(ctx, s, state); err != nil {
			return err
		}
		if createErr != nil {
			return fmt.Errorf("company %s was created; its built-in customer database is attached when the installation continues: %w", c.Name, createErr)
		}
	}
	if !c.ManagedDBPending {
		return nil
	}
	cmd := exec.CommandContext(ctx, p.appBin("spartask-admin"), ensureManagedDBArgs(c.ID)...)
	cmd.Dir = p.dataDir
	cmd.Env = appEnv
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	configureChildProcess(cmd)
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("attach the built-in customer database to %s: %w", c.ID, err)
	}
	c.ManagedDBPending = false
	return saveNativeState(ctx, s, state)
}

// ensureNativePostgresCluster runs initdb once when PG_VERSION is missing. It is called by the
// Windows service supervisor under LocalSystem (never affected by Windows admin token stripping).
// Every connection must authenticate (scram-sha-256); the server listens on 127.0.0.1 only
// (startNativePostgres).
func ensureNativePostgresCluster(ctx context.Context, p nativePaths, pg nativePGSpec) error {
	pgVersionFile := filepath.Join(pg.dataDir, "PG_VERSION")
	if fileExists(pgVersionFile) {
		return nil
	}
	if pg.password == "" {
		return fmt.Errorf("initialize %s: the superuser password is empty", pg.label)
	}
	if err := os.MkdirAll(filepath.Dir(pg.dataDir), 0o700); err != nil {
		return err
	}
	pwFile := filepath.Join(p.dataDir, "data", pg.pwFile)
	if err := os.WriteFile(pwFile, []byte(pg.password+"\n"), 0o600); err != nil {
		return fmt.Errorf("write temporary postgres password file: %w", err)
	}
	defer func() {
		if rmErr := os.Remove(pwFile); rmErr != nil && !errors.Is(rmErr, os.ErrNotExist) {
			fmt.Fprintf(os.Stderr, "warning: remove temporary password file: %v\n", rmErr)
		}
	}()

	initCmd := exec.CommandContext(ctx, p.pgBin("initdb"),
		"-D", pg.dataDir,
		"-U", pg.user,
		"-E", "UTF8",
		"--locale=C",
		"-A", "scram-sha-256",
		"--pwfile="+pwFile,
	)
	configureChildProcess(initCmd)
	if out, err := initCmd.CombinedOutput(); err != nil {
		return fmt.Errorf("initdb (%s) failed: %w: %s", pg.label, err, strings.TrimSpace(string(out)))
	}
	return nil
}

// ensureNativePostgresDatabase verifies the server's own database exists on the already-running
// PostgreSQL instance and creates it if missing.
func ensureNativePostgresDatabase(ctx context.Context, p nativePaths, pg nativePGSpec) error {
	dbUser := pg.user
	dbName := pg.database
	if dbName == "postgres" {
		return nil
	}
	checkSQL := fmt.Sprintf("SELECT 1 FROM pg_database WHERE datname = '%s';", strings.ReplaceAll(dbName, `'`, `''`))
	checkCmd := exec.CommandContext(ctx, p.pgBin("psql"),
		"-h", "127.0.0.1",
		"-p", strconv.Itoa(pg.port),
		"-U", dbUser,
		"-d", "postgres",
		"-tAc", checkSQL,
	)
	checkCmd.Env = append(os.Environ(), "PGPASSWORD="+pg.password)
	configureChildProcess(checkCmd)
	out, err := checkCmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("check database %s: %w: %s", dbName, err, strings.TrimSpace(string(out)))
	}
	if strings.TrimSpace(string(out)) == "1" {
		return nil
	}

	createSQL := fmt.Sprintf(`CREATE DATABASE "%s" OWNER "%s";`, strings.ReplaceAll(dbName, `"`, `""`), strings.ReplaceAll(dbUser, `"`, `""`))
	psql := exec.CommandContext(ctx, p.pgBin("psql"),
		"-h", "127.0.0.1",
		"-p", strconv.Itoa(pg.port),
		"-U", dbUser,
		"-d", "postgres",
		"-v", "ON_ERROR_STOP=1",
		"-c", createSQL,
	)
	psql.Env = append(os.Environ(), "PGPASSWORD="+pg.password)
	configureChildProcess(psql)
	if out, err := psql.CombinedOutput(); err != nil {
		return fmt.Errorf("create database %s: %w: %s", dbName, err, strings.TrimSpace(string(out)))
	}
	return nil
}
