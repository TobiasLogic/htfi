package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"sort"
	"strings"
	"text/tabwriter"
	"time"
)

type deviceStart struct {
	DeviceCode      string `json:"device_code"`
	UserCode        string `json:"user_code"`
	VerificationURI string `json:"verification_uri"`
	CompleteURI     string `json:"verification_uri_complete"`
	ExpiresIn       int    `json:"expires_in"`
	Interval        int    `json:"interval"`
}

type user struct {
	ID    string `json:"id"`
	Login string `json:"login"`
	Role  string `json:"role"`
}

type devicePoll struct {
	Status string `json:"status"`
	Token  string `json:"token"`
	User   *user  `json:"user"`
}

type me struct {
	User user `json:"user"`
	Plan struct {
		ID        string         `json:"id"`
		Name      string         `json:"name"`
		ExpiresAt *int64         `json:"expires_at"`
		Limits    map[string]any `json:"limits"`
	} `json:"plan"`
	Auth   string   `json:"auth"`
	Scopes []string `json:"scopes"`
}

func (a *app) login(ctx context.Context, openBrowser bool) error {
	if os.Getenv("HTFI_TOKEN") != "" {
		return &usageError{msg: "HTFI_TOKEN is set, so htfi already uses that token. Unset it to sign in interactively"}
	}
	host, _ := os.Hostname()
	name := "htfi"
	if host != "" {
		name = "htfi on " + host
	}
	var d deviceStart
	if err := a.client.do(ctx, "POST", "/api/v1/cli/login", "", map[string]string{"client_name": name}, &d); err != nil {
		return err
	}
	fmt.Fprintf(a.stderr, "\nOpen this page and check that it shows the same code:\n\n  %s\n\n  Code: %s\n\n", d.CompleteURI, d.UserCode)
	if openBrowser {
		if err := browse(d.CompleteURI); err == nil {
			fmt.Fprintln(a.stderr, "Opened your browser. Waiting for approval...")
		} else {
			fmt.Fprintln(a.stderr, "Waiting for approval...")
		}
	} else {
		fmt.Fprintln(a.stderr, "Waiting for approval...")
	}

	interval := time.Duration(max(d.Interval, 1)) * time.Second
	deadline := time.Now().Add(time.Duration(d.ExpiresIn) * time.Second)
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(interval):
		}
		var p devicePoll
		if err := a.client.do(ctx, "POST", "/api/v1/cli/login/poll", "", map[string]string{"device_code": d.DeviceCode}, &p); err != nil {
			var ae *apiError
			if errors.As(err, &ae) && ae.Status == 429 {
				interval += 5 * time.Second
				continue
			}
			return err
		}
		switch p.Status {
		case "pending":
		case "slow_down":
			interval += 5 * time.Second
		case "approved":
			if p.Token == "" || p.User == nil {
				return errors.New("the server approved the login but sent no token")
			}
			if err := a.creds.put(a.api, p.Token, p.User.Login); err != nil {
				return fmt.Errorf("signed in, but saving the token failed: %w", err)
			}
			if a.json {
				return a.printJSON(map[string]any{"status": "signed_in", "login": p.User.Login, "account": p.User.ID, "credentials": a.creds.path})
			}
			fmt.Fprintf(a.stdout, "Signed in as %s. Token saved to %s\n", p.User.Login, a.creds.path)
			return nil
		case "denied":
			return errors.New("the login was denied in the browser")
		case "expired":
			return errors.New("the code expired. Run htfi login again")
		default:
			return errors.New("the login is no longer valid. Run htfi login again")
		}
		if time.Now().After(deadline) {
			return errors.New("the code expired. Run htfi login again")
		}
	}
}

