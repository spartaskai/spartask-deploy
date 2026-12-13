package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// The built-in customer database: a PostgreSQL server of its own that gives the installation's
// first company a database right away, without setting up an external one. It is off unless the
// operator chooses it (install -customer-db, the Windows setup's check box, or customer-db enable).
// Companies opened later never get a database automatically (SPARTASK_MANAGED_DB_ON_SIGNUP=false).
const (
	customerDBComposeFile    = "compose.customer-db.yml"
	defaultCustomerDBSubnet  = "172.30.13.0/24"
	customerDBContainerPort  = 5432
	customerDBPasswordLength = 24
)

// customerDBGrant is one entry of SPARTASK_EGRESS_PRIVATE_GRANTS (the API's outbound.PrivateGrant).
type customerDBGrant struct {
	Tenant string   `json:"tenant"`
	Host   string   `json:"host"`
	Port   int      `json:"port"`
	CIDRs  []string `json:"cidrs"`
}

// enableCustomerDBEnv turns the built-in customer database on in a Docker installation's .env:
// its compose file, its administrator password (kept when set), its backup and the egress grant
// that lets companies reach customer-db:5432. Repeating it changes nothing. It leaves
// SPARTASK_MANAGED_DB_ON_SIGNUP as it is: false from the template on-premise, and spartask.ai keeps
// its own setting.
func enableCustomerDBEnv(env *envFile) error {
	env.Set("COMPOSE_FILE", withComposeFile(env.Get("COMPOSE_FILE"), customerDBComposeFile))
	if err := ensureCustomerDBPassword(env); err != nil {
		return err
	}
	env.Set("CUSTOMER_DB_BACKUP", "true")
	grants, err := withCustomerDBGrant(env.Get("SPARTASK_EGRESS_PRIVATE_GRANTS"), envOr(env, "CUSTOMER_DB_SUBNET", defaultCustomerDBSubnet))
	if err != nil {
		return err
	}
	env.Set("SPARTASK_EGRESS_PRIVATE_GRANTS", grants)
	return nil
}

// disableCustomerDBEnv takes the built-in customer database out of a Docker installation's stack;
// its data directory (data/customer-postgres) and password stay.
func disableCustomerDBEnv(env *envFile) {
	env.Set("COMPOSE_FILE", withoutComposeFile(env.Get("COMPOSE_FILE"), customerDBComposeFile))
	env.Set("CUSTOMER_DB_BACKUP", "false")
}

// enableNativeCustomerDBEnv turns the second PostgreSQL server of a Windows Native installation on.
func enableNativeCustomerDBEnv(env *envFile) error {
	env.Set("SPARTASK_CUSTOMER_DB_ENABLED", "true")
	if strings.TrimSpace(env.Get("SPARTASK_CUSTOMER_PG_PORT")) == "" {
		env.Set("SPARTASK_CUSTOMER_PG_PORT", strconv.Itoa(defaultNativeCustomerPGPort))
	}
	if err := ensureCustomerDBPassword(env); err != nil {
		return err
	}
	env.Set("CUSTOMER_DB_BACKUP", "true")
	env.Set("SPARTASK_MANAGED_DB_ON_SIGNUP", "false")
	return nil
}

// disableNativeCustomerDBEnv stops starting the second PostgreSQL server; data\customer-postgres stays.
func disableNativeCustomerDBEnv(env *envFile) {
	env.Set("SPARTASK_CUSTOMER_DB_ENABLED", "false")
	env.Set("CUSTOMER_DB_BACKUP", "false")
}

// ensureCustomerDBPassword generates the administrator password once; an existing one is kept, as
// the server's data directory was initialized with it.
func ensureCustomerDBPassword(env *envFile) error {
	if strings.TrimSpace(env.Get("CUSTOMER_DB_PASSWORD")) != "" {
		return nil
	}
	password, err := randomHex(customerDBPasswordLength)
	if err != nil {
		return fmt.Errorf("generate CUSTOMER_DB_PASSWORD: %w", err)
	}
	env.Set("CUSTOMER_DB_PASSWORD", password)
	return nil
}

func composeFiles(value string) []string {
	var files []string
	for _, f := range strings.Split(value, ":") {
		if f = strings.TrimSpace(f); f != "" {
			files = append(files, f)
		}
	}
	return files
}

func withComposeFile(value, file string) string {
	files := composeFiles(value)
	for _, f := range files {
		if f == file {
			return strings.Join(files, ":")
		}
	}
	if len(files) == 0 {
		files = []string{"compose.yml"}
	}
	return strings.Join(append(files, file), ":")
}

func withoutComposeFile(value, file string) string {
	var kept []string
	for _, f := range composeFiles(value) {
		if f != file {
			kept = append(kept, f)
		}
	}
	return strings.Join(kept, ":")
}

