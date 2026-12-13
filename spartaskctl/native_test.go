package main

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestParseNativeEndpoint(t *testing.T) {
	tests := []struct {
		name     string
		raw      string
		wantMode string
		wantHost string
		wantPort int
		wantAddr string
		wantErr  bool
	}{
		{
			name:     "https server domain",
			raw:      "https://spartask.firma.com.tr/",
			wantMode: nativeModeServer,
			wantHost: "spartask.firma.com.tr",
			wantPort: 443,
			wantAddr: "https://spartask.firma.com.tr",
		},
		{
			name:     "http localhost with custom port",
			raw:      "http://localhost:8080",
			wantMode: nativeModeLocal,
			wantHost: "localhost",
			wantPort: 8080,
			wantAddr: "http://localhost:8080",
		},
		{
			name:     "http localhost default port",
			raw:      "http://localhost/",
			wantMode: nativeModeLocal,
			wantHost: "localhost",
			wantPort: 80,
			wantAddr: "http://localhost",
		},
		{
			name:     "http 127.0.0.1 with port",
			raw:      "http://127.0.0.1:9090",
			wantMode: nativeModeLocal,
			wantHost: "127.0.0.1",
			wantPort: 9090,
			wantAddr: "http://127.0.0.1:9090",
		},
		{
			name:    "http public domain rejected",
			raw:     "http://spartask.firma.com.tr",
			wantErr: true,
		},
		{
			name:    "https with custom port rejected",
			raw:     "https://spartask.firma.com.tr:8443",
			wantErr: true,
		},
		{
			name:    "path rejected",
			raw:     "https://spartask.firma.com.tr/app",
			wantErr: true,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := parseNativeEndpoint(tc.raw)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error for %q, got %+v", tc.raw, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error for %q: %v", tc.raw, err)
			}
			if got.Mode != tc.wantMode || got.Host != tc.wantHost || got.Port != tc.wantPort || got.Address != tc.wantAddr {
				t.Fatalf("got %+v, want mode=%s host=%s port=%d addr=%s", got, tc.wantMode, tc.wantHost, tc.wantPort, tc.wantAddr)
			}
		})
	}
}

