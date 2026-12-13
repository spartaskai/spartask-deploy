package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

// The built-in customer database (compose.customer-db.yml, or the second PostgreSQL server of a
// Windows Native installation) holds one database and one login role per company that has it
// (sptk_<company>). With CUSTOMER_DB_BACKUP=true a backup adds:
//
//	customer-db-roles.sql   the company roles (sptk_*, live demo guests sptk_sbx_* left out) with
//	                        their password hashes, as idempotent SQL
//	customer-db.tar.gz      manifest.json and pg_dump -Fc of every company database (<name>.dump)
//
// Both are encrypted like the rest of the backup (.enc). A backup without them (older backups,
// installations without the built-in customer database) restores as before.
const (
	customerDBRolesFile   = "customer-db-roles.sql"
	customerDBArchiveFile = "customer-db.tar.gz"
	customerDBManifest    = "manifest.json"

	defaultCustomerDBAdminUser = "spartask_customers"
	defaultCustomerDBAdminDB   = "spartask_customers"
)

// customerDBNamePattern matches the company databases and roles the platform creates
// (domain.ManagedDatabaseFor); sandboxes of the live demo start with sptk_sbx_ and are throwaway.
var customerDBNamePattern = regexp.MustCompile(`^sptk_[a-z0-9_]{1,58}$`)

func isCustomerDBName(name string) bool {
	return customerDBNamePattern.MatchString(name) && !strings.HasPrefix(name, "sptk_sbx_")
}

// pgTool runs a PostgreSQL client tool (psql, pg_dump, pg_dumpall, pg_restore) against the
// customer database server as its administrator; the caller adds connection and user options.
type pgTool func(ctx context.Context, stdin io.Reader, stdout io.Writer, tool string, args ...string) error

// customerDBBackup backs up and restores the company databases of the customer database server.
type customerDBBackup struct {
	run     pgTool
	admin   string
	adminDB string
}

func newCustomerDBBackup(env *envFile, run pgTool) customerDBBackup {
	return customerDBBackup{run: run,
		admin:   customerDBAdminUser(env),
		adminDB: envOr(env, "CUSTOMER_DB_ADMIN_DB", defaultCustomerDBAdminDB)}
}

// customerDBManifestEntry is one company database of customer-db.tar.gz.
type customerDBManifestEntry struct {
	Database string `json:"database"`
	Owner    string `json:"owner"`
}

// customerDBBackupEnabled reports whether CUSTOMER_DB_BACKUP turns the customer database backup on.
func customerDBBackupEnabled(env *envFile) bool {
	return strings.TrimSpace(env.Get("CUSTOMER_DB_BACKUP")) == "true"
}

// backupHasCustomerDB reports whether the backup directory carries the customer database.
func backupHasCustomerDB(dir string) bool {
	return backupFileExists(dir, customerDBRolesFile) && backupFileExists(dir, customerDBArchiveFile)
}

func backupFileExists(dir, name string) bool {
	for _, candidate := range []string{name + encSuffix, name} {
		if _, err := os.Stat(filepath.Join(dir, candidate)); err == nil {
			return true
		}
	}
	return false
}

// backup writes customer-db-roles.sql and customer-db.tar.gz into dir.
func (c customerDBBackup) backup(ctx context.Context, dir string, key []byte) error {
	var dumped bytes.Buffer
	if err := c.run(ctx, nil, &dumped, "pg_dumpall", "--roles-only", "-l", c.adminDB); err != nil {
		return fmt.Errorf("dump customer database roles: %w", err)
	}
	roles, err := filterCustomerDBRoles(&dumped, c.admin)
	if err != nil {
		return fmt.Errorf("read customer database roles: %w", err)
	}
	if err := writeBackupFile(filepath.Join(dir, customerDBRolesFile), key, func(w io.Writer) error {
		_, err := w.Write(roles)
		return err
	}); err != nil {
		return err
	}

	databases, err := c.listDatabases(ctx)
	if err != nil {
		return err
	}
	staging, err := os.MkdirTemp(dir, ".customer-db-")
	if err != nil {
		return fmt.Errorf("create customer database staging directory: %w", err)
	}
	defer func() {
		if rmErr := os.RemoveAll(staging); rmErr != nil {
			fmt.Fprintf(os.Stderr, "warning: remove %s: %v\n", staging, rmErr)
		}
	}()
	manifest := make([]customerDBManifestEntry, 0, len(databases))
	for _, name := range databases {
		if err := streamToFile(filepath.Join(staging, name+".dump"), func(w io.Writer) error {
			return c.run(ctx, nil, w, "pg_dump", "-d", name, "-Fc")
		}); err != nil {
			return fmt.Errorf("dump customer database %s: %w", name, err)
		}
		// A company database and its role share the name (domain.ManagedDatabaseFor).
		manifest = append(manifest, customerDBManifestEntry{Database: name, Owner: name})
	}
	encoded, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return fmt.Errorf("encode customer database manifest: %w", err)
	}
	if err := os.WriteFile(filepath.Join(staging, customerDBManifest), encoded, 0o600); err != nil {
		return fmt.Errorf("write customer database manifest: %w", err)
	}
	return writeBackupFile(filepath.Join(dir, customerDBArchiveFile), key, func(w io.Writer) error {
		return writeTar(w, staging, []string{"."})
	})
}