// withCustomerDBGrant adds the grant for customer-db:5432 to the JSON list, keeping every other
// entry as it is.
func withCustomerDBGrant(raw, subnet string) (string, error) {
	var grants []customerDBGrant
	if strings.TrimSpace(raw) != "" {
		decoder := json.NewDecoder(strings.NewReader(raw))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&grants); err != nil {
			return "", fmt.Errorf("SPARTASK_EGRESS_PRIVATE_GRANTS: %w", err)
		}
	}
	for _, g := range grants {
		if g.Tenant == "*" && g.Host == customerDBService && g.Port == customerDBContainerPort {
			return strings.TrimSpace(raw), nil
		}
	}
	grants = append(grants, customerDBGrant{Tenant: "*", Host: customerDBService, Port: customerDBContainerPort, CIDRs: []string{subnet}})
	encoded, err := json.Marshal(grants)
	if err != nil {
		return "", fmt.Errorf("encode SPARTASK_EGRESS_PRIVATE_GRANTS: %w", err)
	}
	return string(encoded), nil
}

// companyCreateArgs are spartask-admin's arguments for the installation's first company; with the
// built-in customer database it gets that database as its default data source.
func companyCreateArgs(c *companyState, withManagedDB bool) []string {
	args := []string{"company", "create", "-id", c.ID, "-name", c.Name, "-admin-email", c.AdminEmail, "-admin-name", c.AdminName}
	if withManagedDB {
		args = append(args, "-with-managed-db")
	}
	return args
}

// exitCompanyCreatedManagedDBPending is spartask-admin company create's exit code when the company
// was created but its built-in customer database could not be attached.
const exitCompanyCreatedManagedDBPending = 3

func companyCreatedWithoutManagedDB(err error) bool {
	var exitErr *exec.ExitError
	return errors.As(err, &exitErr) && exitErr.ExitCode() == exitCompanyCreatedManagedDBPending
}

// ensureManagedDBArgs are spartask-admin's arguments that give a company (empty: the
// installation's only company) the built-in customer database; repeating them changes nothing.
func ensureManagedDBArgs(company string) []string {
	args := []string{"company", "ensure-managed-db"}
	if company != "" {
		args = append(args, "-id", company)
	}
	return args
}

const customerDBUsage = "usage: spartaskctl customer-db status | enable [-company ID] | disable [-yes]"

// runCustomerDB answers spartaskctl customer-db status|enable|disable on Docker and Windows Native
// installations.
func runCustomerDB(ctx context.Context, s stack, native bool, args []string) error {
	if len(args) == 0 {
		return errors.New(customerDBUsage)
	}
	fset := flag.NewFlagSet("customer-db "+args[0], flag.ContinueOnError)
	company := fset.String("company", "", "company to give the built-in customer database (default: the installation's first company)")
	yes := fset.Bool("yes", false, "do not ask for confirmation")
	if err := fset.Parse(args[1:]); err != nil {
		return err
	}
	if fset.NArg() != 0 {
		return errors.New(customerDBUsage)
	}
	env, err := loadInstalledEnv(s)
	if err != nil {
		return err
	}
	switch args[0] {
	case "status":
		if native {
			return nativeCustomerDBStatus(ctx, s, env)
		}
		return dockerCustomerDBStatus(ctx, s, env)
	case "enable":
		if native {
			return nativeCustomerDBEnable(ctx, s, env, *company)
		}
		return dockerCustomerDBEnable(ctx, s, env, *company)
	case "disable":
		if !*yes {
			ok, err := newPrompter(false).confirm("Stop the built-in customer database? Companies whose default data source is it cannot run their processes until it is enabled again (its data is kept)", false)
			if err != nil {
				return err
			}
			if !ok {
				return errors.New("customer-db disable cancelled")
			}
		}
		if native {
			return nativeCustomerDBDisable(ctx, s, env)
		}
		return dockerCustomerDBDisable(ctx, s, env)
	}
	return errors.New(customerDBUsage)
}

// customerDBCompany is the company enable attaches the database to: -company, or the
// installation's first company (SPARTASK_ROOT_TENANT). Empty when neither is known.
func customerDBCompany(env *envFile, company string) string {
	if company = strings.TrimSpace(company); company != "" {
		return company
	}
	return strings.TrimSpace(env.Get("SPARTASK_ROOT_TENANT"))
}

func dockerCustomerDBStatus(ctx context.Context, s stack, env *envFile) error {
	enabled, err := s.hasService(ctx, customerDBService)
	if err != nil {
		return err
	}
	if !enabled {
		fmt.Println("Customer DB: disabled (enable with `spartaskctl customer-db enable`)")
		return nil
	}
	state, err := s.composeOutput(ctx, "ps", "--format", "{{.State}} {{.Health}}", customerDBService)
	if err != nil {
		return err
	}
	if strings.TrimSpace(state) == "" {
		state = "not running"
	}
	fmt.Printf("Customer DB: %s (%s:%d on network customer %s)\n", strings.TrimSpace(state), customerDBService, customerDBContainerPort, envOr(env, "CUSTOMER_DB_SUBNET", defaultCustomerDBSubnet))
	printCustomerDBCommon(env, s.path("data", "customer-postgres"))
	return nil
}

