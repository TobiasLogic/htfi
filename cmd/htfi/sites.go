package main

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"text/tabwriter"
	"time"
)

const projectFile = "htfi.json"

type project struct {
	Site string `json:"site"`
	Dir  string `json:"dir"`
	SPA  bool   `json:"spa,omitempty"`
}

type siteFlags struct {
	site string
	prod bool
	spa  bool
}

type site struct {
	Name         string `json:"name"`
	URL          string `json:"url"`
	Status       string `json:"status"`
	StatusReason string `json:"status_reason"`
	LiveDeploy   string `json:"live_deploy"`
	CreatedAt    int64  `json:"created_at"`
}

type deploy struct {
	ID          string `json:"id"`
	Site        string `json:"site"`
	URL         string `json:"url"`
	Status      string `json:"status"`
	Production  bool   `json:"production"`
	Live        bool   `json:"live"`
	Source      string `json:"source"`
	CommitSHA   string `json:"commit_sha"`
	FileCount   int    `json:"file_count"`
	TotalBytes  int64  `json:"total_bytes"`
	HeldReason  string `json:"held_reason"`
	CreatedAt   int64  `json:"created_at"`
	FinalizedAt *int64 `json:"finalized_at"`
	Log         string `json:"log"`
	SiteURL     string `json:"site_url,omitempty"`
}

func readProject(dir string) (*project, error) {
	b, err := os.ReadFile(filepath.Join(dir, projectFile))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var p project
	if err := json.Unmarshal(b, &p); err != nil {
		return nil, fmt.Errorf("%s: %w", projectFile, err)
	}
	return &p, nil
}

// siteName picks the site from --site, then htfi.json.
func (a *app) siteName() (string, error) {
	if a.site.site != "" {
		return strings.ToLower(a.site.site), nil
	}
	p, err := readProject(".")
	if err != nil {
		return "", err
	}
	if p == nil || p.Site == "" {
		return "", &usageError{msg: "no site given. Pass --site <name>, or run htfi init in your project folder"}
	}
	a.siteFromFile = p.Site
	return p.Site, nil
}

func count(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return fmt.Sprintf("%d %ss", n, noun)
}

func sizeText(n int64) string {
	switch {
	case n >= 1<<30:
		return fmt.Sprintf("%.1f GB", float64(n)/(1<<30))
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.1f KB", float64(n)/(1<<10))
	}
	return fmt.Sprintf("%d B", n)
}

func (a *app) sites(ctx context.Context) error {
	if len(a.args) == 0 {
		return &usageError{msg: "usage: htfi sites list|create|delete"}
	}
	sub := a.args[0]
	a.args = a.args[1:]
	tok, _, err := a.token()
	if err != nil {
		return err
	}
	switch sub {
	case "list", "ls":
		if err := a.need(0, "sites list"); err != nil {
			return err
		}
		var out struct {
			Sites []site `json:"sites"`
			Usage struct {
				StorageBytes   int64 `json:"storage_bytes"`
				BandwidthBytes int64 `json:"bandwidth_bytes_month"`
			} `json:"usage"`
			Limits map[string]int64 `json:"limits"`
		}
		if err := a.client.do(ctx, "GET", "/api/v1/sites", tok, nil, &out); err != nil {
			return err
		}
		if a.json {
			return a.printJSON(out)
		}
		if len(out.Sites) == 0 {
			fmt.Fprintln(a.stdout, "No sites yet. Run htfi init in a project folder, or htfi sites create <name>.")
			return nil
		}
		tw := tabwriter.NewWriter(a.stdout, 0, 4, 2, ' ', 0)
		fmt.Fprintln(tw, "NAME\tURL\tSTATUS\tLIVE")
		for _, s := range out.Sites {
			live := s.LiveDeploy
			if live == "" {
				live = "-"
			}
			fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n", s.Name, s.URL, strings.ReplaceAll(s.Status, "_", " "), live)
		}
		tw.Flush()
		fmt.Fprintf(a.stdout, "\nStorage %s of %s. Bandwidth this month %s of %s.\n", sizeText(out.Usage.StorageBytes), sizeText(out.Limits["storage_bytes"]),
			sizeText(out.Usage.BandwidthBytes), sizeText(out.Limits["bandwidth_bytes_month"]))
		return nil
	case "create":
		if err := a.need(1, "sites create <name>"); err != nil {
			return err
		}
		var out struct {
			Site site `json:"site"`
		}
		if err := a.client.do(ctx, "POST", "/api/v1/sites", tok, map[string]string{"name": a.args[0]}, &out); err != nil {
			return err
		}
		if a.json {
			return a.printJSON(out.Site)
		}
		fmt.Fprintf(a.stdout, "Created %s. It goes live at %s after your first production deploy.\n", out.Site.Name, out.Site.URL)
		return nil
	case "delete", "rm":
		if err := a.need(1, "sites delete <name>"); err != nil {
			return err
		}
		name := strings.ToLower(a.args[0])
		if err := a.confirm("This deletes "+name+", every deploy of it, and any token bound to it. The name stays held for you for a while.", name); err != nil {
			return err
		}
		if err := a.client.do(ctx, "DELETE", "/api/v1/sites/"+url.PathEscape(name), tok, nil, nil); err != nil {
			return err
		}
		if a.json {
			return a.printJSON(map[string]any{"deleted": name})
		}
		fmt.Fprintf(a.stdout, "Deleted %s.\n", name)
		return nil
	}
	return &usageError{msg: "usage: htfi sites list|create|delete"}
}

