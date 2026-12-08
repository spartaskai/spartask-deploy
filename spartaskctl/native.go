package main

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
)

const (
	runtimeNative     = "native"
	nativeModeServer  = "server"
	nativeModeLocal   = "local"
	nativeServiceName = "SparTask"

	defaultNativePGPort        = 54329
	defaultNativeNATSPort      = 42229
	defaultNativeLocalAPIPort  = 8080
	defaultNativeServerAPIPort = 18080
	defaultNativeLicenseServer = "https://accounts.spartask.ai"
	nativeInstallURLMarker     = "install-url.txt"
)

// detectNativeStack reports whether the installation directory s runs in native (non-Docker)
// mode. A permission error reading .env is returned rather than falling back to Docker, because
// native Windows installations restrict .env to Administrators and SYSTEM.
func detectNativeStack(s stack) (bool, error) {
	env, err := readEnvFile(s.path(".env"))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return false, nil
		}
		if errors.Is(err, os.ErrPermission) {
			return false, fmt.Errorf("cannot read %s (permission denied): open PowerShell as Administrator (Yönetici olarak çalıştır)", s.path(".env"))
		}
		return false, nil
	}
	return strings.EqualFold(strings.TrimSpace(env.Get("SPARTASK_RUNTIME")), runtimeNative), nil
}

// isNativeStack reports whether the installation directory s runs in native (non-Docker) mode.
func isNativeStack(s stack) bool {
	native, err := detectNativeStack(s)
	return err == nil && native
}

// nativePaths resolves binaries (under Program Files\SparTask) and mutable state (under
// ProgramData\SparTask). Separating program files from data lets upgrades replace binaries without
// touching databases, certificates, logs or backups.
type nativePaths struct {
	programDir string
	dataDir    string
}

func resolveNativePaths(s stack, env *envFile) (nativePaths, error) {
	prog := strings.TrimSpace(env.Get("SPARTASK_PROGRAM_DIR"))
	if prog == "" {
		exe, err := os.Executable()
		if err != nil {
			return nativePaths{}, fmt.Errorf("locate spartaskctl executable: %w", err)
		}
		prog = filepath.Dir(exe)
	}
	return nativePaths{programDir: prog, dataDir: s.dir}, nil
}

func exeName(base string) string {
	if runtime.GOOS == "windows" && !strings.HasSuffix(strings.ToLower(base), ".exe") {
		return base + ".exe"
	}
	return base
}

func (p nativePaths) appBin(name string) string {
	return filepath.Join(p.programDir, "bin", exeName(name))
}

func (p nativePaths) pgBin(name string) string {
	return filepath.Join(p.programDir, "deps", "postgres", "bin", exeName(name))
}

func (p nativePaths) natsBin() string {
	return filepath.Join(p.programDir, "deps", "nats", exeName("nats-server"))
}

func (p nativePaths) caddyBin() string {
	return filepath.Join(p.programDir, "deps", "caddy", exeName("caddy"))
}

func (p nativePaths) templateEnv() string {
	return filepath.Join(p.programDir, "templates", ".env.example")
}

func (p nativePaths) pgDataDir() string    { return filepath.Join(p.dataDir, "data", "postgres") }
func (p nativePaths) natsDataDir() string  { return filepath.Join(p.dataDir, "data", "nats") }
func (p nativePaths) storageDir() string   { return filepath.Join(p.dataDir, "data", "storage") }
func (p nativePaths) downloadsDir() string { return filepath.Join(p.dataDir, "data", "downloads") }
func (p nativePaths) caddyDataDir() string { return filepath.Join(p.dataDir, "data", "caddy", "data") }
func (p nativePaths) caddyConfigDir() string {
	return filepath.Join(p.dataDir, "data", "caddy", "config")
}
func (p nativePaths) caddyfilePath() string { return filepath.Join(p.dataDir, "caddy", "Caddyfile") }
func (p nativePaths) certsDir() string      { return filepath.Join(p.dataDir, "certs") }
func (p nativePaths) logsDir() string       { return filepath.Join(p.dataDir, "logs") }
func (p nativePaths) logPath(service string) string {
	return filepath.Join(p.logsDir(), service+".log")
}

func nativeMode(env *envFile) string {
	if strings.EqualFold(strings.TrimSpace(env.Get("SPARTASK_NATIVE_MODE")), nativeModeLocal) {
		return nativeModeLocal
	}
	return nativeModeServer
}

func nativeIntSetting(env *envFile, key string, def int) int {
	raw := strings.TrimSpace(env.Get(key))
	if raw == "" {
		return def
	}
	v, err := strconv.Atoi(raw)
	if err != nil || v < 1 || v > 65535 {
		return def
	}
	return v
}

