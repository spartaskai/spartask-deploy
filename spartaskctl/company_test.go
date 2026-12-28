package main

import (
	"bufio"
	"bytes"
	"strings"
	"testing"
)

// Whatever a company is called, the id made from its name is one SparTask accepts.
func TestCompanyIDFromNameIsNeverRefused(t *testing.T) {
	for name, want := range map[string]string{
		"Demo-Kuzey Endüstrileri": "org-demo-kuzey-endustrileri",
		"Demo":                    "org-demo",
		"SBX 1":                   "org-sbx-1",
		"Sandbox":                 "sandbox-org",
		"Sandbox Yazılım":         "sandbox-yazilim",
		"Demokrasi Vakfı":         "demokrasi-vakfi",
		"Market":                  "market-org",
		"株式会社":                    "company",
	} {
		if got := companyIDFromName(name); got != want {
			t.Errorf("%q: got %q, want %q", name, got, want)
		}
	}
	names := []string{"", "Demo " + strings.Repeat("çok uzun ", 20), strings.Repeat("-", 60)}
	for id := range reservedCompanyIDs {
		names = append(names, id, id+" ")
	}
	for _, name := range names {
		if id := companyIDFromName(name); id == "" || checkCompanyID(id) != nil {
			t.Errorf("%q: %q would be refused: %v", name, id, checkCompanyID(id))
		}
	}
}

func TestCheckCompanyID(t *testing.T) {
	for _, id := range []string{"", "firma", "firma-2", strings.Repeat("a", 43)} {
		if err := checkCompanyID(id); err != nil {
			t.Errorf("%q: %v", id, err)
		}
	}
	for _, id := range []string{"Firma", "-firma", "firma-", "firma a.ş.", strings.Repeat("a", 44), "demo", "demo-x", "sbx-1", "market"} {
		if checkCompanyID(id) == nil {
			t.Errorf("%q was accepted", id)
		}
	}
}

func TestCheckAdministrator(t *testing.T) {
	for _, email := range []string{"bt@firma.example", "demo+zeynep@firma.example", "bt@firma.com.tr"} {
		if err := checkAdminEmail(email); err != nil {
			t.Errorf("%q: %v", email, err)
		}
	}
	for _, email := range []string{"", "bt", "bt@", "bt@firma", "bt@.example", "bt@firma.", "BT <bt@firma.example>", "bt@firma.example, x@firma.example",
		strings.Repeat("a", 250) + "@firma.example"} {
		if checkAdminEmail(email) == nil {
			t.Errorf("%q was accepted", email)
		}
	}
	if err := checkAdminName(strings.Repeat("ş", 100)); err != nil {
		t.Errorf("100 characters: %v", err)
	}
	for _, name := range []string{"", "  ", strings.Repeat("a", 101)} {
		if checkAdminName(name) == nil {
			t.Errorf("%d characters were accepted", len(name))
		}
	}
}

// A wrong answer is asked again instead of ending the installation; with -y it is an error.
func TestAskAdministratorAsksAgain(t *testing.T) {
	var out bytes.Buffer
	answers := "zeynep@firma\nzeynep@firma.example\n" + strings.Repeat("a", 101) + "\nZeynep Arslan\nyeterince-uzun-sifre\nyeterince-uzun-sifre\n"
	p := &prompter{in: bufio.NewReader(strings.NewReader(answers)), out: &out}
	var admin adminAccount
	if err := askAdministrator(p, "Administrator e-mail", &admin); err != nil {
		t.Fatal(err)
	}
	if want := (adminAccount{email: "zeynep@firma.example", name: "Zeynep Arslan", password: "yeterince-uzun-sifre"}); admin != want {
		t.Fatalf("administrator: %+v", admin)
	}
	if !strings.Contains(out.String(), "full domain") || !strings.Contains(out.String(), "at most 100 characters") {
		t.Fatalf("the reasons are missing: %s", out.String())
	}

	// A refused flag value is not offered as the default again.
	out.Reset()
	p.in = bufio.NewReader(strings.NewReader("\nzeynep@firma.example\n"))
	got, err := p.askChecked("Administrator e-mail", "zeynep@firma", checkAdminEmail)
	if err != nil || got != "zeynep@firma.example" || strings.Count(out.String(), "[zeynep@firma]") != 1 {
		t.Fatalf("got %q %v: %s", got, err, out.String())
	}

	if _, err := newPrompter(true).askChecked("Administrator e-mail", "zeynep@firma", checkAdminEmail); err == nil {
		t.Fatal("-y accepted a wrong address")
	}
}

// An installation stopped by a reserved id continues with a free one, in .env too; a company that
// exists keeps its id.
func TestCorrectCompanyOfAnUnfinishedInstall(t *testing.T) {
	newEnv := func(id string) *envFile {
		env, _, err := buildEnv(stack{dir: ".."}, installOptions{version: "1.2.3", tls: tlsACME})
		if err != nil {
			t.Fatal(err)
		}
		env.Set("SPARTASK_ROOT_TENANT", id)
		env.Set("SPARTASK_PLATFORM_TENANT_IDS", id)
		return env
	}
	company := companyState{ID: "demo-kuzey", Name: "Demo-Kuzey", AdminEmail: "bt@firma.example", AdminName: "BT"}
	for label, c := range map[string]struct {
		id, companyID string
		created       bool
		want          string
	}{
		"reserved id":      {id: "demo-kuzey", want: "org-demo-kuzey"},
		"chosen id":        {id: "demo-kuzey", companyID: "kuzey", want: "kuzey"},
		"good id":          {id: "kuzey", want: "kuzey"},
		"existing company": {id: "demo-kuzey", companyID: "kuzey", created: true, want: "demo-kuzey"},
	} {
		saved, env := company, newEnv(c.id)
		saved.ID, saved.Created = c.id, c.created
		state := &installState{Company: &saved}
		changed, err := state.correctCompany(newPrompter(true), env, c.companyID, adminAccount{})
		if err != nil || changed != (c.id != c.want) {
			t.Errorf("%s: changed %v, %v", label, changed, err)
		}
		if saved.ID != c.want || env.Get("SPARTASK_ROOT_TENANT") != c.want || env.Get("SPARTASK_PLATFORM_TENANT_IDS") != c.want {
			t.Errorf("%s: %q, %q, %q; want %q", label, saved.ID, env.Get("SPARTASK_ROOT_TENANT"), env.Get("SPARTASK_PLATFORM_TENANT_IDS"), c.want)
		}
	}

	// A code not exchanged yet takes the flags of this run, and a refused saved answer is asked.
	pending := &pendingActivation{Code: "kod", AdminEmail: "bt@firma", AdminName: "BT"}
	p := &prompter{in: bufio.NewReader(strings.NewReader("bt@firma.example\n")), out: &bytes.Buffer{}}
	changed, err := (&installState{Activation: pending}).correctCompany(p, newEnv(""), "kuzey", adminAccount{name: "Zeynep Arslan"})
	if err != nil || !changed || pending.CompanyID != "kuzey" || pending.AdminEmail != "bt@firma.example" || pending.AdminName != "Zeynep Arslan" {
		t.Fatalf("pending: %+v %v %v", pending, changed, err)
	}
	if _, err := (&installState{Activation: pending}).correctCompany(p, newEnv(""), "demo-x", adminAccount{}); err == nil {
		t.Fatal("a reserved -company-id was accepted")
	}
	// An installation set up in the browser has no company to correct.
	if changed, err := (&installState{}).correctCompany(p, newEnv(""), "", adminAccount{}); changed || err != nil {
		t.Fatalf("no company: %v %v", changed, err)
	}
}
