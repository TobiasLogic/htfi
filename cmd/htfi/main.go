package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"runtime"
	"strings"
	"syscall"
)

var version = "dev"

const defaultAPI = "https://cloud.htfibuilds.com"

type app struct {
	api    string
	json   bool
	yes    bool
	args   []string
	rec    recordFlags
	site   siteFlags
	tun    tunnelFlags
	stdout io.Writer
	stderr io.Writer
	client *client
	creds  *credStore

	siteFromFile string
}

type usageError struct{ msg string }

func (e *usageError) Error() string { return e.msg }

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	code := run(ctx, os.Args[1:], os.Stdout, os.Stderr)
	stop()
	os.Exit(code)
}

const tunnelUsage = `  htfi tunnel <port> [--name myname] [--password pw] [--expires 2h] [--host-header rewrite]
                                             Share a local port at a public address
  htfi tunnel list                           Your open tunnels
  htfi tunnel stop <name>                    Close a tunnel
      --no-inspect, --inspect-port 4040, --inspect-memory 32, --inspect-unredacted

`

const tunnelEnvUsage = "  HTFI_TUNNEL_PASSWORD        Tunnel password, so it stays out of your shell history\n"

func usage(tunnels bool) string {
	if tunnels {
		return fmt.Sprintf(usageText, "subdomains, static sites and tunnels", tunnelUsage) + tunnelEnvUsage
	}
	return fmt.Sprintf(usageText, "subdomains and static sites", "")
}

const usageText = `htfi: %s from HTFI Cloud

Usage:
  htfi login [--no-browser]   Sign this machine in
  htfi logout                 Revoke and forget the saved token
  htfi whoami                 Show the signed-in account
  htfi status                 Show service status
  htfi version                Print the version
  htfi update                 Install the latest release, after checking its signature
  htfi completion bash|zsh|fish|powershell   Print a completion script for your shell

  htfi init [--site name] [--spa]            Link this folder to a site (writes htfi.json)
  htfi deploy [dir] [--prod] [--site name]   Upload a built site. Without --prod it's a preview
  htfi deploys [--site name]                 Recent deploys
  htfi rollback <deploy> [--site name]       Make an earlier or preview deploy live
  htfi logs [deploy] [--site name]           A deploy's log (the latest by default)
  htfi sites list                            Your sites and usage
  htfi sites create <name>                   Create a site
  htfi sites delete <name> [--yes]           Delete a site and all its deploys

  htfi domains list                          Your subdomains
  htfi domains create <name>                 Claim a subdomain
  htfi domains delete <name> [--yes]         Release a subdomain and remove its records

  htfi dns list <domain>                     Records on a subdomain
  htfi dns add <domain> <type> <value> [--name www] [--ttl 300] [--priority 10]
                                             Add a record (A, AAAA, CNAME, TXT, MX)
  htfi dns rm <domain> <record-id> [--yes]   Remove a record

%sGlobal flags:
  --json                      Print machine-readable output
  --yes                       Don't ask before deleting
  --api URL                   API base (default ` + defaultAPI + `, or $HTFI_API)

Environment:
  HTFI_TOKEN                  Use this API token instead of the saved one
`