func dockerCustomerDBEnable(ctx context.Context, s stack, env *envFile, company string) error {
	if err := enableCustomerDBEnv(env); err != nil {
		return err
	}
	if err := env.Save(s.path(".env")); err != nil {
		return err
	}
	fmt.Println("Starting the built-in customer database...")
	if err := s.compose(ctx, "up", "-d", "--wait", customerDBService); err != nil {
		return err
	}
	// The app containers join its network and the api gets its administrator connection.
	if err := s.compose(ctx, "up", "-d", "api", "worker", "scheduler"); err != nil {
		return err
	}
	if err := s.waitHealthy(ctx, "api", 3*time.Minute); err != nil {
		return err
	}
	// Without -company and a recorded first company, spartask-admin picks the installation's only company.
	id := customerDBCompany(env, company)
	args := append([]string{"exec", "-T", "api", "/app/bin/spartask-admin"}, ensureManagedDBArgs(id)...)
	if err := s.composeStream(ctx, nil, os.Stdout, args...); err != nil {
		return fmt.Errorf("give the company the built-in customer database (choose one with -company <id>): %w", err)
	}
	return nil
}

func dockerCustomerDBDisable(ctx context.Context, s stack, env *envFile) error {
	enabled, err := s.hasService(ctx, customerDBService)
	if err != nil {
		return err
	}
	if enabled {
		if err := s.compose(ctx, "stop", customerDBService); err != nil {
			return err
		}
	}
	disableCustomerDBEnv(env)
	if err := env.Save(s.path(".env")); err != nil {
		return err
	}
	// Recreates the app containers without its network and connection; the stopped container
	// leaves the stack, data/customer-postgres stays.
	if err := s.compose(ctx, "up", "-d", "--remove-orphans"); err != nil {
		return err
	}
	fmt.Println("Built-in customer database disabled; its data stays in data/customer-postgres.")
	return nil
}

func nativeCustomerDBStatus(ctx context.Context, s stack, env *envFile) error {
	if !nativeCustomerDBEnabled(env) {
		fmt.Println("Customer DB: disabled (enable with `spartaskctl customer-db enable`)")
		return nil
	}
	p, err := resolveNativePaths(s, env)
	if err != nil {
		return err
	}
	state := "not ready"
	if isNativePostgresReady(ctx, p, customerPGSpec(p, env)) {
		state = "ready"
	}
	fmt.Printf("Customer DB: %s (PostgreSQL on 127.0.0.1:%d)\n", state, nativeCustomerPGPort(env))
	printCustomerDBCommon(env, p.customerPGDataDir())
	return nil
}

func nativeCustomerDBEnable(ctx context.Context, s stack, env *envFile, company string) error {
	p, err := resolveNativePaths(s, env)
	if err != nil {
		return err
	}
	if !nativeCustomerDBEnabled(env) {
		port := nativeCustomerPGPort(env)
		if port == nativePGPort(env) || port == nativeNATSPort(env) || port == nativeAPIPort(env) {
			return fmt.Errorf("SPARTASK_CUSTOMER_PG_PORT %d is used by SparTask itself", port)
		}
		if err := checkPortFree(fmt.Sprintf("127.0.0.1:%d", port)); err != nil {
			return err
		}
	}
	if err := enableNativeCustomerDBEnv(env); err != nil {
		return err
	}
	if err := saveNativeEnv(ctx, s.path(".env"), env); err != nil {
		return err
	}
	fmt.Println("Restarting SparTask with the built-in customer database...")
	if err := nativeRestart(ctx, s); err != nil {
		return err
	}
	// Without -company and a recorded first company, spartask-admin picks the installation's only company.
	id := customerDBCompany(env, company)
	cmd := exec.CommandContext(ctx, p.appBin("spartask-admin"), ensureManagedDBArgs(id)...)
	cmd.Dir = p.dataDir
	cmd.Env = nativeAppEnvFor(p, env, nativeProcAdmin)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	configureChildProcess(cmd)
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("give the company the built-in customer database (choose one with -company <id>): %w", err)
	}
	return nil
}

func nativeCustomerDBDisable(ctx context.Context, s stack, env *envFile) error {
	disableNativeCustomerDBEnv(env)
	if err := saveNativeEnv(ctx, s.path(".env"), env); err != nil {
		return err
	}
	if err := nativeRestart(ctx, s); err != nil {
		return err
	}
	fmt.Println(`Built-in customer database disabled; its data stays in data\customer-postgres.`)
	return nil
}

func printCustomerDBCommon(env *envFile, dataDir string) {
	backup := "off"
	if customerDBBackupEnabled(env) {
		backup = "on"
	}
	fmt.Printf("  Backup:   %s (CUSTOMER_DB_BACKUP)\n", backup)
	size, err := directorySize(dataDir)
	if err != nil {
		fmt.Printf("  Disk:     unknown (%v)\n", err)
		return
	}
	fmt.Printf("  Disk:     %.1f MiB in %s\n", float64(size)/(1<<20), dataDir)
}

// directorySize sums the sizes of the regular files under dir.
func directorySize(dir string) (int64, error) {
	var total int64
	err := filepath.WalkDir(dir, func(_ string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.Type().IsRegular() {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		total += info.Size()
		return nil
	})
	return total, err
}
