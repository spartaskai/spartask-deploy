package main

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
)

const (
	runtimeNative     = "native"
	nativeModeServer  = "server"
	nativeModeLocal   = "local"
	nativeModeAuto    = "auto"
	nativeServiceName = "SparTask"

	defaultNativePGPort         = 54329
	defaultNativeCustomerPGPort = 54330
	defaultNativeNATSPort       = 42229
	defaultNativeLocalAPIPort   = 8080
	defaultNativeServerAPIPort  = 18080
	defaultNativeLicenseServer  = "https://accounts.spartask.ai"
	nativeInstallURLMarker      = "install-url.txt"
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

func (p nativePaths) pgDataDir() string { return filepath.Join(p.dataDir, "data", "postgres") }
func (p nativePaths) customerPGDataDir() string {
	return filepath.Join(p.dataDir, "data", "customer-postgres")
}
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
	switch strings.ToLower(strings.TrimSpace(env.Get("SPARTASK_NATIVE_MODE"))) {
	case nativeModeLocal:
		return nativeModeLocal
	case nativeModeAuto:
		return nativeModeAuto
	default:
		return nativeModeServer
	}
}

func nativeLocalLAN(env *envFile) bool {
	return strings.EqualFold(strings.TrimSpace(env.Get("SPARTASK_LOCAL_LAN")), "true")
}

// isVirtualOrTunnelInterface filters out Hyper-V, WSL, Docker, VM and VPN tunnel adapters so
// LAN QR codes never advertise unreachable 172.x / tunnel addresses ahead of the real Wi-Fi/Ethernet IP.
func isVirtualOrTunnelInterface(name string) bool {
	n := strings.ToLower(strings.TrimSpace(name))
	if n == "" {
		return false
	}
	for _, marker := range []string{
		"vethernet", "hyper-v", "wsl",
		"docker", "podman", "veth", "br-", "cni", "flannel", "kube",
		"vmware", "vmnet", "virtualbox", "vbox", "virbr",
		"tailscale", "wireguard", "zerotier", "openvpn", "wintun", "nordlynx", "proton", "anyconnect", "forti",
		"utun", "teredo", "isatap", "loopback",
	} {
		if strings.Contains(n, marker) {
			return true
		}
	}
	for _, prefix := range []string{"wg", "tun", "tap", "zt", "ts"} {
		if n == prefix || (strings.HasPrefix(n, prefix) && len(n) > len(prefix) && n[len(prefix)] >= '0' && n[len(prefix)] <= '9') {
			return true
		}
	}
	return false
}

// privateIPv4Priority prefers typical office/home LAN subnets (192.168/16, 10/8) over 172.16/12
// which is frequently used by container and VM bridges.
func privateIPv4Priority(ip string) int {
	switch {
	case strings.HasPrefix(ip, "192.168."):
		return 0
	case strings.HasPrefix(ip, "10."):
		return 1
	default:
		return 2
	}
}

// detectPrivateLANIPv4s returns non-loopback private IPv4 addresses on active physical network
// interfaces (e.g. 192.168.1.25), filtering out Hyper-V/WSL/Docker/VPN virtual adapters and
// ordering typical office LAN subnets first.
func detectPrivateLANIPv4s() []string {
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil
	}
	var ips []string
	seen := map[string]bool{}
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 || iface.Flags&net.FlagPointToPoint != 0 {
			continue
		}
		if isVirtualOrTunnelInterface(iface.Name) {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, addr := range addrs {
			var ip net.IP
			switch v := addr.(type) {
			case *net.IPNet:
				ip = v.IP
			case *net.IPAddr:
				ip = v.IP
			}
			if ip == nil {
				continue
			}
			v4 := ip.To4()
			if v4 == nil || v4.IsLoopback() || v4.IsLinkLocalUnicast() || !v4.IsPrivate() {
				continue
			}
			s := v4.String()
			if !seen[s] {
				seen[s] = true
				ips = append(ips, s)
			}
		}
	}
	sort.Slice(ips, func(i, j int) bool {
		pi, pj := privateIPv4Priority(ips[i]), privateIPv4Priority(ips[j])
		if pi != pj {
			return pi < pj
		}
		return ips[i] < ips[j]
	})
	return ips
}