func TestNativeAppEnvServerAndLocal(t *testing.T) {
	dir := t.TempDir()
	p := nativePaths{programDir: filepath.Join(dir, "prog"), dataDir: filepath.Join(dir, "data")}

	// Local mode
	localEnv := parseEnv([]byte(strings.Join([]string{
		"SPARTASK_RUNTIME=native",
		"SPARTASK_NATIVE_MODE=local",
		"SPARTASK_API_PORT=8090",
		"SPARTASK_PG_PORT=54329",
		"SPARTASK_NATS_PORT=42229",
		"DB_USER=spartask",
		"DB_PASSWORD=secretpass",
		"DB_NAME=spartask",
	}, "\n")))
	kv := envSliceToMap(nativeAppEnv(p, localEnv))
	if kv["SPARTASK_REQUIRE_PUBLIC_DOMAIN"] != "false" {
		t.Fatalf("local mode must disable public domain requirement, got %q", kv["SPARTASK_REQUIRE_PUBLIC_DOMAIN"])
	}
	if kv["SPARTASK_LISTEN_ADDR"] != "127.0.0.1:8090" {
		t.Fatalf("unexpected listen addr: %q", kv["SPARTASK_LISTEN_ADDR"])
	}
	if kv["SPARTASK_WEB_BASE_URL"] != "http://localhost:8090" {
		t.Fatalf("unexpected web base url: %q", kv["SPARTASK_WEB_BASE_URL"])
	}
	if kv["DATABASE_URL"] != "postgres://spartask:secretpass@127.0.0.1:54329/spartask?sslmode=disable" {
		t.Fatalf("unexpected DATABASE_URL: %q", kv["DATABASE_URL"])
	}
	if kv["NATS_URL"] != "nats://127.0.0.1:42229" {
		t.Fatalf("unexpected NATS_URL: %q", kv["NATS_URL"])
	}
	if kv["SPARTASK_DOWNLOADS_DIR"] != p.downloadsDir() {
		t.Fatalf("unexpected SPARTASK_DOWNLOADS_DIR: %q", kv["SPARTASK_DOWNLOADS_DIR"])
	}
	if kv["SPARTASK_SHUTDOWN_ON_STDIN_EOF"] != "true" {
		t.Fatalf("expected SPARTASK_SHUTDOWN_ON_STDIN_EOF=true, got %q", kv["SPARTASK_SHUTDOWN_ON_STDIN_EOF"])
	}

	// Server mode
	serverEnv := parseEnv([]byte(strings.Join([]string{
		"SPARTASK_RUNTIME=native",
		"SPARTASK_NATIVE_MODE=server",
		"SPARTASK_DOMAIN=spartask.firma.com.tr",
		"SPARTASK_API_PORT=18080",
		"DB_USER=spartask",
		"DB_PASSWORD=secretpass",
		"DB_NAME=spartask",
	}, "\n")))
	skv := envSliceToMap(nativeAppEnv(p, serverEnv))
	if skv["SPARTASK_REQUIRE_PUBLIC_DOMAIN"] != "true" {
		t.Fatalf("server mode must require public domain, got %q", skv["SPARTASK_REQUIRE_PUBLIC_DOMAIN"])
	}
	if skv["SPARTASK_LISTEN_ADDR"] != "127.0.0.1:18080" {
		t.Fatalf("unexpected server listen addr: %q", skv["SPARTASK_LISTEN_ADDR"])
	}
	if skv["SPARTASK_WEB_BASE_URL"] != "https://spartask.firma.com.tr" {
		t.Fatalf("unexpected server web base url: %q", skv["SPARTASK_WEB_BASE_URL"])
	}

	// Local mode with SPARTASK_LOCAL_LAN=true binds 0.0.0.0 for private LAN access.
	lanEnv := parseEnv([]byte(strings.Join([]string{
		"SPARTASK_RUNTIME=native",
		"SPARTASK_NATIVE_MODE=local",
		"SPARTASK_LOCAL_LAN=true",
		"SPARTASK_API_PORT=8090",
		"DB_USER=spartask",
		"DB_PASSWORD=secretpass",
		"DB_NAME=spartask",
	}, "\n")))
	lkv := envSliceToMap(nativeAppEnv(p, lanEnv))
	if lkv["SPARTASK_LISTEN_ADDR"] != "0.0.0.0:8090" {
		t.Fatalf("local LAN mode must bind 0.0.0.0:8090, got %q", lkv["SPARTASK_LISTEN_ADDR"])
	}

	// Server mode ignores SPARTASK_LOCAL_LAN=true (Caddy fronts the API on 127.0.0.1).
	serverLanEnv := parseEnv([]byte(strings.Join([]string{
		"SPARTASK_RUNTIME=native",
		"SPARTASK_NATIVE_MODE=server",
		"SPARTASK_LOCAL_LAN=true",
		"SPARTASK_DOMAIN=spartask.firma.com.tr",
		"SPARTASK_API_PORT=18080",
		"DB_USER=spartask",
		"DB_PASSWORD=secretpass",
		"DB_NAME=spartask",
	}, "\n")))
	slkv := envSliceToMap(nativeAppEnv(p, serverLanEnv))
	if slkv["SPARTASK_LISTEN_ADDR"] != "127.0.0.1:18080" {
		t.Fatalf("server mode must stay on 127.0.0.1 even if SPARTASK_LOCAL_LAN=true, got %q", slkv["SPARTASK_LISTEN_ADDR"])
	}
}

func TestRenderNativeCaddyfile(t *testing.T) {
	dir := t.TempDir()
	p := nativePaths{programDir: filepath.Join(dir, "prog"), dataDir: filepath.Join(dir, "data")}

	env := parseEnv([]byte("SPARTASK_DOMAIN=spartask.firma.com.tr\nSPARTASK_SITES=spartask.firma.com.tr\nSPARTASK_TLS=admin@firma.com.tr\nSPARTASK_API_PORT=18080\n"))
	got, err := renderNativeCaddyfile(p, env)
	if err != nil {
		t.Fatalf("renderNativeCaddyfile: %v", err)
	}
	if !strings.Contains(got, "tls admin@firma.com.tr") {
		t.Fatalf("expected ACME tls directive in:\n%s", got)
	}
	if !strings.Contains(got, "reverse_proxy 127.0.0.1:18080") {
		t.Fatalf("expected loopback reverse_proxy in:\n%s", got)
	}

	envFiles := parseEnv([]byte("SPARTASK_DOMAIN=spartask.firma.com.tr\nSPARTASK_TLS=/certs/cert.pem /certs/key.pem\nSPARTASK_API_PORT=18080\n"))
	gotFiles, err := renderNativeCaddyfile(p, envFiles)
	if err != nil {
		t.Fatalf("renderNativeCaddyfile (files): %v", err)
	}
	wantCert := filepath.ToSlash(filepath.Join(p.certsDir(), "cert.pem"))
	if !strings.Contains(gotFiles, wantCert) {
		t.Fatalf("expected cert path %q in:\n%s", wantCert, gotFiles)
	}
}

