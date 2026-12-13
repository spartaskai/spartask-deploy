package main

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// templateStack is a directory with the release's .env.example, enough for buildEnv.
func templateStack(t *testing.T) stack {
	t.Helper()
	dir := t.TempDir()
	data, err := os.ReadFile(filepath.Join("..", ".env.example"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".env.example"), data, 0o644); err != nil {
		t.Fatal(err)
	}
	return stack{dir: dir}
}

func TestInstallWithoutCustomerDBLeavesItOff(t *testing.T) {
	s := templateStack(t)
	env, _, err := buildEnv(s, installOptions{version: "1.0.0", tls: tlsFiles, domain: "spartask.example", webSetup: true, licenseServer: "https://accounts.example"})
	if err != nil {
		t.Fatal(err)
	}
	if got := env.Get("COMPOSE_FILE"); got != "compose.yml" {
		t.Fatalf("COMPOSE_FILE = %q", got)
	}
	if env.Get("CUSTOMER_DB_PASSWORD") != "" {
		t.Fatal("CUSTOMER_DB_PASSWORD generated without the built-in customer database")
	}
	if env.Get("CUSTOMER_DB_BACKUP") != "false" || env.Get("SPARTASK_EGRESS_PRIVATE_GRANTS") != "" ||
		env.Get("SPARTASK_MANAGED_DB_ON_SIGNUP") != "false" || env.Get("SPARTASK_CUSTOMER_DB_ENABLED") != "false" {
		t.Fatalf("customer database settings changed: backup %q grants %q on-signup %q enabled %q", env.Get("CUSTOMER_DB_BACKUP"),
			env.Get("SPARTASK_EGRESS_PRIVATE_GRANTS"), env.Get("SPARTASK_MANAGED_DB_ON_SIGNUP"), env.Get("SPARTASK_CUSTOMER_DB_ENABLED"))
	}
	if env.Get("SPARTASK_MANAGED_DB_LOOPBACK_PORT") != "" {
		t.Fatal("the loopback port must stay empty on Docker installations")
	}
}