var outputDirs = []string{"dist", "build", "out", "public", "_site", "site"}

func guessDir() string {
	for _, d := range outputDirs {
		if fi, err := os.Stat(filepath.Join(d, "index.html")); err == nil && !fi.IsDir() {
			return d
		}
	}
	for _, d := range outputDirs {
		if fi, err := os.Stat(d); err == nil && fi.IsDir() {
			return d
		}
	}
	return "."
}

var nameJunk = regexp.MustCompile(`[^a-z0-9-]+`)

func guessName() string {
	wd, _ := os.Getwd()
	n := nameJunk.ReplaceAllString(strings.ToLower(filepath.Base(wd)), "-")
	return strings.Trim(strings.ReplaceAll(n, "--", "-"), "-")
}

func interactive() bool {
	fi, err := os.Stdin.Stat()
	return err == nil && fi.Mode()&os.ModeCharDevice != 0 && os.Getenv("HTFI_TOKEN") == ""
}

func (a *app) ask(prompt, def string) string {
	if a.yes || !interactive() {
		return def
	}
	fmt.Fprintf(a.stderr, "%s [%s]: ", prompt, def)
	line, _ := bufio.NewReader(os.Stdin).ReadString('\n')
	if line = strings.TrimSpace(line); line != "" {
		return line
	}
	return def
}

// init links the current folder to a site: it reuses one the account owns, or creates it.
func (a *app) init(ctx context.Context) error {
	if len(a.args) > 0 {
		return &usageError{msg: "usage: htfi init [--site name] [--spa]"}
	}
	if p, err := readProject("."); err != nil {
		return err
	} else if p != nil {
		return fmt.Errorf("this folder is already linked to %s (%s). Edit or delete it to change that", p.Site, projectFile)
	}
	tok, _, err := a.token()
	if err != nil {
		return err
	}
	name := strings.ToLower(a.site.site)
	if name == "" {
		name = strings.ToLower(a.ask("Site name", guessName()))
	}
	dir := a.ask("Folder with the built site", guessDir())
	var s struct {
		Site site `json:"site"`
	}
	linked := true
	err = a.client.do(ctx, "GET", "/api/v1/sites/"+url.PathEscape(name), tok, nil, &s)
	var ae *apiError
	if errors.As(err, &ae) && ae.Status == http.StatusNotFound {
		linked = false
		err = a.client.do(ctx, "POST", "/api/v1/sites", tok, map[string]string{"name": name}, &s)
	}
	if err != nil {
		return err
	}
	spa := a.site.spa
	if !spa && !a.yes && interactive() {
		spa = strings.HasPrefix(strings.ToLower(a.ask("Is this a single-page app that routes in the browser (React Router, Vue Router)? y/n", "n")), "y")
	}
	p := project{Site: s.Site.Name, Dir: filepath.ToSlash(dir), SPA: spa}
	b, _ := json.MarshalIndent(p, "", "  ")
	if err := os.WriteFile(projectFile, append(b, '\n'), 0o644); err != nil {
		return err
	}
	if a.json {
		return a.printJSON(map[string]any{"site": s.Site, "project": p, "created": !linked})
	}
	verb := "Created"
	if linked {
		verb = "Linked to"
	}
	fmt.Fprintf(a.stdout, "%s %s and wrote %s.\n", verb, s.Site.Name, projectFile)
	if spa {
		fmt.Fprintln(a.stdout, "Unknown paths will serve index.html, unless your build has its own _redirects.")
	}
	fmt.Fprintf(a.stdout, "Build your site, then run htfi deploy --prod to publish it at %s.\n", s.Site.URL)
	return nil
}

