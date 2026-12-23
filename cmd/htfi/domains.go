package main

import (
	"bufio"
	"context"
	"fmt"
	"net/url"
	"os"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"
)

type recordFlags struct {
	name     string
	ttl      string
	priority int
}

type subdomain struct {
	Name      string `json:"name"`
	FQDN      string `json:"fqdn"`
	Status    string `json:"status"`
	Records   int    `json:"records"`
	CreatedAt int64  `json:"created_at"`
}

type record struct {
	ID        int64  `json:"id"`
	Name      string `json:"name"`
	RelName   string `json:"rel_name"`
	Type      string `json:"type"`
	Content   string `json:"content"`
	TTL       int    `json:"ttl"`
	Priority  *int   `json:"priority,omitempty"`
	Status    string `json:"status"`
	LastError string `json:"last_error,omitempty"`
}

func (a *app) need(n int, usage string) error {
	if len(a.args) != n {
		return &usageError{msg: "usage: htfi " + usage}
	}
	return nil
}

func label(domain string) string {
	l, _, _ := strings.Cut(strings.ToLower(strings.TrimSpace(domain)), ".")
	return l
}

func (a *app) confirm(prompt, want string) error {
	if a.yes || os.Getenv("HTFI_TOKEN") != "" {
		return nil
	}
	if fi, err := os.Stdin.Stat(); err != nil || fi.Mode()&os.ModeCharDevice == 0 {
		return &usageError{msg: "refusing to delete without --yes when not run from a terminal"}
	}
	fmt.Fprintf(a.stderr, "%s\nType %s to confirm: ", prompt, want)
	line, _ := bufio.NewReader(os.Stdin).ReadString('\n')
	if strings.TrimSpace(line) != want {
		return &usageError{msg: "not confirmed, nothing was deleted"}
	}
	return nil
}

func (a *app) domains(ctx context.Context) error {
	if len(a.args) == 0 {
		return &usageError{msg: "usage: htfi domains list|create|delete"}
	}
	sub, args := a.args[0], a.args[1:]
	a.args = args
	tok, _, err := a.token()
	if err != nil {
		return err
	}
	switch sub {
	case "list", "ls":
		if err := a.need(0, "domains list"); err != nil {
			return err
		}
		var out struct {
			Subdomains []subdomain      `json:"subdomains"`
			Limits     map[string]int64 `json:"limits"`
		}
		if err := a.client.do(ctx, "GET", "/api/v1/subdomains", tok, nil, &out); err != nil {
			return err
		}
		if a.json {
			return a.printJSON(out)
		}
		if len(out.Subdomains) == 0 {
			fmt.Fprintln(a.stdout, "No subdomains yet. Claim one with htfi domains create <name>.")
			return nil
		}
		w := tabwriter.NewWriter(a.stdout, 0, 0, 3, ' ', 0)
		fmt.Fprintln(w, "NAME\tSTATUS\tRECORDS\tCREATED")
		for _, s := range out.Subdomains {
			fmt.Fprintf(w, "%s\t%s\t%d\t%s\n", s.FQDN, s.Status, s.Records, time.Unix(s.CreatedAt, 0).Format("2 Jan 2006"))
		}
		fmt.Fprintf(w, "\n%d of %d used\n", len(out.Subdomains), out.Limits["subdomains"])
		return w.Flush()
	case "create", "add":
		if err := a.need(1, "domains create <name>"); err != nil {
			return err
		}
		var s subdomain
		if err := a.client.do(ctx, "POST", "/api/v1/subdomains", tok, map[string]string{"name": label(a.args[0])}, &s); err != nil {
			return err
		}
		if a.json {
			return a.printJSON(s)
		}
		fmt.Fprintf(a.stdout, "Claimed %s. Add records with htfi dns add %s <type> <value>.\n", s.FQDN, s.Name)
		return nil
	case "delete", "rm":
		if err := a.need(1, "domains delete <name> [--yes]"); err != nil {
			return err
		}
		name := label(a.args[0])
		if err := a.confirm("This releases "+name+" and removes all its DNS records.", name); err != nil {
			return err
		}
		if err := a.client.do(ctx, "DELETE", "/api/v1/subdomains/"+url.PathEscape(name), tok, nil, nil); err != nil {
			return err
		}
		if a.json {
			return a.printJSON(map[string]string{"status": "deleted", "name": name})
		}
		fmt.Fprintf(a.stdout, "Released %s. Its records are being removed.\n", name)
		return nil
	}
	return &usageError{msg: "unknown domains command " + sub + ". Use list, create or delete"}
}