func run(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 || args[0] == "help" || args[0] == "-h" || args[0] == "--help" {
		fmt.Fprint(stdout, usage(hasTunnels))
		return 0
	}
	cmd, rest := args[0], args[1:]
	a := &app{stdout: stdout, stderr: stderr}
	fs := flag.NewFlagSet("htfi "+cmd, flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.BoolVar(&a.json, "json", false, "machine-readable output")
	fs.StringVar(&a.api, "api", "", "API base URL")
	fs.BoolVar(&a.yes, "yes", false, "don't ask before deleting")
	fs.StringVar(&a.rec.name, "name", "@", "record name under the subdomain")
	fs.StringVar(&a.rec.ttl, "ttl", "auto", "TTL in seconds, or auto")
	fs.IntVar(&a.rec.priority, "priority", -1, "MX priority")
	fs.StringVar(&a.site.site, "site", "", "site name (default from htfi.json)")
	fs.BoolVar(&a.site.prod, "prod", false, "make the deploy live")
	fs.BoolVar(&a.site.spa, "spa", false, "serve index.html for unknown paths")
	a.tun.register(fs)
	noBrowser := fs.Bool("no-browser", false, "don't open a browser")
	for {
		if err := fs.Parse(rest); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return 0
			}
			return 2
		}
		rest = fs.Args()
		if len(rest) == 0 {
			break
		}
		a.args = append(a.args, rest[0])
		rest = rest[1:]
	}
	if a.api == "" {
		a.api = os.Getenv("HTFI_API")
	}
	if a.api == "" {
		a.api = defaultAPI
	}
	a.api = strings.TrimRight(a.api, "/")
	if !strings.HasPrefix(a.api, "https://") {
		fmt.Fprintln(stderr, "error: the API URL must start with https://")
		return 2
	}
	if cmd == "version" {
		if a.json {
			_ = a.printJSON(map[string]string{"version": version, "os": runtime.GOOS, "arch": runtime.GOARCH})
		} else {
			fmt.Fprintf(stdout, "htfi %s %s/%s\n", version, runtime.GOOS, runtime.GOARCH)
		}
		return 0
	}
	var err error
	if cmd == "completion" {
		if err := a.completion(); err != nil {
			fmt.Fprintln(stderr, "error:", err)
			return 2
		}
		return 0
	}
	if a.client, err = newClient(a.api); err != nil {
		fmt.Fprintln(stderr, "error:", err)
		return 1
	}
	if a.creds, err = openCredStore(); err != nil {
		fmt.Fprintln(stderr, "error:", err)
		return 1
	}
	switch cmd {
	case "login":
		err = a.login(ctx, !*noBrowser)
	case "logout":
		err = a.logout(ctx)
	case "whoami":
		err = a.whoami(ctx)
	case "status":
		err = a.status(ctx)
	case "update":
		err = a.update(ctx)
	case "domains", "domain":
		err = a.domains(ctx)
	case "dns":
		err = a.dns(ctx)
	case "init":
		err = a.init(ctx)
	case "deploy":
		err = a.deploy(ctx)
	case "deploys":
		err = a.deploys(ctx)
	case "rollback":
		err = a.rollback(ctx)
	case "logs":
		err = a.logs(ctx)
	case "tunnel", "tunnels":
		err = a.tunnel(ctx)
	case "sites", "site":
		err = a.sites(ctx)
	default:
		err = &usageError{msg: "unknown command " + cmd + ". Run htfi help."}
	}
	if err == nil {
		return 0
	}
	if errors.Is(err, context.Canceled) {
		fmt.Fprintln(stderr, "cancelled")
		return 130
	}
	var ue *usageError
	if errors.As(err, &ue) {
		fmt.Fprintln(stderr, "error:", ue.msg)
		return 2
	}
	var nf *apiError
	if a.siteFromFile != "" && errors.As(err, &nf) && nf.Code == "site_not_found" {
		err = fmt.Errorf("%w htfi.json names the site %s. If it was renamed or deleted, change site in htfi.json or pass --site", err, a.siteFromFile)
	}
	if a.json {
		var ae *apiError
		code := "error"
		if errors.As(err, &ae) {
			code = ae.Code
		}
		b, _ := json.Marshal(map[string]any{"error": map[string]string{"code": code, "message": err.Error()}})
		fmt.Fprintln(stdout, string(b))
	} else {
		fmt.Fprintln(stderr, "error:", err)
	}
	return 1
}

func (a *app) printJSON(v any) error {
	enc := json.NewEncoder(a.stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

func (a *app) token() (string, string, error) {
	if t := strings.TrimSpace(os.Getenv("HTFI_TOKEN")); t != "" {
		return t, "HTFI_TOKEN", nil
	}
	p, ok, err := a.creds.get(a.api)
	if err != nil {
		return "", "", err
	}
	if !ok {
		return "", "", errors.New("not signed in. Run htfi login, or set HTFI_TOKEN")
	}
	return p.Token, a.creds.path, nil
}
