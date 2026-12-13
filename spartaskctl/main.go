// Command spartaskctl installs and operates a SparTask server (Docker Compose stack).
//
//	spartaskctl install [flags]            first installation (asks for domain, version, TLS ...)
//	spartaskctl install -activation CODE   a customer's installation activated on the on-prem page
//	spartaskctl update [version]           download, backup, switch release, migrate, health check
//	spartaskctl restart                    apply .env changes
//	spartaskctl config [-check] [-meeting] [-speech-browser] add settings and configure optional services
//	spartaskctl status                     containers and schema migrations
//	spartaskctl logs [service]             follow logs
//	spartaskctl backup                     database dumps + storage + config into backups/
//	spartaskctl restore <backups/TS>       replace the data with a backup
//	spartaskctl demo apply <file.json>     create or reset a demo company (users, roles, data sources)
//	spartaskctl customer-db status|enable|disable  the built-in customer database
//	spartaskctl native install [flags]     Windows: native Windows service installation (server or local PC)
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
)

// Set at release build time (-ldflags "-X main.toolVersion=... -X main.defaultVersion=...").
var (
	toolVersion    = "dev"
	defaultVersion = ""
)

const usage = `spartaskctl %s — SparTask server management

Usage: spartaskctl [-dir DIR] <command> [arguments]

Commands:
  install [-domain D] [-version V] [-tls files|internal] [-cert F -key F] [-cloudflare]
          [-registry-user U] [-with-marketplace] [-marketplace-url URL] [-backup-job=false] [-y]
                                 first installation in DIR (default: the current directory)
  install -activation CODE -license-server URL [-admin-email E] [-admin-name N]
          [-tls acme|files] [-cert F -key F] [-company-id ID] [-version V] [-registry-user U]
          [-customer-db] [-y]
                                 (-version defaults to the latest SparTask release)
                                 a customer's installation with the code from the on-prem page:
                                 its address, license and company come with the code; the
                                 certificate comes from Let's Encrypt (acme) or the company's
                                 files (an address reachable only in the company network or VPN)
                                 The server is checked first (nothing is changed when it is not
                                 ready); after a later failure run the same command again: it
                                 continues where it stopped
                                 -customer-db (also with -web-setup) adds the built-in customer
                                 database for the first company (off by default)
  update [version] [-marketplace-version V] [-no-backup]
                                 download the release (default: the latest), backup, switch, apply
                                 migrations, health check
  restart                        apply .env changes (docker compose up -d)
  config [-check] [-meeting] [-speech-browser]
                                 add settings, generate local secrets, explain missing values;
                                 -meeting guides LiveKit setup; -meeting -check only shows its guide
                                 -speech-browser retires server speech and uses browser STT/TTS;
                                 -check reports current settings without writing or selecting a profile
  status                         version, containers, schema migrations
  logs [service]                 follow logs (api, worker, scheduler, migrate, caddy, db ...)
  backup                         write backups/<timestamp>/ and keep the newest BACKUP_KEEP
  restore <backups/TS> [-with-config] [-yes]
                                 replace databases and storage with a backup
  customer-db status|enable [-company ID]|disable [-yes]
                                 the built-in customer database (a PostgreSQL server of its own
                                 that gives the first company a database right away): show it,
                                 turn it on (and give the company its database) or off (its
                                 data is kept)
  demo apply|check <file.json>   create a demo company or reset it to the file: users,
                                 roles, data sources ("env:NAME" values come from .env)
  system-processes sync          publish the system processes (employees, format profiles)
                                 to every company now; the API also does it when it starts
  license show                   this installation's key fingerprint and license state
  license install <file>         install the license the license service issued for it;
                                 without one no company can be created
  license renew                  renew the license with the license service now (the scheduler
                                 renews it 30 days before it expires)
  native install [-mode server|local] [-activation CODE] [-license-server URL]
          [-admin-email E] [-admin-name N] [-tls acme|files|internal] [-port 8080] [-customer-db] [-y]
                                 Windows: install SparTask natively as a Windows service (no Hyper-V,
                                 no Docker). Supports Windows Server (domain + HTTPS 80/443) and
                                 personal PC (localhost + custom port)
  native upgrade                 backup, update binaries/config, migrate and restart the service
  native uninstall [-purge]      remove the Windows service, backup task and firewall rule
  native start|stop|restart      control the SparTask Windows service
  version                        print the spartaskctl version
`

func main() {
	global := flag.NewFlagSet("spartaskctl", flag.ContinueOnError)
	dir := global.String("dir", ".", "installation directory (compose.yml, .env)")
	global.Usage = func() { fmt.Fprintf(os.Stderr, usage, toolVersion) }
	if err := global.Parse(os.Args[1:]); err != nil {
		os.Exit(2)
	}
	if global.NArg() == 0 {
		global.Usage()
		os.Exit(2)
	}
	abs, err := filepath.Abs(*dir)
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, stack{dir: abs}, global.Arg(0), global.Args()[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			os.Exit(0)
		}
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, s stack, command string, args []string) error {
	switch command {
	case "version":
		fmt.Println(toolVersion)
		return nil
	case "help", "-h", "--help":
		fmt.Printf(usage, toolVersion)
		return nil
	case "native":
		return runNative(ctx, s, args)
	}
	native, err := detectNativeStack(s)
	if err != nil {
		return err
	}
	switch command {
	case "install":
		return runInstall(ctx, s, args)
	case "update":
		if native {
			return errors.New("native Windows installations are upgraded by running the new SparTask-Setup.exe installer (or `spartaskctl native upgrade`)")
		}
		return runUpdate(ctx, s, args)
	case "restart":
		if native {
			return nativeRestart(ctx, s)
		}
		return runRestart(ctx, s)
	case "config":
		return runConfig(ctx, s, args)
	case "status":
		if native {
			return nativeStatus(ctx, s)
		}
		return runStatus(ctx, s)
	case "logs":
		if native {
			return nativeLogs(ctx, s, args)
		}
		return s.compose(ctx, append([]string{"logs", "-f", "--tail", "200"}, args...)...)
	case "backup":
		if native {
			dir, err := nativeBackup(ctx, s)
			if err != nil {
				return err
			}
			fmt.Println("Backup written to", dir)
			return nil
		}
		return runBackup(ctx, s)
	case "restore":
		if native {
			return nativeRestore(ctx, s, args)
		}
		return runRestore(ctx, s, args)
	case "demo":
		return runDemo(ctx, s, args)
	case "customer-db":
		return runCustomerDB(ctx, s, native, args)
	case "system-processes":
		if native {
			return nativeSystemProcesses(ctx, s, args)
		}
		return runSystemProcesses(ctx, s, args)
	case "license":
		if native {
			return nativeLicense(ctx, s, args)
		}
		return runLicense(ctx, s, args)
	default:
		return fmt.Errorf("unknown command %q (see spartaskctl help)", command)
	}
}
