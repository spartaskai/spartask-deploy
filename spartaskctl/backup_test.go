package main

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// fakeCustomerDB stands in for the customer database server's client tools.
type fakeCustomerDB struct {
	roles      string            // pg_dumpall --roles-only output
	databases  string            // psql -At listing output
	dumps      map[string]string // pg_dump output per database
	appliedSQL string            // psql -f - input
	statements []string          // psql -c statements
	restored   map[string]string // pg_restore input per database
}

func argAfter(args []string, flag string) string {
	if i := slices.Index(args, flag); i >= 0 && i+1 < len(args) {
		return args[i+1]
	}
	return ""
}

func (f *fakeCustomerDB) run(_ context.Context, stdin io.Reader, stdout io.Writer, tool string, args ...string) error {
	switch {
	case tool == "pg_dumpall":
		_, err := io.WriteString(stdout, f.roles)
		return err
	case tool == "pg_dump":
		_, err := io.WriteString(stdout, f.dumps[argAfter(args, "-d")])
		return err
	case tool == "psql" && slices.Contains(args, "-At"):
		_, err := io.WriteString(stdout, f.databases)
		return err
	case tool == "psql" && argAfter(args, "-f") == "-":
		data, err := io.ReadAll(stdin)
		f.appliedSQL = string(data)
		return err
	case tool == "psql":
		for i, arg := range args {
			if arg == "-c" {
				f.statements = append(f.statements, args[i+1])
			}
		}
		return nil
	case tool == "pg_restore":
		data, err := io.ReadAll(stdin)
		if f.restored == nil {
			f.restored = map[string]string{}
		}
		f.restored[argAfter(args, "-d")] = string(data)
		return err
	}
	return nil
}

const sampleRoles = `--
-- PostgreSQL database cluster dump
--
SET default_transaction_read_only = off;
CREATE ROLE spartask_customers;
ALTER ROLE spartask_customers WITH SUPERUSER INHERIT CREATEROLE CREATEDB LOGIN REPLICATION BYPASSRLS PASSWORD 'SCRAM-SHA-256$admin';
CREATE ROLE sptk_acme;
ALTER ROLE sptk_acme WITH NOSUPERUSER NOINHERIT NOCREATEROLE NOCREATEDB LOGIN NOREPLICATION NOBYPASSRLS CONNECTION LIMIT 20 PASSWORD 'SCRAM-SHA-256$acme';
CREATE ROLE sptk_beta;
ALTER ROLE sptk_beta WITH NOSUPERUSER NOINHERIT NOCREATEROLE NOCREATEDB LOGIN NOREPLICATION NOBYPASSRLS CONNECTION LIMIT 20 PASSWORD 'SCRAM-SHA-256$beta';
CREATE ROLE sptk_sbx_guest1;
ALTER ROLE sptk_sbx_guest1 WITH NOSUPERUSER NOINHERIT LOGIN PASSWORD 'SCRAM-SHA-256$guest';
CREATE ROLE reporting;
ALTER ROLE reporting WITH LOGIN PASSWORD 'SCRAM-SHA-256$other';
`

func newFakeCustomerDB() *fakeCustomerDB {
	return &fakeCustomerDB{
		roles: sampleRoles,
		// The server query already leaves guests out; the listing is filtered again.
		databases: "sptk_acme\nsptk_beta\nsptk_sbx_guest1\n",
		dumps:     map[string]string{"sptk_acme": "DUMP-ACME", "sptk_beta": "DUMP-BETA", "sptk_sbx_guest1": "DUMP-GUEST"},
	}
}

func TestFilterCustomerDBRolesKeepsOnlyCompanyRoles(t *testing.T) {
	out, err := filterCustomerDBRoles(strings.NewReader(sampleRoles), "spartask_customers")
	if err != nil {
		t.Fatal(err)
	}
	sql := string(out)
	for _, want := range []string{
		"IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'sptk_acme') THEN CREATE ROLE sptk_acme;",
		"ALTER ROLE sptk_acme WITH NOSUPERUSER",
		"PASSWORD 'SCRAM-SHA-256$acme';",
		"ALTER ROLE sptk_beta WITH",
	} {
		if !strings.Contains(sql, want) {
			t.Errorf("missing %q in\n%s", want, sql)
		}
	}
	for _, unwanted := range []string{"spartask_customers", "sptk_sbx_", "reporting", "\nCREATE ROLE"} {
		if strings.Contains(sql, unwanted) {
			t.Errorf("unexpected %q in\n%s", unwanted, sql)
		}
	}
}