func TestInstallWithCustomerDB(t *testing.T) {
	s := templateStack(t)
	env, _, err := buildEnv(s, installOptions{version: "1.0.0", tls: tlsFiles, domain: "spartask.example", webSetup: true,
		licenseServer: "https://accounts.example", customerDB: true})
	if err != nil {
		t.Fatal(err)
	}
	if got := env.Get("COMPOSE_FILE"); got != "compose.yml:compose.customer-db.yml" {
		t.Fatalf("COMPOSE_FILE = %q", got)
	}
	if got := env.Get("CUSTOMER_DB_PASSWORD"); len(got) != 2*customerDBPasswordLength {
		t.Fatalf("CUSTOMER_DB_PASSWORD = %q", got)
	}
	if env.Get("CUSTOMER_DB_BACKUP") != "true" || env.Get("SPARTASK_MANAGED_DB_ON_SIGNUP") != "false" {
		t.Fatalf("backup %q, on-signup %q", env.Get("CUSTOMER_DB_BACKUP"), env.Get("SPARTASK_MANAGED_DB_ON_SIGNUP"))
	}
	var grants []customerDBGrant
	if err := json.Unmarshal([]byte(env.Get("SPARTASK_EGRESS_PRIVATE_GRANTS")), &grants); err != nil {
		t.Fatal(err)
	}
	if len(grants) != 1 || grants[0].Tenant != "*" || grants[0].Host != "customer-db" || grants[0].Port != 5432 ||
		len(grants[0].CIDRs) != 1 || grants[0].CIDRs[0] != "172.30.13.0/24" {
		t.Fatalf("grants %+v", grants)
	}
	rules, err := readRules(s.path(".env.example"))
	if err != nil {
		t.Fatal(err)
	}
	result, err := syncEnv(".env", env, rules, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	if result.blocking() {
		t.Fatalf("the generated .env does not pass its own checks: %+v %+v", result.Missing, result.Invalid)
	}
}

func TestCustomerDBGrantKeepsOtherGrants(t *testing.T) {
	existing := `[{"tenant":"tenant_acme","host":"db.musteri.local","port":5432,"cidrs":["10.80.4.20/32"]}]`
	got, err := withCustomerDBGrant(existing, "172.30.13.0/24")
	if err != nil {
		t.Fatal(err)
	}
	var grants []customerDBGrant
	if err := json.Unmarshal([]byte(got), &grants); err != nil {
		t.Fatal(err)
	}
	if len(grants) != 2 || grants[0].Host != "db.musteri.local" || grants[1].Host != "customer-db" {
		t.Fatalf("grants %+v", grants)
	}
	again, err := withCustomerDBGrant(got, "172.30.13.0/24")
	if err != nil || again != got {
		t.Fatalf("adding twice changed the grants: %q %v", again, err)
	}
	if _, err := withCustomerDBGrant(`not json`, "172.30.13.0/24"); err == nil {
		t.Fatal("invalid grants must be reported, not replaced")
	}
}

func TestCustomerDBEnableDisableEnv(t *testing.T) {
	env := parseEnv([]byte("COMPOSE_FILE=compose.yml:compose.marketplace.yml\nCUSTOMER_DB_PASSWORD=keep-me\n"))
	if err := enableCustomerDBEnv(env); err != nil {
		t.Fatal(err)
	}
	if err := enableCustomerDBEnv(env); err != nil {
		t.Fatal(err)
	}
	if got := env.Get("COMPOSE_FILE"); got != "compose.yml:compose.marketplace.yml:compose.customer-db.yml" {
		t.Fatalf("COMPOSE_FILE = %q", got)
	}
	if env.Get("CUSTOMER_DB_PASSWORD") != "keep-me" {
		t.Fatal("an existing administrator password must be kept")
	}
	disableCustomerDBEnv(env)
	if got := env.Get("COMPOSE_FILE"); got != "compose.yml:compose.marketplace.yml" {
		t.Fatalf("COMPOSE_FILE after disable = %q", got)
	}
	if env.Get("CUSTOMER_DB_BACKUP") != "false" || env.Get("CUSTOMER_DB_PASSWORD") != "keep-me" {
		t.Fatalf("after disable: backup %q password %q", env.Get("CUSTOMER_DB_BACKUP"), env.Get("CUSTOMER_DB_PASSWORD"))
	}

	native := parseEnv(nil)
	if err := enableNativeCustomerDBEnv(native); err != nil {
		t.Fatal(err)
	}
	if !nativeCustomerDBEnabled(native) || native.Get("SPARTASK_CUSTOMER_PG_PORT") != "54330" || native.Get("CUSTOMER_DB_PASSWORD") == "" ||
		native.Get("CUSTOMER_DB_BACKUP") != "true" || native.Get("SPARTASK_MANAGED_DB_ON_SIGNUP") != "false" {
		t.Fatalf("native enable: %s", native.Bytes())
	}
	disableNativeCustomerDBEnv(native)
	if nativeCustomerDBEnabled(native) || native.Get("CUSTOMER_DB_BACKUP") != "false" || native.Get("CUSTOMER_DB_PASSWORD") == "" {
		t.Fatalf("native disable: %s", native.Bytes())
	}
}

func TestCompanyCreateArgs(t *testing.T) {
	c := &companyState{ID: "firma", Name: "Firma", AdminEmail: "bt@firma.example", AdminName: "BT"}
	if got := strings.Join(companyCreateArgs(c, false), " "); strings.Contains(got, "-with-managed-db") {
		t.Fatalf("without the built-in customer database: %s", got)
	}
	if got := strings.Join(companyCreateArgs(c, true), " "); !strings.HasSuffix(got, "-admin-name BT -with-managed-db") {
		t.Fatalf("with the built-in customer database: %s", got)
	}
}

// An activated installation with -customer-db creates its first company with the database; the
// choice survives a continued installation.
func TestActivationInstallWithCustomerDB(t *testing.T) {
	s, bin := installFixture(t)
	if err := os.WriteFile(filepath.Join(bin, "fail-pull"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	args := append(activationArgs("KOD-1"), "-customer-db")
	if err := install(ctx, s, args, readyServer()); err == nil {
		t.Fatal("the first run should stop at the failed pull")
	}
	state, err := readInstallState(s)
	if err != nil {
		t.Fatal(err)
	}
	if !state.CustomerDB {
		t.Fatal("the install state lost the built-in customer database choice")
	}
	// Continued without the flag: the saved choice applies.
	if err := install(ctx, s, activationArgs("KOD-1"), readyServer()); err != nil {
		t.Fatalf("continued run: %v", err)
	}
	if !strings.Contains(readFile(t, filepath.Join(bin, "calls.log")), "company create -id firma-a-s -name Firma A.Ş. -admin-email bt@firma.example -admin-name BT -with-managed-db") {
		t.Fatal("the first company was not created with the built-in customer database")
	}
	env, err := loadInstalledEnv(s)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(env.Get("COMPOSE_FILE"), customerDBComposeFile) || env.Get("CUSTOMER_DB_BACKUP") != "true" {
		t.Fatalf(".env: COMPOSE_FILE %q backup %q", env.Get("COMPOSE_FILE"), env.Get("CUSTOMER_DB_BACKUP"))
	}
}

func TestActivationInstallWithoutCustomerDB(t *testing.T) {
	s, bin := installFixture(t)
	if err := install(context.Background(), s, activationArgs("KOD-1"), readyServer()); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(readFile(t, filepath.Join(bin, "calls.log")), "-with-managed-db") {
		t.Fatal("the built-in customer database is off by default")
	}
	env, err := loadInstalledEnv(s)
	if err != nil {
		t.Fatal(err)
	}
	if env.Get("COMPOSE_FILE") != "compose.yml" || env.Get("CUSTOMER_DB_PASSWORD") != "" {
		t.Fatalf(".env: COMPOSE_FILE %q password set %v", env.Get("COMPOSE_FILE"), env.Get("CUSTOMER_DB_PASSWORD") != "")
	}
}

// The company was created but its built-in customer database could not be attached: the
// continued installation does not create the company again, it attaches the database.
func TestActivationInstallContinuesWithPendingCustomerDB(t *testing.T) {
	s, bin := installFixture(t)
	if err := os.WriteFile(filepath.Join(bin, "fail-managed"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	args := append(activationArgs("KOD-1"), "-customer-db")
	if err := install(ctx, s, args, readyServer()); err == nil || !strings.Contains(err.Error(), "the company was created") {
		t.Fatalf("first run: %v", err)
	}
	state, err := readInstallState(s)
	if err != nil {
		t.Fatal(err)
	}
	if state.Company == nil || !state.Company.Created || !state.Company.ManagedDBPending {
		t.Fatalf("state after the failed attach: %+v", state.Company)
	}
	if err := install(ctx, s, args, readyServer()); err != nil {
		t.Fatalf("continued run: %v", err)
	}
	calls := readFile(t, filepath.Join(bin, "calls.log"))
	if n := strings.Count(calls, " company create "); n != 1 {
		t.Fatalf("company create ran %d times:\n%s", n, calls)
	}
	if !strings.Contains(calls, "company ensure-managed-db -id firma-a-s") {
		t.Fatalf("the continued installation did not attach the database:\n%s", calls)
	}
	if _, err := readInstallState(s); err == nil {
		t.Fatal("the install state remains after a complete installation")
	}
}

func TestInstallCustomerDBNeedsOnPremInstallation(t *testing.T) {
	if _, err := parseInstallFlags([]string{"-customer-db"}); err == nil || !strings.Contains(err.Error(), "-activation or -web-setup") {
		t.Fatalf("-customer-db alone: %v", err)
	}
	for _, args := range [][]string{{"-customer-db", "-web-setup"}, {"-customer-db", "-activation", "KOD"}} {
		o, err := parseInstallFlags(args)
		if err != nil || !o.customerDB {
			t.Fatalf("%v: %v %v", args, o.customerDB, err)
		}
	}
}

func TestEnsureManagedDBArgs(t *testing.T) {
	if got := strings.Join(ensureManagedDBArgs("firma"), " "); got != "company ensure-managed-db -id firma" {
		t.Fatalf("with a company: %q", got)
	}
	if got := strings.Join(ensureManagedDBArgs(""), " "); got != "company ensure-managed-db" {
		t.Fatalf("without a company: %q", got)
	}
}

func TestAskCustomerDB(t *testing.T) {
	ask := func(input string, o installOptions) installOptions {
		t.Helper()
		p := &prompter{in: bufio.NewReader(strings.NewReader(input)), out: io.Discard, assumeYes: o.assumeYes}
		if err := askCustomerDB(p, &o); err != nil {
			t.Fatal(err)
		}
		return o
	}
	if !ask("y\n", installOptions{webSetup: true}).customerDB {
		t.Fatal(`"y" with -web-setup must choose the built-in customer database`)
	}
	if ask("\n", installOptions{activation: "KOD"}).customerDB {
		t.Fatal("Enter must keep the default (no)")
	}
	if ask("y\n", installOptions{}).customerDB {
		t.Fatal("a classic installation is never asked")
	}
	if !ask("", installOptions{webSetup: true, customerDB: true}).customerDB {
		t.Fatal("-customer-db must not be asked again")
	}
	if ask("", installOptions{webSetup: true, assumeYes: true}).customerDB {
		t.Fatal("-y keeps the default (no)")
	}
}