type localFile struct {
	path string
	abs  string
	hash string
	size int64
	data []byte
}

var skipNames = map[string]bool{".git": true, ".hg": true, ".svn": true, "node_modules": true, ".DS_Store": true, "Thumbs.db": true, "__MACOSX": true, projectFile: true}

// collect walks the output folder. It skips VCS folders, node_modules, OS junk and .env files, and never follows links.
func collect(root string, warn func(string)) ([]localFile, error) {
	var out []localFile
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, p)
		if rel == "." {
			return nil
		}
		name := d.Name()
		if skipNames[name] {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if strings.HasPrefix(name, ".env") {
			warn("skipped " + filepath.ToSlash(rel) + ": .env files often hold secrets")
			return nil
		}
		if d.Type()&fs.ModeSymlink != 0 {
			warn("skipped " + filepath.ToSlash(rel) + ": links aren't followed")
			return nil
		}
		if d.IsDir() {
			return nil
		}
		if !d.Type().IsRegular() {
			warn("skipped " + filepath.ToSlash(rel) + ": not a regular file")
			return nil
		}
		out = append(out, localFile{path: filepath.ToSlash(rel), abs: p})
		return nil
	})
	return out, err
}

func hashFile(f *localFile) error {
	src, err := os.Open(f.abs)
	if err != nil {
		return err
	}
	defer src.Close()
	h := sha256.New()
	n, err := io.Copy(h, src)
	if err != nil {
		return err
	}
	f.hash, f.size = hex.EncodeToString(h.Sum(nil)), n
	return nil
}

const spaRule = "/* /index.html 200\n"