func nativePGPort(env *envFile) int {
	return nativeIntSetting(env, "SPARTASK_PG_PORT", defaultNativePGPort)
}

func nativeNATSPort(env *envFile) int {
	return nativeIntSetting(env, "SPARTASK_NATS_PORT", defaultNativeNATSPort)
}

func nativeAPIPort(env *envFile) int {
	if nativeMode(env) == nativeModeLocal {
		return nativeIntSetting(env, "SPARTASK_API_PORT", defaultNativeLocalAPIPort)
	}
	return nativeIntSetting(env, "SPARTASK_API_PORT", defaultNativeServerAPIPort)
}

func nativePublicURL(env *envFile) string {
	if u := strings.TrimSpace(env.Get("SPARTASK_WEB_BASE_URL")); u != "" {
		return strings.TrimRight(u, "/")
	}
	if nativeMode(env) == nativeModeLocal {
		port := nativeAPIPort(env)
		if port == 80 {
			return "http://localhost"
		}
		return fmt.Sprintf("http://localhost:%d", port)
	}
	if d := strings.TrimSpace(env.Get("SPARTASK_DOMAIN")); d != "" {
		return "https://" + d
	}
	return fmt.Sprintf("http://localhost:%d", defaultNativeLocalAPIPort)
}

// nativeDatabaseURL builds the loopback PostgreSQL connection URI for native installations.
func nativeDatabaseURL(env *envFile) string {
	user := url.UserPassword(envOr(env, "DB_USER", "spartask"), env.Get("DB_PASSWORD"))
	dbName := envOr(env, "DB_NAME", "spartask")
	return fmt.Sprintf("postgres://%s@127.0.0.1:%d/%s?sslmode=disable", user.String(), nativePGPort(env), dbName)
}

// nativeAppEnv builds the complete environment passed to native SparTask child binaries (api,
// worker, scheduler, migrate, spartask-admin). Derived values override .env entries, mirroring
// compose.yml's x-app-environment section.
func nativeAppEnv(p nativePaths, env *envFile) []string {
	merged := map[string]string{}
	// Inherit minimal OS environment (PATH, SYSTEMROOT, TEMP, etc.).
	for _, kv := range os.Environ() {
		if k, v, ok := strings.Cut(kv, "="); ok {
			merged[k] = v
		}
	}
	// Apply every key stored in .env.
	for _, key := range env.keys() {
		merged[key] = env.Get(key)
	}
	mode := nativeMode(env)
	apiPort := nativeAPIPort(env)
	merged["DATABASE_URL"] = nativeDatabaseURL(env)
	merged["NATS_URL"] = fmt.Sprintf("nats://127.0.0.1:%d", nativeNATSPort(env))
	merged["STORAGE_BASE_DIR"] = filepath.Join(p.storageDir(), "tenants")
	merged["SPARTASK_DOWNLOADS_DIR"] = p.downloadsDir()
	merged["SPARTASK_LISTEN_ADDR"] = fmt.Sprintf("127.0.0.1:%d", apiPort)
	merged["SPARTASK_SHUTDOWN_ON_STDIN_EOF"] = "true"
	merged["SPARTASK_TRUSTED_PROXY_CIDRS"] = "127.0.0.1/32"
	merged["SPARTASK_PLATFORM_CIDRS"] = "127.0.0.1/32"
	merged["MCP_JWT_PRIVATE_KEY_FILE"] = filepath.Join(p.dataDir, ".secrets", "mcp", "private.pem")
	merged["MCP_JWT_PUBLIC_KEY_FILE"] = filepath.Join(p.dataDir, ".secrets", "mcp", "public.pem")
	if proctest := p.appBin("proctest"); fileExists(proctest) {
		merged["PROCTEST_BINARY"] = proctest
	}
	if mode == nativeModeLocal {
		merged["SPARTASK_BASE_DOMAIN"] = "localhost"
		merged["SPARTASK_WEB_BASE_URL"] = nativePublicURL(env)
		merged["SPARTASK_REQUIRE_PUBLIC_DOMAIN"] = "false"
	} else {
		domain := strings.TrimSpace(env.Get("SPARTASK_DOMAIN"))
		merged["SPARTASK_BASE_DOMAIN"] = domain
		merged["SPARTASK_WEB_BASE_URL"] = "https://" + domain
		merged["SPARTASK_REQUIRE_PUBLIC_DOMAIN"] = "true"
	}

	out := make([]string, 0, len(merged))
	for k, v := range merged {
		out = append(out, k+"="+v)
	}
	return out
}