func TestApplyNativeActivationModeChecks(t *testing.T) {
	env := parseEnv([]byte("SPARTASK_RUNTIME=native\nSPARTASK_NATIVE_MODE=local\n"))
	ans := activationAnswer{
		License:          "tok",
		OrganizationName: "Örnek Yazılım A.Ş.",
		BaseURL:          "http://localhost:8095",
	}
	comp, err := applyNativeActivation(env, pendingActivation{
		LicenseServer: "https://accounts.spartask.ai",
		AdminEmail:    "admin@ornek.com",
		AdminName:     "Admin",
	}, ans)
	if err != nil {
		t.Fatalf("applyNativeActivation local: %v", err)
	}
	if comp.Address != "http://localhost:8095" || env.Get("SPARTASK_API_PORT") != "8095" {
		t.Fatalf("unexpected local activation result: %+v port=%q", comp, env.Get("SPARTASK_API_PORT"))
	}

	// Mismatch: server mode given localhost URL must fail
	serverEnv := parseEnv([]byte("SPARTASK_RUNTIME=native\nSPARTASK_NATIVE_MODE=server\n"))
	if _, err := applyNativeActivation(serverEnv, pendingActivation{LicenseServer: "https://accounts.spartask.ai"}, ans); err == nil {
		t.Fatal("expected mismatch error when server mode receives localhost URL")
	}

	// Auto mode resolves local URL to local mode
	autoLocal := parseEnv([]byte("SPARTASK_RUNTIME=native\nSPARTASK_NATIVE_MODE=auto\nSPARTASK_LOCAL_LAN=true\n"))
	if _, err := applyNativeActivation(autoLocal, pendingActivation{LicenseServer: "https://accounts.spartask.ai", AdminEmail: "admin@ornek.example"}, ans); err != nil {
		t.Fatalf("auto mode local: %v", err)
	}
	if nativeMode(autoLocal) != nativeModeLocal || autoLocal.Get("SPARTASK_API_PORT") != "8095" || !nativeLocalLAN(autoLocal) {
		t.Fatalf("unexpected auto local env: mode=%s port=%s lan=%s", nativeMode(autoLocal), autoLocal.Get("SPARTASK_API_PORT"), autoLocal.Get("SPARTASK_LOCAL_LAN"))
	}

	// Auto mode resolves https domain URL to server mode and disables local LAN flag
	autoServer := parseEnv([]byte("SPARTASK_RUNTIME=native\nSPARTASK_NATIVE_MODE=auto\nSPARTASK_LOCAL_LAN=true\n"))
	serverAns := activationAnswer{License: "tok", OrganizationName: "Örnek Yazılım A.Ş.", BaseURL: "https://spartask.ornek.example"}
	if _, err := applyNativeActivation(autoServer, pendingActivation{LicenseServer: "https://accounts.spartask.ai", AdminEmail: "admin@ornek.example"}, serverAns); err != nil {
		t.Fatalf("auto mode server: %v", err)
	}
	if nativeMode(autoServer) != nativeModeServer || autoServer.Get("SPARTASK_DOMAIN") != "spartask.ornek.example" || nativeLocalLAN(autoServer) {
		t.Fatalf("unexpected auto server env: mode=%s domain=%s lan=%s", nativeMode(autoServer), autoServer.Get("SPARTASK_DOMAIN"), autoServer.Get("SPARTASK_LOCAL_LAN"))
	}
}