func (a *app) logout(ctx context.Context) error {
	p, ok, err := a.creds.get(a.api)
	if err != nil {
		return err
	}
	if !ok {
		if os.Getenv("HTFI_TOKEN") != "" {
			return &usageError{msg: "no saved token. The token in HTFI_TOKEN is not touched by logout; revoke it in the dashboard"}
		}
		if a.json {
			return a.printJSON(map[string]string{"status": "not_signed_in"})
		}
		fmt.Fprintln(a.stdout, "Not signed in.")
		return nil
	}
	revoked := true
	if err := a.client.do(ctx, "DELETE", "/api/v1/tokens/current", p.Token, nil, nil); err != nil {
		var ae *apiError
		if !errors.As(err, &ae) || ae.Status != 401 {
			return fmt.Errorf("couldn't revoke the token, so it was kept: %w", err)
		}
		revoked = false
	}
	if err := a.creds.remove(a.api); err != nil {
		return err
	}
	if a.json {
		return a.printJSON(map[string]any{"status": "signed_out", "revoked": revoked})
	}
	if revoked {
		fmt.Fprintln(a.stdout, "Signed out. The token was revoked and deleted.")
	} else {
		fmt.Fprintln(a.stdout, "Signed out. The token was already invalid; deleted it.")
	}
	return nil
}

func (a *app) whoami(ctx context.Context) error {
	tok, source, err := a.token()
	if err != nil {
		return err
	}
	var m me
	if err := a.client.do(ctx, "GET", "/api/v1/me", tok, nil, &m); err != nil {
		var ae *apiError
		if errors.As(err, &ae) && ae.Status == 401 && source != "HTFI_TOKEN" {
			return errors.New("the saved token no longer works. Run htfi login")
		}
		return err
	}
	if a.json {
		return a.printJSON(map[string]any{"login": m.User.Login, "account": m.User.ID, "role": m.User.Role, "plan": m.Plan.ID, "plan_expires_at": m.Plan.ExpiresAt, "scopes": m.Scopes, "api": a.api, "token_source": source})
	}
	w := tabwriter.NewWriter(a.stdout, 0, 0, 3, ' ', 0)
	fmt.Fprintf(w, "Login\t%s\n", m.User.Login)
	fmt.Fprintf(w, "Account\t%s\n", m.User.ID)
	plan := m.Plan.Name
	if m.Plan.ExpiresAt != nil {
		plan += ", until " + time.Unix(*m.Plan.ExpiresAt, 0).Format("2 Jan 2006")
	}
	fmt.Fprintf(w, "Plan\t%s\n", plan)
	fmt.Fprintf(w, "Scopes\t%s\n", strings.Join(m.Scopes, " "))
	fmt.Fprintf(w, "API\t%s\n", a.api)
	fmt.Fprintf(w, "Token from\t%s\n", source)
	return w.Flush()
}

func (a *app) status(ctx context.Context) error {
	var s struct {
		Services     map[string]bool `json:"services"`
		Announcement *struct {
			Text  string `json:"text"`
			Level string `json:"level"`
		} `json:"announcement"`
		UserDomain string `json:"user_domain"`
		Tunnels    bool   `json:"tunnels"`
	}
	if err := a.client.do(ctx, "GET", "/api/v1/status", "", nil, &s); err != nil {
		return err
	}
	if !s.Tunnels {
		delete(s.Services, "new_tunnels")
		delete(s.Services, "tunnel_traffic")
	}
	if a.json {
		return a.printJSON(s)
	}
	if s.Announcement != nil {
		fmt.Fprintf(a.stdout, "Notice: %s\n\n", s.Announcement.Text)
	}
	keys := make([]string, 0, len(s.Services))
	for k := range s.Services {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	w := tabwriter.NewWriter(a.stdout, 0, 0, 3, ' ', 0)
	for _, k := range keys {
		state := "up"
		if !s.Services[k] {
			state = "paused"
		}
		fmt.Fprintf(w, "%s\t%s\n", strings.ReplaceAll(k, "_", " "), state)
	}
	return w.Flush()
}

func browse(url string) error {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", url)
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	default:
		if os.Getenv("DISPLAY") == "" && os.Getenv("WAYLAND_DISPLAY") == "" {
			return errors.New("no display")
		}
		cmd = exec.Command("xdg-open", url)
	}
	cmd.Stdout, cmd.Stderr = nil, nil
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() { _ = cmd.Wait() }()
	return nil
}