// nativeEndpoint describes the normalized public endpoint registered during activation.
type nativeEndpoint struct {
	Mode    string // nativeModeServer or nativeModeLocal
	Scheme  string // "https" or "http"
	Host    string // hostname without port (e.g. "spartask.firma.com.tr" or "localhost")
	Port    int    // 443 for https server, or explicit port for http localhost (default 80)
	Address string // canonical URL without trailing slash
}

// parseNativeEndpoint parses a registered on-prem BaseURL. It accepts:
//   - https://<public-or-internal-domain> (no port, no path) -> nativeModeServer
//   - http://localhost[:<port>] (no path) -> nativeModeLocal
func parseNativeEndpoint(raw string) (nativeEndpoint, error) {
	u, err := url.Parse(strings.TrimRight(strings.TrimSpace(raw), "/"))
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Path != "" && u.Path != "/") {
		return nativeEndpoint{}, fmt.Errorf("invalid registered address %q", raw)
	}
	host := strings.ToLower(u.Hostname())
	switch u.Scheme {
	case "https":
		if u.Port() != "" || !domainPattern.MatchString(host) {
			return nativeEndpoint{}, fmt.Errorf("registered address %q must be an https domain without port or path", raw)
		}
		return nativeEndpoint{
			Mode:    nativeModeServer,
			Scheme:  "https",
			Host:    host,
			Port:    443,
			Address: "https://" + host,
		}, nil
	case "http":
		if host != "localhost" && host != "127.0.0.1" {
			return nativeEndpoint{}, fmt.Errorf("http is allowed only for localhost (got %q)", raw)
		}
		port := 80
		if p := u.Port(); p != "" {
			n, convErr := strconv.Atoi(p)
			if convErr != nil || n < 1 || n > 65535 {
				return nativeEndpoint{}, fmt.Errorf("invalid port in address %q", raw)
			}
			port = n
		}
		addr := "http://" + host
		if port != 80 {
			addr = fmt.Sprintf("http://%s:%d", host, port)
		}
		return nativeEndpoint{
			Mode:    nativeModeLocal,
			Scheme:  "http",
			Host:    host,
			Port:    port,
			Address: addr,
		}, nil
	default:
		return nativeEndpoint{}, fmt.Errorf("registered address %q must use https (or http for localhost)", raw)
	}
}

// renderNativeCaddyfile produces a Caddyfile for Windows Server native mode.
func renderNativeCaddyfile(p nativePaths, env *envFile) (string, error) {
	sites := strings.TrimSpace(env.Get("SPARTASK_SITES"))
	if sites == "" {
		sites = strings.TrimSpace(env.Get("SPARTASK_DOMAIN"))
	}
	if sites == "" {
		return "", errors.New("SPARTASK_DOMAIN is empty; cannot generate Caddyfile")
	}
	trustedProxies := envOr(env, "CADDY_TRUSTED_PROXIES", "private_ranges")
	tlsDirective := strings.TrimSpace(env.Get("SPARTASK_TLS"))
	switch {
	case tlsDirective == tlsInternal:
		// Caddy internal CA.
	case strings.Contains(tlsDirective, "@"):
		// Let's Encrypt ACME e-mail.
	default:
		certPath := filepath.ToSlash(filepath.Join(p.certsDir(), "cert.pem"))
		keyPath := filepath.ToSlash(filepath.Join(p.certsDir(), "key.pem"))
		tlsDirective = fmt.Sprintf("%q %q", certPath, keyPath)
	}
	apiPort := nativeAPIPort(env)
	var b strings.Builder
	b.WriteString("# Generated by spartaskctl for native Windows Server mode.\n")
	b.WriteString("{\n")
	b.WriteString("\tservers {\n")
	b.WriteString("\t\ttrusted_proxies static " + trustedProxies + "\n")
	b.WriteString("\t\tclient_ip_headers CF-Connecting-IP X-Forwarded-For\n")
	b.WriteString("\t}\n")
	b.WriteString("}\n\n")
	b.WriteString(sites + " {\n")
	b.WriteString("\ttls " + tlsDirective + "\n")
	b.WriteString("\tencode zstd gzip\n\n")
	b.WriteString("\trequest_body {\n")
	b.WriteString("\t\tmax_size 100MB\n")
	b.WriteString("\t}\n\n")
	b.WriteString("\theader {\n")
	b.WriteString("\t\tStrict-Transport-Security \"max-age=31536000; includeSubDomains\"\n")
	b.WriteString("\t\tX-Content-Type-Options \"nosniff\"\n")
	b.WriteString("\t\tReferrer-Policy \"strict-origin-when-cross-origin\"\n")
	b.WriteString("\t\t-Server\n")
	b.WriteString("\t}\n\n")
	b.WriteString(fmt.Sprintf("\treverse_proxy 127.0.0.1:%d\n", apiPort))
	b.WriteString("}\n")
	return b.String(), nil
}

func fileExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}