func (a *app) dns(ctx context.Context) error {
	if len(a.args) == 0 {
		return &usageError{msg: "usage: htfi dns list|add|rm"}
	}
	sub, args := a.args[0], a.args[1:]
	a.args = args
	tok, _, err := a.token()
	if err != nil {
		return err
	}
	switch sub {
	case "list", "ls":
		if err := a.need(1, "dns list <domain>"); err != nil {
			return err
		}
		var out struct {
			Records []record `json:"records"`
		}
		if err := a.client.do(ctx, "GET", "/api/v1/subdomains/"+url.PathEscape(label(a.args[0]))+"/records", tok, nil, &out); err != nil {
			return err
		}
		if a.json {
			return a.printJSON(out)
		}
		if len(out.Records) == 0 {
			fmt.Fprintln(a.stdout, "No records yet.")
			return nil
		}
		w := tabwriter.NewWriter(a.stdout, 0, 0, 3, ' ', 0)
		fmt.Fprintln(w, "ID\tNAME\tTYPE\tVALUE\tTTL\tSTATUS")
		for _, r := range out.Records {
			val := r.Content
			if r.Priority != nil {
				val = strconv.Itoa(*r.Priority) + " " + val
			}
			ttl := "auto"
			if r.TTL > 1 {
				ttl = strconv.Itoa(r.TTL)
			}
			st := r.Status
			if r.LastError != "" {
				st += " (" + r.LastError + ")"
			}
			fmt.Fprintf(w, "%d\t%s\t%s\t%s\t%s\t%s\n", r.ID, r.RelName, r.Type, val, ttl, st)
		}
		return w.Flush()
	case "add", "create":
		if err := a.need(3, "dns add <domain> <type> <value> [--name www] [--ttl 300] [--priority 10]"); err != nil {
			return err
		}
		body := map[string]any{"name": a.rec.name, "type": strings.ToUpper(a.args[1]), "content": a.args[2]}
		if a.rec.ttl != "auto" {
			n, err := strconv.Atoi(a.rec.ttl)
			if err != nil {
				return &usageError{msg: "--ttl takes a number of seconds or auto"}
			}
			body["ttl"] = n
		}
		if a.rec.priority >= 0 {
			body["priority"] = a.rec.priority
		}
		var r record
		if err := a.client.do(ctx, "POST", "/api/v1/subdomains/"+url.PathEscape(label(a.args[0]))+"/records", tok, body, &r); err != nil {
			return err
		}
		if a.json {
			return a.printJSON(r)
		}
		switch r.Status {
		case "active":
			fmt.Fprintf(a.stdout, "Added %s %s %s (id %d).\n", r.Type, r.Name, r.Content, r.ID)
		default:
			fmt.Fprintf(a.stdout, "Saved %s %s %s (id %d). It is %s and will go live shortly.\n", r.Type, r.Name, r.Content, r.ID, r.Status)
		}
		return nil
	case "rm", "delete":
		if err := a.need(2, "dns rm <domain> <record-id> [--yes]"); err != nil {
			return err
		}
		id, err := strconv.ParseInt(a.args[1], 10, 64)
		if err != nil || id <= 0 {
			return &usageError{msg: "record id must be a number. See htfi dns list"}
		}
		if err := a.confirm("This removes record "+a.args[1]+" from "+label(a.args[0])+".", a.args[1]); err != nil {
			return err
		}
		if err := a.client.do(ctx, "DELETE", "/api/v1/subdomains/"+url.PathEscape(label(a.args[0]))+"/records/"+a.args[1], tok, nil, nil); err != nil {
			return err
		}
		if a.json {
			return a.printJSON(map[string]any{"status": "deleted", "id": id})
		}
		fmt.Fprintln(a.stdout, "Removed.")
		return nil
	}
	return &usageError{msg: "unknown dns command " + sub + ". Use list, add or rm"}
}