func (a *app) deploy(ctx context.Context) error {
	if len(a.args) > 1 {
		return &usageError{msg: "usage: htfi deploy [dir] [--prod] [--site name]"}
	}
	proj, err := readProject(".")
	if err != nil {
		return err
	}
	name, err := a.siteName()
	if err != nil {
		return err
	}
	dir := "."
	switch {
	case len(a.args) == 1:
		dir = a.args[0]
	case proj != nil && proj.Dir != "":
		dir = proj.Dir
	}
	if fi, err := os.Stat(dir); err != nil || !fi.IsDir() {
		return fmt.Errorf("%s isn't a folder. Build your site first, or pass the output folder", dir)
	}
	tok, _, err := a.token()
	if err != nil {
		return err
	}
	files, err := collect(dir, func(m string) { fmt.Fprintln(a.stderr, "warning:", m) })
	if err != nil {
		return err
	}
	if len(files) == 0 {
		return fmt.Errorf("%s has no files to deploy", dir)
	}
	hasIndex, hasRedirects := false, false
	var total int64
	for i := range files {
		if err := hashFile(&files[i]); err != nil {
			return err
		}
		total += files[i].size
		hasIndex = hasIndex || files[i].path == "index.html"
		hasRedirects = hasRedirects || files[i].path == "_redirects"
	}
	if proj != nil && proj.SPA && !hasRedirects {
		sum := sha256.Sum256([]byte(spaRule))
		files = append(files, localFile{path: "_redirects", hash: hex.EncodeToString(sum[:]), size: int64(len(spaRule)), data: []byte(spaRule)})
	}
	if !hasIndex {
		fmt.Fprintln(a.stderr, "warning: there's no index.html at the top of "+dir+", so the site's home page will be a 404")
	}
	in := map[string]any{"production": a.site.prod, "source": "cli"}
	if os.Getenv("GITHUB_ACTIONS") == "true" {
		in["source"] = "action"
		if sha := os.Getenv("GITHUB_SHA"); sha != "" {
			in["commit_sha"] = strings.ToLower(sha)
		}
	}
	list := make([]map[string]any, 0, len(files))
	byHash := map[string]*localFile{}
	for i := range files {
		list = append(list, map[string]any{"path": files[i].path, "hash": files[i].hash, "size": files[i].size})
		byHash[files[i].hash] = &files[i]
	}
	in["files"] = list
	if !a.json {
		fmt.Fprintf(a.stderr, "Deploying %s (%s) from %s to %s\n", count(len(files), "file"), sizeText(total), dir, name)
	}
	var created struct {
		Deploy  deploy   `json:"deploy"`
		Missing []string `json:"missing"`
	}
	base := "/api/v1/sites/" + url.PathEscape(name)
	if err := a.client.do(ctx, "POST", base+"/deploys", tok, in, &created); err != nil {
		return err
	}
	if err := a.uploadAll(ctx, tok, base+"/deploys/"+created.Deploy.ID, created.Missing, byHash); err != nil {
		return err
	}
	var fin struct {
		Deploy deploy `json:"deploy"`
	}
	if err := a.client.doLong(ctx, "POST", base+"/deploys/"+created.Deploy.ID+"/finalize", tok, &fin); err != nil {
		return err
	}
	d := fin.Deploy
	if d.Live {
		var s struct {
			Site site `json:"site"`
		}
		if err := a.client.do(ctx, "GET", base, tok, nil, &s); err == nil {
			d.SiteURL = s.Site.URL
		}
	}
	if a.json {
		return a.printJSON(d)
	}
	switch {
	case d.Status == "held":
		fmt.Fprintf(a.stdout, "Deploy %s is waiting for a quick review: %s\nIt goes live once it's approved. You'll get a notification.\n", d.ID, d.HeldReason)
	case d.Live:
		fmt.Fprintf(a.stdout, "Live at %s\nThis deploy: %s\n", cmp.Or(d.SiteURL, d.URL), d.URL)
	default:
		fmt.Fprintf(a.stdout, "Preview ready at %s\nRun htfi rollback %s to make it live, or deploy with --prod.\n", d.URL, d.ID)
	}
	return nil
}

// uploadAll sends the missing files, four at a time. A busy server answers 503 with Retry-After, and the upload waits and tries again.
func (a *app) uploadAll(ctx context.Context, tok, base string, missing []string, byHash map[string]*localFile) error {
	if len(missing) == 0 {
		if !a.json {
			fmt.Fprintln(a.stderr, "Every file is already uploaded.")
		}
		return nil
	}
	var bytesTotal int64
	for _, h := range missing {
		f, ok := byHash[h]
		if !ok {
			return fmt.Errorf("the server asked for a file this deploy doesn't have (%s)", h)
		}
		bytesTotal += f.size
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	jobs := make(chan string)
	var done atomic.Int64
	var firstErr error
	var once sync.Once
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			for h := range jobs {
				if err := a.uploadOne(ctx, tok, base, byHash[h]); err != nil {
					once.Do(func() { firstErr = err; cancel() })
					return
				}
				n := done.Add(1)
				if !a.json && interactive() {
					fmt.Fprintf(a.stderr, "\rUploaded %d of %s", n, count(len(missing), "file"))
				}
			}
		})
	}
	for _, h := range missing {
		select {
		case jobs <- h:
		case <-ctx.Done():
		}
		if ctx.Err() != nil {
			break
		}
	}
	close(jobs)
	wg.Wait()
	if firstErr != nil {
		if !a.json && interactive() {
			fmt.Fprintln(a.stderr)
		}
		return firstErr
	}
	if !a.json {
		if interactive() {
			fmt.Fprintln(a.stderr)
		}
		fmt.Fprintf(a.stderr, "Uploaded %s (%s)\n", count(len(missing), "file"), sizeText(bytesTotal))
	}
	return ctx.Err()
}