func TestRotatingLogWriter(t *testing.T) {
	dir := t.TempDir()
	logPath := filepath.Join(dir, "api.log")
	w, err := newRotatingLogWriter(logPath, 32, 2)
	if err != nil {
		t.Fatalf("newRotatingLogWriter: %v", err)
	}
	defer w.Close()

	for i := 0; i < 6; i++ {
		if _, err := w.Write([]byte("0123456789abcdef0123456789\n")); err != nil {
			t.Fatalf("write %d: %v", i, err)
		}
	}
	if _, err := os.Stat(logPath + ".1"); err != nil {
		t.Fatalf("expected rotated .1 file: %v", err)
	}
	if _, err := os.Stat(logPath + ".2"); err != nil {
		t.Fatalf("expected rotated .2 file: %v", err)
	}
	if _, err := os.Stat(logPath + ".3"); !os.IsNotExist(err) {
		t.Fatalf("expected no .3 file beyond maxBackups=2")
	}
}

func TestIsNativeStack(t *testing.T) {
	dir := t.TempDir()
	s := stack{dir: dir}
	if isNativeStack(s) {
		t.Fatal("empty dir should not be native")
	}
	if err := os.WriteFile(filepath.Join(dir, ".env"), []byte("SPARTASK_RUNTIME=native\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if !isNativeStack(s) {
		t.Fatal("expected native stack detection")
	}
}

func TestWithNativeInstallLogCapturesOutputAndError(t *testing.T) {
	origLock := lockNativeLogDirs
	lockNativeLogDirs = func(context.Context, string, string) {}
	t.Cleanup(func() { lockNativeLogDirs = origLock })

	dir := t.TempDir()
	s := stack{dir: dir}
	wantErr := "activation failed: code expired\nConfiguration is saved."

	err := withNativeInstallLog(t.Context(), s, "install", func() error {
		fmt.Println("step 1 ok")
		fmt.Fprintln(os.Stderr, "stderr detail")
		return os.ErrInvalid
	})
	if err == nil {
		t.Fatal("expected error")
	}
	err2 := withNativeInstallLog(t.Context(), s, "install", func() error {
		return &fakeErr{msg: wantErr}
	})
	if err2 == nil {
		t.Fatal("expected second error")
	}

	raw, readErr := os.ReadFile(filepath.Join(dir, "logs", "install.log"))
	if readErr != nil {
		t.Fatalf("read install.log: %v", readErr)
	}
	text := string(raw)
	for _, want := range []string{"step 1 ok", "stderr detail", "ERROR: activation failed: code expired"} {
		if !strings.Contains(text, want) {
			t.Fatalf("install.log missing %q:\n%s", want, text)
		}
	}
}

func TestWithNativeInstallLogFallbackWhenLogUnopenable(t *testing.T) {
	origLock := lockNativeLogDirs
	lockNativeLogDirs = func(context.Context, string, string) {}
	t.Cleanup(func() { lockNativeLogDirs = origLock })

	// Create a regular file where the logs directory would be so MkdirAll fails cleanly.
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "logs"), []byte("blocker"), 0o600); err != nil {
		t.Fatal(err)
	}
	want := &fakeErr{msg: "install boom"}
	got := withNativeInstallLog(t.Context(), stack{dir: dir}, "install", func() error {
		return want
	})
	if got != want {
		t.Fatalf("got error %v, want %v", got, want)
	}
}

type fakeErr struct{ msg string }

func (e *fakeErr) Error() string { return e.msg }

func TestParseNativeInstallFlags_WebSetup(t *testing.T) {
	opts, err := parseNativeInstallFlags([]string{"-mode", "local", "-lan", "-web-setup"})
	if err != nil {
		t.Fatalf("parseNativeInstallFlags web-setup local: %v", err)
	}
	if !opts.webSetup || !opts.localLAN || opts.mode != nativeModeLocal {
		t.Fatalf("unexpected web-setup opts: %+v", opts)
	}
	if _, err := parseNativeInstallFlags([]string{"-mode", "local", "-web-setup", "-activation", "ACT-1"}); err == nil {
		t.Fatal("expected error combining -web-setup and -activation")
	}
	if _, err := parseNativeInstallFlags([]string{"-mode", "auto", "-web-setup"}); err == nil {
		t.Fatal("expected error combining -web-setup and -mode auto")
	}
}