func TestCustomerDBBackupAndRestoreEncrypted(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	server := newFakeCustomerDB()
	env := parseEnv([]byte("CUSTOMER_DB_BACKUP=true\n"))
	if !customerDBBackupEnabled(env) {
		t.Fatal("CUSTOMER_DB_BACKUP=true must enable the backup")
	}
	c := newCustomerDBBackup(env, server.run)
	if err := c.backup(ctx, dir, testBackupKey); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{customerDBRolesFile, customerDBArchiveFile} {
		if _, err := os.Stat(filepath.Join(dir, name+encSuffix)); err != nil {
			t.Errorf("%s%s: %v", name, encSuffix, err)
		}
		if _, err := os.Stat(filepath.Join(dir, name)); err == nil {
			t.Errorf("%s written unencrypted", name)
		}
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 {
		t.Fatalf("staging left behind: %v", entries)
	}
	if !backupHasCustomerDB(dir) {
		t.Fatal("backup must report the customer database")
	}
	sealed, err := os.ReadFile(filepath.Join(dir, customerDBRolesFile+encSuffix))
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(sealed, []byte("SCRAM-SHA-256")) {
		t.Fatal("roles file is readable without the key")
	}

	if err := c.restore(ctx, dir, testBackupKey); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(server.appliedSQL, "ALTER ROLE sptk_acme WITH") || strings.Contains(server.appliedSQL, "sptk_sbx_") {
		t.Fatalf("applied roles:\n%s", server.appliedSQL)
	}
	if len(server.restored) != 2 || server.restored["sptk_acme"] != "DUMP-ACME" || server.restored["sptk_beta"] != "DUMP-BETA" {
		t.Fatalf("restored %v", server.restored)
	}
	joined := strings.Join(server.statements, "\n")
	for _, want := range []string{
		`DROP DATABASE IF EXISTS "sptk_acme" WITH (FORCE)`,
		`CREATE DATABASE "sptk_acme"`,
		`REVOKE ALL ON DATABASE "sptk_acme" FROM PUBLIC`,
		`GRANT CONNECT, CREATE, TEMPORARY ON DATABASE "sptk_acme" TO "sptk_acme"`,
		`pg_terminate_backend`,
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("missing %q in\n%s", want, joined)
		}
	}
	if strings.Contains(joined, "sptk_sbx_") {
		t.Fatalf("a live demo guest database was touched:\n%s", joined)
	}
	entries, err = os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 {
		t.Fatalf("restore staging left behind: %v", entries)
	}
}

func TestCustomerDBRestoreRefusesUnexpectedNames(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	server := newFakeCustomerDB()
	server.databases = "sptk_acme\n"
	c := newCustomerDBBackup(parseEnv(nil), server.run)
	if err := c.backup(ctx, dir, nil); err != nil {
		t.Fatal(err)
	}
	// A manifest naming another database (tampered backup) is refused before anything changes.
	staging := t.TempDir()
	if err := untarBackup(dir, customerDBArchiveFile, nil, staging); err != nil {
		t.Fatal(err)
	}
	manifest := `[{"database":"postgres","owner":"sptk_acme"}]`
	if err := os.WriteFile(filepath.Join(staging, customerDBManifest), []byte(manifest), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := tarPaths(staging, []string{"."}, filepath.Join(dir, customerDBArchiveFile)); err != nil {
		t.Fatal(err)
	}
	server.statements = nil
	if err := c.restore(ctx, dir, nil); err == nil {
		t.Fatal("expected the tampered manifest to be refused")
	}
	if len(server.statements) != 0 || len(server.restored) != 0 {
		t.Fatalf("changes made: %v %v", server.statements, server.restored)
	}
}

func TestOldBackupHasNoCustomerDB(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"spartask.dump" + encSuffix, "storage.tar.gz" + encSuffix, "config.tar.gz" + encSuffix} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if backupHasCustomerDB(dir) {
		t.Fatal("an older backup must restore without the customer database")
	}
	// Only one of the two files is not a customer database backup either.
	if err := os.WriteFile(filepath.Join(dir, customerDBRolesFile+encSuffix), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if backupHasCustomerDB(dir) {
		t.Fatal("roles without databases must not count")
	}
	if customerDBBackupEnabled(parseEnv([]byte("CUSTOMER_DB_BACKUP=false\n"))) || customerDBBackupEnabled(parseEnv(nil)) {
		t.Fatal("the customer database backup is off by default")
	}
}