func (a *app) uploadOne(ctx context.Context, tok, base string, f *localFile) error {
	for attempt := 0; ; attempt++ {
		var body io.ReadCloser
		if f.data != nil {
			body = io.NopCloser(bytes.NewReader(f.data))
		} else {
			src, err := os.Open(f.abs)
			if err != nil {
				return err
			}
			body = src
		}
		wait, err := a.client.put(ctx, base+"/files/"+f.hash, tok, body, f.size)
		body.Close()
		if err == nil {
			return nil
		}
		var ae *apiError
		retry := errors.As(err, &ae) && (ae.Code == "uploads_busy" || ae.Status == http.StatusTooManyRequests || ae.Status == http.StatusBadGateway || ae.Status == http.StatusGatewayTimeout)
		if !retry || attempt >= 8 {
			return fmt.Errorf("%s: %w", f.path, err)
		}
		if wait <= 0 {
			wait = time.Duration(1+attempt) * time.Second
		}
		select {
		case <-time.After(wait):
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

func (a *app) rollback(ctx context.Context) error {
	if err := a.need(1, "rollback <deploy> [--site name]"); err != nil {
		return err
	}
	name, err := a.siteName()
	if err != nil {
		return err
	}
	tok, _, err := a.token()
	if err != nil {
		return err
	}
	var out struct {
		Deploy deploy `json:"deploy"`
	}
	if err := a.client.do(ctx, "POST", "/api/v1/sites/"+url.PathEscape(name)+"/rollback", tok, map[string]string{"deploy": a.args[0]}, &out); err != nil {
		return err
	}
	if a.json {
		return a.printJSON(out.Deploy)
	}
	fmt.Fprintf(a.stdout, "%s now serves deploy %s.\n", name, out.Deploy.ID)
	return nil
}

func (a *app) deploys(ctx context.Context) error {
	if err := a.need(0, "deploys [--site name]"); err != nil {
		return err
	}
	name, err := a.siteName()
	if err != nil {
		return err
	}
	tok, _, err := a.token()
	if err != nil {
		return err
	}
	var out struct {
		Deploys []deploy `json:"deploys"`
	}
	if err := a.client.do(ctx, "GET", "/api/v1/sites/"+url.PathEscape(name)+"/deploys?limit=20", tok, nil, &out); err != nil {
		return err
	}
	if a.json {
		return a.printJSON(out.Deploys)
	}
	if len(out.Deploys) == 0 {
		fmt.Fprintln(a.stdout, "No deploys yet. Run htfi deploy.")
		return nil
	}
	tw := tabwriter.NewWriter(a.stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "ID\tSTATUS\tFILES\tSIZE\tSOURCE\tCREATED")
	for _, d := range out.Deploys {
		st := d.Status
		if d.Live {
			st = "live"
		}
		fmt.Fprintf(tw, "%s\t%s\t%d\t%s\t%s\t%s\n", d.ID, st, d.FileCount, sizeText(d.TotalBytes), d.Source, time.Unix(d.CreatedAt, 0).Format("2006-01-02 15:04"))
	}
	return tw.Flush()
}

func (a *app) logs(ctx context.Context) error {
	if len(a.args) > 1 {
		return &usageError{msg: "usage: htfi logs [deploy] [--site name]"}
	}
	name, err := a.siteName()
	if err != nil {
		return err
	}
	tok, _, err := a.token()
	if err != nil {
		return err
	}
	base := "/api/v1/sites/" + url.PathEscape(name) + "/deploys"
	id := ""
	if len(a.args) == 1 {
		id = a.args[0]
	} else {
		var out struct {
			Deploys []deploy `json:"deploys"`
		}
		if err := a.client.do(ctx, "GET", base+"?limit=1", tok, nil, &out); err != nil {
			return err
		}
		if len(out.Deploys) == 0 {
			return fmt.Errorf("%s has no deploys yet", name)
		}
		id = out.Deploys[0].ID
	}
	var out struct {
		Deploy deploy `json:"deploy"`
	}
	if err := a.client.do(ctx, "GET", base+"/"+url.PathEscape(id), tok, nil, &out); err != nil {
		return err
	}
	if a.json {
		return a.printJSON(out.Deploy)
	}
	d := out.Deploy
	fmt.Fprintf(a.stdout, "Deploy %s of %s: %s, %s, %s\n", d.ID, d.Site, d.Status, count(d.FileCount, "file"), sizeText(d.TotalBytes))
	fmt.Fprint(a.stdout, d.Log)
	return nil
}
