package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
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

func envSliceToMap(items []string) map[string]string {
	m := make(map[string]string, len(items))
	for _, kv := range items {
		if k, v, ok := strings.Cut(kv, "="); ok {
			m[k] = v
		}
	}
	return m
}