func nativeLANURLs(env *envFile) []string {
	if nativeMode(env) != nativeModeLocal || !nativeLocalLAN(env) {
		return nil
	}
	port := nativeAPIPort(env)
	ips := detectPrivateLANIPv4s()
	urls := make([]string, 0, len(ips))
	for _, ip := range ips {
		if port == 80 {
			urls = append(urls, "http://"+ip)
		} else {
			urls = append(urls, fmt.Sprintf("http://%s:%d", ip, port))
		}
	}
	return urls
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

// nativeCustomerPGPort is the 127.0.0.1 port of the built-in customer PostgreSQL server.
func nativeCustomerPGPort(env *envFile) int {
	return nativeIntSetting(env, "SPARTASK_CUSTOMER_PG_PORT", defaultNativeCustomerPGPort)
}

// nativeCustomerDBEnabled reports whether the installation runs the built-in customer database
// (a second PostgreSQL server; off unless chosen at install or with spartaskctl customer-db enable).
func nativeCustomerDBEnabled(env *envFile) bool {
	return strings.TrimSpace(env.Get("SPARTASK_CUSTOMER_DB_ENABLED")) == "true"
}

// nativeCustomerDatabaseURL is the administrator connection to the built-in customer database.
func nativeCustomerDatabaseURL(env *envFile) string {
	user := url.UserPassword(envOr(env, "CUSTOMER_DB_ADMIN_USER", defaultCustomerDBAdminUser), env.Get("CUSTOMER_DB_PASSWORD"))
	dbName := envOr(env, "CUSTOMER_DB_ADMIN_DB", defaultCustomerDBAdminDB)
	return fmt.Sprintf("postgres://%s@127.0.0.1:%d/%s?sslmode=disable", user.String(), nativeCustomerPGPort(env), dbName)
}

// nativePGSpec is one PostgreSQL server of a native installation: the platform database, or the
// built-in customer database. Each has its own data directory, port, superuser and logs.
type nativePGSpec struct {
	label    string // for messages
	logName  string // postgres.log, customer-postgres.log
	ctlLog   string // pg_ctl.log, customer-pg_ctl.log
	dataDir  string
	port     int
	user     string
	password string
	database string
	pwFile   string // temporary initdb password file name under data/
}

func platformPGSpec(p nativePaths, env *envFile) nativePGSpec {
	return nativePGSpec{label: "PostgreSQL", logName: "postgres", ctlLog: "pg_ctl", dataDir: p.pgDataDir(),
		port: nativePGPort(env), user: envOr(env, "DB_USER", "spartask"), password: env.Get("DB_PASSWORD"),
		database: envOr(env, "DB_NAME", "spartask"), pwFile: ".pg-init-pw.tmp"}
}

func customerPGSpec(p nativePaths, env *envFile) nativePGSpec {
	return nativePGSpec{label: "customer PostgreSQL", logName: "customer-postgres", ctlLog: "customer-pg_ctl",
		dataDir: p.customerPGDataDir(), port: nativeCustomerPGPort(env),
		user:     envOr(env, "CUSTOMER_DB_ADMIN_USER", defaultCustomerDBAdminUser),
		password: env.Get("CUSTOMER_DB_PASSWORD"),
		database: envOr(env, "CUSTOMER_DB_ADMIN_DB", defaultCustomerDBAdminDB), pwFile: ".customer-pg-init-pw.tmp"}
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

// nativeAppEnvMap builds the environment passed to native SparTask child binaries (api, worker,
// scheduler, migrate, spartask-admin). Derived values override .env entries, mirroring
// compose.yml's x-app-environment section.
func nativeAppEnvMap(p nativePaths, env *envFile) map[string]string {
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
	listenHost := "127.0.0.1"
	if mode == nativeModeLocal && nativeLocalLAN(env) {
		listenHost = "0.0.0.0"
		if lanURLs := nativeLANURLs(env); len(lanURLs) > 0 {
			merged["SPARTASK_LAN_ADDRESSES"] = strings.Join(lanURLs, ",")
		}
	} else {
		delete(merged, "SPARTASK_LAN_ADDRESSES")
	}
	merged["SPARTASK_LISTEN_ADDR"] = fmt.Sprintf("%s:%d", listenHost, apiPort)
	merged["SPARTASK_DEPLOYMENT_MODE"] = "onprem"
	if strings.TrimSpace(env.Get("SPARTASK_SETUP_TOKEN")) != "" {
		merged["SPARTASK_ENV_FILE"] = filepath.Join(p.dataDir, ".env")
	}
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
	// The built-in customer database's administrator password and loopback port reach no child as
	// such, also while it is disabled (its data directory keeps the password); with it enabled the
	// processes that need the server get what they need by role (nativeAppEnvFor). Without it,
	// managed database settings an operator wrote in .env for an external server pass through as
	// before.
	for _, key := range nativeCustomerDBKeys {
		delete(merged, key)
	}
	if nativeCustomerDBEnabled(env) {
		for _, key := range nativeManagedDBKeys {
			delete(merged, key)
		}
	}
	return merged
}

// nativeCustomerDBKeys belong to the built-in customer database only and are never inherited.
var nativeCustomerDBKeys = []string{
	"CUSTOMER_DB_PASSWORD",
	"SPARTASK_MANAGED_DB_LOOPBACK_PORT",
}

// nativeManagedDBKeys are the managed database connection settings; with the built-in customer
// database they are handed to child processes by role only.
var nativeManagedDBKeys = []string{
	"SPARTASK_MANAGED_DB_URL",
	"SPARTASK_MANAGED_DB_HOST",
	"SPARTASK_MANAGED_DB_PORT",
	"SPARTASK_MANAGED_DB_SSLMODE",
}

// Child processes of a native installation, as nativeAppEnvFor tells them apart.
const (
	nativeProcAPI       = "api"
	nativeProcWorker    = "worker"
	nativeProcScheduler = "scheduler"
	nativeProcMigrate   = "migrate"
	nativeProcAdmin     = "spartask-admin"
)

// nativeAppEnv is the environment shared by every native child process, without the built-in
// customer database settings.
func nativeAppEnv(p nativePaths, env *envFile) []string {
	return envMapToSlice(nativeAppEnvMap(p, env))
}

// nativeAppEnvFor is the environment of one child process. With the built-in customer database
// the api and spartask-admin get its administrator connection (they open company databases), the
// worker only the loopback port its data source connections may reach, and the scheduler and
// migrations nothing of it. Companies created after setup never get a database automatically
// (SPARTASK_MANAGED_DB_ON_SIGNUP=false).
func nativeAppEnvFor(p nativePaths, env *envFile, process string) []string {
	merged := nativeAppEnvMap(p, env)
	if nativeCustomerDBEnabled(env) {
		port := strconv.Itoa(nativeCustomerPGPort(env))
		switch process {
		case nativeProcAPI, nativeProcAdmin:
			merged["SPARTASK_MANAGED_DB_URL"] = nativeCustomerDatabaseURL(env)
			merged["SPARTASK_MANAGED_DB_HOST"] = "127.0.0.1"
			merged["SPARTASK_MANAGED_DB_PORT"] = port
			merged["SPARTASK_MANAGED_DB_SSLMODE"] = "disable"
			merged["SPARTASK_MANAGED_DB_LOOPBACK_PORT"] = port
			merged["SPARTASK_MANAGED_DB_ON_SIGNUP"] = "false"
		case nativeProcWorker:
			merged["SPARTASK_MANAGED_DB_LOOPBACK_PORT"] = port
		}
	}
	return envMapToSlice(merged)
}

func envMapToSlice(merged map[string]string) []string {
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