func TestBuildNativeEnv_WebSetup(t *testing.T) {
	dir := t.TempDir()
	tmplDir := filepath.Join(dir, "prog", "templates")
	if err := os.MkdirAll(tmplDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tmplDir, ".env.example"), []byte("SPARTASK_VERSION=1.0.0\nSPARTASK_SIGNUP_MODE=open\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	p := nativePaths{programDir: filepath.Join(dir, "prog"), dataDir: filepath.Join(dir, "data")}
	env, err := buildNativeEnv(p, nativeInstallOptions{
		mode:          nativeModeLocal,
		localLAN:      true,
		webSetup:      true,
		version:       "1.2.3",
		port:          8080,
		licenseServer: "https://accounts.spartask.ai",
	})
	if err != nil {
		t.Fatalf("buildNativeEnv web-setup: %v", err)
	}
	if tok := env.Get("SPARTASK_SETUP_TOKEN"); len(tok) != 64 {
		t.Fatalf("expected 64-char hex SPARTASK_SETUP_TOKEN, got len=%d", len(tok))
	}
	if env.Get("SPARTASK_LICENSE_SERVER") != "https://accounts.spartask.ai" || env.Get("SPARTASK_SIGNUP_MODE") != "closed" {
		t.Fatalf("unexpected web-setup env: server=%q signup=%q", env.Get("SPARTASK_LICENSE_SERVER"), env.Get("SPARTASK_SIGNUP_MODE"))
	}
}

func TestIsVirtualOrTunnelInterface(t *testing.T) {
	virtuals := []string{
		"vEthernet (WSL)",
		"vEthernet (Default Switch)",
		"docker0",
		"br-1234567890",
		"Tailscale",
		"wg0",
		"tun0",
		"VMware Network Adapter VMnet8",
		"VirtualBox Host-Only Network",
	}
	for _, name := range virtuals {
		if !isVirtualOrTunnelInterface(name) {
			t.Errorf("expected virtual/tunnel interface %q to be filtered out", name)
		}
	}
	physicals := []string{"Wi-Fi", "Ethernet", "eth0", "en0", "wlan0"}
	for _, name := range physicals {
		if isVirtualOrTunnelInterface(name) {
			t.Errorf("expected physical interface %q to be allowed", name)
		}
	}
}

func TestParseInstallFlags_DockerWebSetup(t *testing.T) {
	opts, err := parseInstallFlags([]string{"-web-setup", "-domain", "spartask.ornek.example", "-tls", "acme", "-acme-email", "admin@ornek.example", "-y"})
	if err != nil {
		t.Fatalf("parseInstallFlags web-setup: %v", err)
	}
	if !opts.webSetup || opts.domain != "spartask.ornek.example" || opts.acmeEmail != "admin@ornek.example" {
		t.Fatalf("unexpected docker web-setup opts: %+v", opts)
	}
	if _, err := parseInstallFlags([]string{"-web-setup", "-activation", "ACT-1"}); err == nil {
		t.Fatal("expected error combining -web-setup with -activation")
	}
}

func TestCheckLicenseServerAndClockSkew(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Date", time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC).Format(http.TimeFormat))
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	// Within tolerance (2m) -> no warning.
	okTime := time.Date(2026, 6, 1, 12, 2, 0, 0, time.UTC)
	if warn := checkLicenseServerAndClock(t.Context(), srv.URL, okTime); warn != "" {
		t.Fatalf("expected no warning for 2m skew, got %q", warn)
	}

	// Large skew (25m) -> warns clearly.
	skewedTime := time.Date(2026, 6, 1, 12, 25, 0, 0, time.UTC)
	if warn := checkLicenseServerAndClock(t.Context(), srv.URL, skewedTime); !strings.Contains(warn, "system clock differs") {
		t.Fatalf("expected clock skew warning for 25m skew, got %q", warn)
	}
}

func envSliceToMap(items []string) map[string]string {
	m := make(map[string]string, len(items))
	for _, kv := range items {
		if k, v, ok := strings.Cut(kv, "="); ok {
			m[k] = v
		}
	}
	return m
}

// The built-in customer database's administrator connection reaches only the api and
// spartask-admin; the worker gets the loopback port its data source connections need, the scheduler
// and migrations nothing; with the database off, nothing is derived and settings an operator wrote
// in .env pass through unchanged (as before the built-in database existed).
func TestNativeAppEnvForCustomerDB(t *testing.T) {
	dir := t.TempDir()
	p := nativePaths{programDir: filepath.Join(dir, "prog"), dataDir: filepath.Join(dir, "data")}
	base := []string{
		"SPARTASK_RUNTIME=native",
		"SPARTASK_NATIVE_MODE=local",
		"SPARTASK_PG_PORT=54329",
		"SPARTASK_NATS_PORT=42229",
		"DB_USER=spartask",
		"DB_PASSWORD=secretpass",
		"DB_NAME=spartask",
		"CUSTOMER_DB_PASSWORD=customer-secret",
		"SPARTASK_MANAGED_DB_URL=postgres://stale@db:5432/x",
	}

	// Disabled after use: the password stays in .env (its data directory keeps it), a hand-set
	// loopback port too; neither reaches a child.
	off := parseEnv([]byte(strings.Join(append(base, "SPARTASK_CUSTOMER_DB_ENABLED=false", "SPARTASK_MANAGED_DB_LOOPBACK_PORT=54330"), "\n")))
	for _, process := range []string{nativeProcAPI, nativeProcWorker, nativeProcScheduler, nativeProcMigrate, nativeProcAdmin} {
		kv := envSliceToMap(nativeAppEnvFor(p, off, process))
		if kv["SPARTASK_MANAGED_DB_URL"] != "postgres://stale@db:5432/x" {
			t.Fatalf("%s: an operator's SPARTASK_MANAGED_DB_URL must pass through while the built-in database is off, got %q", process, kv["SPARTASK_MANAGED_DB_URL"])
		}
		for _, key := range []string{"SPARTASK_MANAGED_DB_HOST", "SPARTASK_MANAGED_DB_PORT", "SPARTASK_MANAGED_DB_SSLMODE", "SPARTASK_MANAGED_DB_LOOPBACK_PORT", "CUSTOMER_DB_PASSWORD"} {
			if _, ok := kv[key]; ok {
				t.Fatalf("%s gets %s while the built-in customer database is off", process, key)
			}
		}
	}

	on := parseEnv([]byte(strings.Join(append(base, "SPARTASK_CUSTOMER_DB_ENABLED=true", "SPARTASK_CUSTOMER_PG_PORT=54330"), "\n")))
	for _, process := range []string{nativeProcAPI, nativeProcAdmin} {
		kv := envSliceToMap(nativeAppEnvFor(p, on, process))
		if kv["SPARTASK_MANAGED_DB_URL"] != "postgres://spartask_customers:customer-secret@127.0.0.1:54330/spartask_customers?sslmode=disable" {
			t.Fatalf("%s SPARTASK_MANAGED_DB_URL = %q", process, kv["SPARTASK_MANAGED_DB_URL"])
		}
		if kv["SPARTASK_MANAGED_DB_HOST"] != "127.0.0.1" || kv["SPARTASK_MANAGED_DB_PORT"] != "54330" || kv["SPARTASK_MANAGED_DB_SSLMODE"] != "disable" ||
			kv["SPARTASK_MANAGED_DB_LOOPBACK_PORT"] != "54330" || kv["SPARTASK_MANAGED_DB_ON_SIGNUP"] != "false" {
			t.Fatalf("%s managed database settings: %v", process, kv)
		}
		if _, ok := kv["CUSTOMER_DB_PASSWORD"]; ok {
			t.Fatalf("%s gets CUSTOMER_DB_PASSWORD on its own", process)
		}
	}
	worker := envSliceToMap(nativeAppEnvFor(p, on, nativeProcWorker))
	if worker["SPARTASK_MANAGED_DB_LOOPBACK_PORT"] != "54330" {
		t.Fatalf("worker loopback port = %q", worker["SPARTASK_MANAGED_DB_LOOPBACK_PORT"])
	}
	for _, process := range []string{nativeProcWorker, nativeProcScheduler, nativeProcMigrate} {
		kv := envSliceToMap(nativeAppEnvFor(p, on, process))
		for _, key := range []string{"SPARTASK_MANAGED_DB_URL", "SPARTASK_MANAGED_DB_HOST", "SPARTASK_MANAGED_DB_PORT", "CUSTOMER_DB_PASSWORD"} {
			if _, ok := kv[key]; ok {
				t.Fatalf("%s gets %s", process, key)
			}
		}
		if process != nativeProcWorker {
			if _, ok := kv["SPARTASK_MANAGED_DB_LOOPBACK_PORT"]; ok {
				t.Fatalf("%s gets SPARTASK_MANAGED_DB_LOOPBACK_PORT", process)
			}
		}
	}
}

func TestBuildNativeEnvCustomerDB(t *testing.T) {
	dir := t.TempDir()
	tmplDir := filepath.Join(dir, "prog", "templates")
	if err := os.MkdirAll(tmplDir, 0o755); err != nil {
		t.Fatal(err)
	}
	template, err := os.ReadFile(filepath.Join("..", ".env.example"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tmplDir, ".env.example"), template, 0o644); err != nil {
		t.Fatal(err)
	}
	p := nativePaths{programDir: filepath.Join(dir, "prog"), dataDir: filepath.Join(dir, "data")}
	opts := nativeInstallOptions{mode: nativeModeLocal, webSetup: true, version: "1.2.3", port: 8080, licenseServer: "https://accounts.spartask.ai"}

	off, err := buildNativeEnv(p, opts)
	if err != nil {
		t.Fatal(err)
	}
	if nativeCustomerDBEnabled(off) || off.Get("CUSTOMER_DB_PASSWORD") != "" || off.Get("CUSTOMER_DB_BACKUP") != "false" {
		t.Fatalf("default install: enabled %q password set %v backup %q", off.Get("SPARTASK_CUSTOMER_DB_ENABLED"),
			off.Get("CUSTOMER_DB_PASSWORD") != "", off.Get("CUSTOMER_DB_BACKUP"))
	}

	opts.customerDB = true
	on, err := buildNativeEnv(p, opts)
	if err != nil {
		t.Fatal(err)
	}
	if !nativeCustomerDBEnabled(on) || on.Get("SPARTASK_CUSTOMER_PG_PORT") != "54330" || len(on.Get("CUSTOMER_DB_PASSWORD")) != 48 ||
		on.Get("CUSTOMER_DB_BACKUP") != "true" || on.Get("SPARTASK_MANAGED_DB_ON_SIGNUP") != "false" {
		t.Fatalf("-customer-db install: enabled %q port %q password len %d backup %q on-signup %q", on.Get("SPARTASK_CUSTOMER_DB_ENABLED"),
			on.Get("SPARTASK_CUSTOMER_PG_PORT"), len(on.Get("CUSTOMER_DB_PASSWORD")), on.Get("CUSTOMER_DB_BACKUP"), on.Get("SPARTASK_MANAGED_DB_ON_SIGNUP"))
	}
	if strings.Contains(on.Get("COMPOSE_FILE"), customerDBComposeFile) {
		t.Fatal("a Windows Native installation has no compose files")
	}
}

func TestNativeInstallCustomerDBFlag(t *testing.T) {
	o, err := parseNativeInstallFlags([]string{"-mode", "local"})
	if err != nil {
		t.Fatal(err)
	}
	if o.customerDB {
		t.Fatal("the built-in customer database is off by default")
	}
	if o, err = parseNativeInstallFlags([]string{"-mode", "local", "-customer-db=true"}); err != nil || !o.customerDB {
		t.Fatalf("-customer-db=true: %v %v", o.customerDB, err)
	}
}

// Preflight with -customer-db reports a busy 127.0.0.1:54330.
func TestNativeCustomerDBPortPreflight(t *testing.T) {
	if err := checkNativeCustomerDBPort(); err != nil {
		t.Skipf("port %d is in use on this machine: %v", defaultNativeCustomerPGPort, err)
	}
	ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", defaultNativeCustomerPGPort))
	if err != nil {
		t.Skipf("cannot hold port %d: %v", defaultNativeCustomerPGPort, err)
	}
	defer ln.Close()
	if err := checkNativeCustomerDBPort(); err == nil || !strings.Contains(err.Error(), "built-in customer database port conflict") {
		t.Fatalf("busy port: %v", err)
	}
}
