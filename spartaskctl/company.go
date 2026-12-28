package main

import (
	"errors"
	"fmt"
	"net/mail"
	"strings"
	"unicode/utf8"
)

// The first company and its administrator must meet SparTask's registration rules
// (spartask_backend, internal/core/domain/company_registration.go). They are checked while the
// questions are asked: SparTask itself sees the answers only at the last step of the installation.
const (
	maxCompanyID     = 43
	maxAdminName     = 100
	maxAdminEmail    = 255
	fallbackCompany  = "company"
	reservedIDSuffix = "-org"
	reservedIDPrefix = "org-"
)

// reservedCompanyIDs are the addresses SparTask uses itself or keeps for its demo companies.
var reservedCompanyIDs = map[string]bool{
	"www": true, "app": true, "public": true, "default": true,
	"marketplace": true, "market": true, "api": true, "admin": true, "auth": true, "login": true,
	"mail": true, "smtp": true, "status": true, "docs": true, "help": true, "support": true,
	"blog": true, "cdn": true, "static": true, "assets": true, "download": true, "downloads": true,
	"accounts": true, "get": true, "r": true, "img": true,
	"demo": true, "sbx": true, "sandbox": true,
}

// provisionedCompanyID reports whether id has a prefix of the demo and guest companies.
func provisionedCompanyID(id string) bool {
	return strings.HasPrefix(id, "demo-") || strings.HasPrefix(id, "sbx-")
}

// freeCompanyID turns an id SparTask would refuse into one it accepts. The id names only the
// company's schema: people open the installation at its registered address and see the name.
func freeCompanyID(id string) string {
	switch {
	case id == "":
		return fallbackCompany
	case id == "demo", id == "sbx", provisionedCompanyID(id):
		// A suffix would leave the reserved prefix in place ("demo-org").
		id = reservedIDPrefix + id
		if len(id) > maxCompanyID {
			id = strings.TrimRight(id[:maxCompanyID], "-")
		}
	case reservedCompanyIDs[id]:
		return id + reservedIDSuffix
	}
	return id
}

// checkCompanyID checks -company-id; empty means the id is made from the company's name.
func checkCompanyID(id string) error {
	switch {
	case id == "":
		return nil
	case !companyIDPattern.MatchString(id):
		return fmt.Errorf("invalid -company-id %q: lower-case letters, digits and '-', at most %d", id, maxCompanyID)
	case reservedCompanyIDs[id], provisionedCompanyID(id):
		return fmt.Errorf("-company-id %q is reserved by SparTask: choose another one", id)
	}
	return nil
}

// checkAdminEmail checks that an address is a plain one with a dotted domain (name@company.com).
func checkAdminEmail(email string) error {
	address, err := mail.ParseAddress(email)
	if err != nil || address.Address != email || len(email) > maxAdminEmail {
		return fmt.Errorf("invalid administrator e-mail %q, e.g. name@company.com", email)
	}
	host := email[strings.LastIndex(email, "@")+1:]
	if !strings.Contains(host, ".") || strings.HasPrefix(host, ".") || strings.HasSuffix(host, ".") {
		return fmt.Errorf("invalid administrator e-mail %q: the part after @ must be a full domain, e.g. name@company.com", email)
	}
	return nil
}

func checkAdminName(name string) error {
	if strings.TrimSpace(name) == "" {
		return errors.New("the administrator's full name is required")
	}
	if utf8.RuneCountInString(name) > maxAdminName {
		return fmt.Errorf("the administrator's full name must be at most %d characters", maxAdminName)
	}
	return nil
}

// askAdministrator asks for the first company's administrator; an answer SparTask would refuse is
// asked again.
func askAdministrator(p *prompter, emailLabel string, admin *adminAccount) error {
	var err error
	if admin.email, err = p.askChecked(emailLabel, admin.email, checkAdminEmail); err != nil {
		return err
	}
	if admin.name, err = p.askChecked("Administrator full name", admin.name, checkAdminName); err != nil {
		return err
	}
	admin.password, err = askAdminPassword(p)
	return err
}

// correctCompany replaces the saved answers of an unfinished installation that SparTask would
// refuse at its last step; without it the same command would stop there every time. given holds
// the flags of this run and wins over the saved answers. It reports whether anything changed.
func (st *installState) correctCompany(p *prompter, env *envFile, companyID string, given adminAccount) (bool, error) {
	if err := checkCompanyID(companyID); err != nil {
		return false, err
	}
	if a := st.Activation; a != nil {
		changed := companyID != "" && companyID != a.CompanyID
		if changed {
			a.CompanyID = companyID
		}
		corrected, err := correctAdministrator(p, &a.AdminEmail, &a.AdminName, given)
		return changed || corrected, err
	}
	c := st.Company
	if c == nil || c.Created {
		return false, nil
	}
	id := companyID
	if id == "" {
		id = freeCompanyID(c.ID)
	}
	changed := id != c.ID
	if changed {
		for _, key := range []string{"SPARTASK_ROOT_TENANT", "SPARTASK_PLATFORM_TENANT_IDS"} {
			if env.Get(key) == c.ID {
				env.Set(key, id)
			}
		}
		c.ID = id
	}
	corrected, err := correctAdministrator(p, &c.AdminEmail, &c.AdminName, given)
	return changed || corrected, err
}

// correctAdministrator takes the flags of this run and asks again for a saved answer SparTask
// would refuse.
func correctAdministrator(p *prompter, email, name *string, given adminAccount) (bool, error) {
	changed := false
	for _, field := range []struct {
		value *string
		given string
		label string
		check func(string) error
	}{
		{email, given.email, "Administrator e-mail", checkAdminEmail},
		{name, given.name, "Administrator full name", checkAdminName},
	} {
		answer := *field.value
		if field.given != "" {
			answer = field.given
		}
		if field.check(answer) != nil {
			var err error
			if answer, err = p.askChecked(field.label, answer, field.check); err != nil {
				return changed, err
			}
		}
		if answer != *field.value {
			*field.value, changed = answer, true
		}
	}
	return changed, nil
}