// listDatabases returns the company databases of the server, live demo guests left out.
func (c customerDBBackup) listDatabases(ctx context.Context) ([]string, error) {
	var out bytes.Buffer
	query := `SELECT datname FROM pg_database WHERE datname LIKE 'sptk\_%' AND datname NOT LIKE 'sptk\_sbx\_%' ORDER BY datname`
	if err := c.run(ctx, nil, &out, "psql", "-v", "ON_ERROR_STOP=1", "-d", c.adminDB, "-At", "-c", query); err != nil {
		return nil, fmt.Errorf("list customer databases: %w", err)
	}
	var names []string
	for _, line := range strings.Split(out.String(), "\n") {
		name := strings.TrimSpace(line)
		if name == "" {
			continue
		}
		if !isCustomerDBName(name) {
			continue
		}
		names = append(names, name)
	}
	return names, nil
}

var (
	createRoleLine = regexp.MustCompile(`^CREATE ROLE ([a-z0-9_]+);$`)
	alterRoleLine  = regexp.MustCompile(`^ALTER ROLE ([a-z0-9_]+) WITH .*;$`)
)

// filterCustomerDBRoles keeps the company roles of pg_dumpall --roles-only output (never the
// administrator, never live demo guests) and makes their creation idempotent: a role that exists
// is kept and gets the backed up attributes and password hash, so it matches the password stored
// in the company's data source.
func filterCustomerDBRoles(r io.Reader, admin string) ([]byte, error) {
	var out bytes.Buffer
	out.WriteString("-- SparTask built-in customer database: company roles\n")
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 64*1024), 1024*1024)
	for scanner.Scan() {
		line := strings.TrimRight(scanner.Text(), "\r")
		if m := createRoleLine.FindStringSubmatch(line); m != nil {
			if m[1] == admin || !isCustomerDBName(m[1]) {
				continue
			}
			// m[1] passed isCustomerDBName (sptk_[a-z0-9_]): safe as a literal and an identifier.
			fmt.Fprintf(&out, "DO $spartask$ BEGIN IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = '%s') THEN CREATE ROLE %s; END IF; END $spartask$;\n", m[1], m[1])
			continue
		}
		if m := alterRoleLine.FindStringSubmatch(line); m != nil {
			if m[1] == admin || !isCustomerDBName(m[1]) {
				continue
			}
			out.WriteString(line + "\n")
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

// restore replaces the company databases listed in the backup and brings their roles back. The
// server must be running.
func (c customerDBBackup) restore(ctx context.Context, dir string, key []byte) error {
	roles, err := openBackupFile(dir, customerDBRolesFile, key)
	if err != nil {
		return fmt.Errorf("open %s: %w", customerDBRolesFile, err)
	}
	defer roles.Close()
	if err := c.run(ctx, roles, io.Discard, "psql", "-v", "ON_ERROR_STOP=1", "-q", "-d", c.adminDB, "-f", "-"); err != nil {
		return fmt.Errorf("restore customer database roles: %w", err)
	}

	staging, err := os.MkdirTemp(dir, ".customer-db-restore-")
	if err != nil {
		return fmt.Errorf("create customer database staging directory: %w", err)
	}
	defer func() {
		if rmErr := os.RemoveAll(staging); rmErr != nil {
			fmt.Fprintf(os.Stderr, "warning: remove %s: %v\n", staging, rmErr)
		}
	}()
	if err := untarBackup(dir, customerDBArchiveFile, key, staging); err != nil {
		return err
	}
	raw, err := os.ReadFile(filepath.Join(staging, customerDBManifest))
	if err != nil {
		return fmt.Errorf("read customer database manifest: %w", err)
	}
	var manifest []customerDBManifestEntry
	if err := json.Unmarshal(raw, &manifest); err != nil {
		return fmt.Errorf("decode customer database manifest: %w", err)
	}
	for _, entry := range manifest {
		if !isCustomerDBName(entry.Database) || !isCustomerDBName(entry.Owner) {
			return fmt.Errorf("customer database manifest: unexpected name %q / %q", entry.Database, entry.Owner)
		}
	}
	for _, entry := range manifest {
		if err := c.restoreDatabase(ctx, staging, entry); err != nil {
			return err
		}
		fmt.Println("Customer database restored:", entry.Database)
	}
	return nil
}

// restoreDatabase recreates one company database (WITH (FORCE) ends open connections) with the access
// the platform gives it, and loads its dump; objects keep their company role as owner.
func (c customerDBBackup) restoreDatabase(ctx context.Context, staging string, entry customerDBManifestEntry) error {
	// Names were checked against isCustomerDBName (sptk_[a-z0-9_]) before any statement is built;
	// identifiers cannot be passed as query parameters.
	db, role := `"`+entry.Database+`"`, `"`+entry.Owner+`"`
	statements := []string{
		`DROP DATABASE IF EXISTS ` + db + ` WITH (FORCE)`,
		`CREATE DATABASE ` + db,
		`REVOKE ALL ON DATABASE ` + db + ` FROM PUBLIC`,
		`GRANT CONNECT, CREATE, TEMPORARY ON DATABASE ` + db + ` TO ` + role,
	}
	args := []string{"-v", "ON_ERROR_STOP=1", "-q", "-d", c.adminDB}
	for _, statement := range statements {
		args = append(args, "-c", statement)
	}
	if err := c.run(ctx, nil, io.Discard, "psql", args...); err != nil {
		return fmt.Errorf("recreate customer database %s: %w", entry.Database, err)
	}
	dump, err := os.Open(filepath.Join(staging, entry.Database+".dump"))
	if err != nil {
		return fmt.Errorf("open dump of %s: %w", entry.Database, err)
	}
	defer dump.Close()
	if err := c.run(ctx, dump, os.Stdout, "pg_restore", "--exit-on-error", "-d", entry.Database); err != nil {
		return fmt.Errorf("restore customer database %s: %w", entry.Database, err)
	}
	return nil
}

// dockerCustomerDBTool runs the tools inside the customer-db container.
func dockerCustomerDBTool(s stack, admin string) pgTool {
	return func(ctx context.Context, stdin io.Reader, stdout io.Writer, tool string, args ...string) error {
		return s.composeStream(ctx, stdin, stdout, append([]string{"exec", "-T", customerDBService, tool, "-U", admin}, args...)...)
	}
}

// customerDBService is the compose service of the built-in customer database.
const customerDBService = "customer-db"

// errCustomerDBDisabled: the backup holds the built-in customer database but this installation
// does not run it.
var errCustomerDBDisabled = errors.New("this backup contains the built-in customer database, which is not enabled here: run `spartaskctl customer-db enable` first")

// customerDBAdminUser is the superuser of the customer database server.
func customerDBAdminUser(env *envFile) string {
	return envOr(env, "CUSTOMER_DB_ADMIN_USER", defaultCustomerDBAdminUser)
}

// nativeCustomerDBTool runs the bundled PostgreSQL tools against the Windows Native customer
// database server on 127.0.0.1 (scram-sha-256; the password goes through PGPASSWORD, never the
// command line).
func nativeCustomerDBTool(p nativePaths, env *envFile) pgTool {
	return func(ctx context.Context, stdin io.Reader, stdout io.Writer, tool string, args ...string) error {
		full := append([]string{"-h", "127.0.0.1", "-p", strconv.Itoa(nativeCustomerPGPort(env)), "-U", customerDBAdminUser(env)}, args...)
		cmd := exec.CommandContext(ctx, p.pgBin(tool), full...)
		cmd.Env = append(os.Environ(), "PGPASSWORD="+env.Get("CUSTOMER_DB_PASSWORD"))
		cmd.Stdin = stdin
		cmd.Stdout = stdout
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		configureChildProcess(cmd)
		if err := cmd.Run(); err != nil {
			return fmt.Errorf("%s: %w: %s", tool, err, strings.TrimSpace(stderr.String()))
		}
		return nil
	}
}
