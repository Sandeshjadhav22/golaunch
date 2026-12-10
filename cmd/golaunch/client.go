package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"golang.org/x/term"
)

// apiClient talks to a server's REST API with GOLAUNCH_SERVER and GOLAUNCH_TOKEN.
type apiClient struct {
	server string
	token  string
	http   *http.Client
}

func newClient() (*apiClient, error) {
	server := strings.TrimRight(os.Getenv("GOLAUNCH_SERVER"), "/")
	token := os.Getenv("GOLAUNCH_TOKEN")
	if server == "" || token == "" {
		return nil, errors.New("set GOLAUNCH_SERVER (e.g. https://golaunch.example.com) and GOLAUNCH_TOKEN (create one under Settings in the web UI)")
	}
	return &apiClient{server: server, token: token, http: &http.Client{Timeout: 60 * time.Second}}, nil
}

func (c *apiClient) do(method, path string, in, out any) error {
	var body io.Reader
	if in != nil {
		data, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(context.Background(), method, c.server+path, body)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		var e struct {
			Error string `json:"error"`
		}
		_ = json.NewDecoder(resp.Body).Decode(&e)
		if e.Error == "" {
			e.Error = resp.Status
		}
		return errors.New(e.Error)
	}
	if out != nil && resp.StatusCode != http.StatusNoContent {
		return json.NewDecoder(resp.Body).Decode(out)
	}
	return nil
}

type apiRepo struct {
	FullName  string    `json:"full_name"`
	Forge     string    `json:"forge"`
	CloneURL  string    `json:"clone_url"`
	Trusted   bool      `json:"trusted"`
	LastBuild *apiBuild `json:"last_build"`
}

type apiBuild struct {
	Number     int64  `json:"number"`
	DeployTo   string `json:"deploy_to,omitempty"`
	DeployKind string `json:"deploy_kind,omitempty"`
	Status     string `json:"status"`
	Event      string `json:"event"`
	Branch     string `json:"branch"`
	Commit     string `json:"commit"`
	Message    string `json:"message"`
	Author     string `json:"author"`
	Error      string `json:"error"`
	CreatedAt  int64  `json:"created_at"`
	StartedAt  int64  `json:"started_at"`
	FinishedAt int64  `json:"finished_at"`
}

// printJSON writes v as indented JSON to stdout.
func printJSON(v any) error {
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

// takeJSON removes a --json flag from anywhere in args.
func takeJSON(args []string) (bool, []string) {
	out := make([]string, 0, len(args))
	found := false
	for _, a := range args {
		if a == "--json" || a == "-json" {
			found = true
			continue
		}
		out = append(out, a)
	}
	return found, out
}

func table() *tabwriter.Writer { return tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0) }

func sub(args []string, usage string) (string, []string, error) {
	if len(args) == 0 || args[0] == "-h" || args[0] == "--help" {
		fmt.Fprint(os.Stderr, usage)
		return "", nil, &exitError{code: 2}
	}
	return args[0], args[1:], nil
}

func repoPath(repo string) (string, error) {
	if strings.Count(repo, "/") != 1 {
		return "", fmt.Errorf("repository must look like owner/name, got %q", repo)
	}
	return "/api/repos/" + repo, nil
}

// ---------- golaunch repo ----------

const repoUsage = `Usage:
  golaunch repo list
  golaunch repo add owner/name                       activate a GitHub repository (as the token's user)
  golaunch repo add owner/name --url <clone url>     add any git repository (admins)
  golaunch repo remove owner/name
  golaunch repo trust owner/name [--off]             allow steps with docker: true (admins)
`

func runRepo(args []string) error {
	asJSON, args := takeJSON(args)
	cmd, rest, err := sub(args, repoUsage)
	if err != nil {
		return err
	}
	c, err := newClient()
	if err != nil {
		return err
	}
	switch cmd {
	case "list", "ls":
		if asJSON {
			var raw any
			if err := c.do("GET", "/api/repos", nil, &raw); err != nil {
				return err
			}
			return printJSON(raw)
		}
		var repos []apiRepo
		if err := c.do("GET", "/api/repos", nil, &repos); err != nil {
			return err
		}
		w := table()
		fmt.Fprintln(w, "REPOSITORY\tTYPE\tLAST BUILD\tSTATUS\tBRANCH")
		for _, r := range repos {
			last, status, branch := "-", "-", "-"
			if b := r.LastBuild; b != nil {
				last, status, branch = "#"+strconv.FormatInt(b.Number, 10), b.Status, b.Branch
			}
			fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\n", r.FullName, r.Forge, last, status, branch)
		}
		return w.Flush()
	case "add":
		fs := flag.NewFlagSet("repo add", flag.ExitOnError)
		cloneURL := fs.String("url", "", "clone URL for a plain git repository")
		branch := fs.String("branch", "", "default branch")
		name, err := firstArg(fs, rest, "golaunch repo add owner/name")
		if err != nil {
			return err
		}
		var r map[string]any
		if err := c.do("POST", "/api/repos", map[string]string{"full_name": name, "clone_url": *cloneURL, "default_branch": *branch}, &r); err != nil {
			return err
		}
		if asJSON {
			return printJSON(r)
		}
		fmt.Printf("Added %s\n", r["full_name"])
		return nil
	case "remove", "rm":
		if len(rest) != 1 {
			return errors.New("usage: golaunch repo remove owner/name")
		}
		p, err := repoPath(rest[0])
		if err != nil {
			return err
		}
		if err := c.do("DELETE", p, nil, nil); err != nil {
			return err
		}
		fmt.Printf("Removed %s\n", rest[0])
		return nil
	case "trust":
		fs := flag.NewFlagSet("repo trust", flag.ExitOnError)
		off := fs.Bool("off", false, "remove trust")
		name, err := firstArg(fs, rest, "golaunch repo trust owner/name [--off]")
		if err != nil {
			return err
		}
		p, err := repoPath(name)
		if err != nil {
			return err
		}
		if err := c.do("PATCH", p, map[string]bool{"trusted": !*off}, nil); err != nil {
			return err
		}
		fmt.Printf("%s trusted: %v\n", name, !*off)
		return nil
	default:
		fmt.Fprint(os.Stderr, repoUsage)
		return &exitError{code: 2}
	}
}

// firstArg parses flags that may come before or after a single positional argument.
func firstArg(fs *flag.FlagSet, args []string, usage string) (string, error) {
	var pos []string
	for len(args) > 0 {
		_ = fs.Parse(args)
		args = fs.Args()
		if len(args) > 0 {
			pos = append(pos, args[0])
			args = args[1:]
		}
	}
	if len(pos) != 1 {
		return "", errors.New("usage: " + usage)
	}
	return pos[0], nil
}

// ---------- golaunch build ----------

const buildUsage = `Usage (add --json to any command for machine-readable output):
  golaunch build list owner/name
  golaunch build start owner/name [--branch main] [--wait]
  golaunch build info owner/name <number>
  golaunch build logs owner/name <number>
  golaunch build restart owner/name <number>
  golaunch build cancel owner/name <number>
`

func runBuild(args []string) error {
	asJSON, args := takeJSON(args)
	cmd, rest, err := sub(args, buildUsage)
	if err != nil {
		return err
	}
	c, err := newClient()
	if err != nil {
		return err
	}
	switch cmd {
	case "list", "ls":
		if len(rest) != 1 {
			return errors.New("usage: golaunch build list owner/name")
		}
		p, err := repoPath(rest[0])
		if err != nil {
			return err
		}
		if asJSON {
			var raw any
			if err := c.do("GET", p+"/builds", nil, &raw); err != nil {
				return err
			}
			return printJSON(raw)
		}
		var builds []apiBuild
		if err := c.do("GET", p+"/builds", nil, &builds); err != nil {
			return err
		}
		w := table()
		fmt.Fprintln(w, "#\tSTATUS\tEVENT\tBRANCH\tCOMMIT\tMESSAGE\tSTARTED")
		for _, b := range builds {
			fmt.Fprintf(w, "%d\t%s\t%s\t%s\t%s\t%s\t%s\n", b.Number, b.Status, b.Event, b.Branch, shortSHA(b.Commit), clip(b.Message, 50), since(b.CreatedAt))
		}
		return w.Flush()
	case "start":
		fs := flag.NewFlagSet("build start", flag.ExitOnError)
		branch := fs.String("branch", "", "branch to build (default: the repository's default branch)")
		wait := fs.Bool("wait", false, "wait for the build to finish and exit 1 if it failed")
		name, err := firstArg(fs, rest, "golaunch build start owner/name [--branch main] [--wait]")
		if err != nil {
			return err
		}
		p, err := repoPath(name)
		if err != nil {
			return err
		}
		var b apiBuild
		if err := c.do("POST", p+"/builds", map[string]string{"branch": *branch}, &b); err != nil {
			return err
		}
		if *wait {
			if !asJSON {
				fmt.Printf("Started build #%d on %s\n", b.Number, b.Branch)
			}
			return waitBuild(c, p, b.Number, asJSON)
		}
		if asJSON {
			return printJSON(b)
		}
		fmt.Printf("Started build #%d on %s\n", b.Number, b.Branch)
		return nil
	case "info", "logs", "restart", "cancel":
		if len(rest) != 2 {
			return fmt.Errorf("usage: golaunch build %s owner/name <number>", cmd)
		}
		p, err := repoPath(rest[0])
		if err != nil {
			return err
		}
		n, err := strconv.ParseInt(rest[1], 10, 64)
		if err != nil {
			return fmt.Errorf("bad build number %q", rest[1])
		}
		bp := fmt.Sprintf("%s/builds/%d", p, n)
		switch cmd {
		case "info":
			if asJSON {
				var raw any
				if err := c.do("GET", bp, nil, &raw); err != nil {
					return err
				}
				return printJSON(raw)
			}
			return printBuild(c, bp)
		case "logs":
			return printLogs(c, bp, asJSON)
		case "restart":
			var b apiBuild
			if err := c.do("POST", bp+"/restart", nil, &b); err != nil {
				return err
			}
			if asJSON {
				return printJSON(b)
			}
			fmt.Printf("Started build #%d\n", b.Number)
			return nil
		default:
			var b apiBuild
			if err := c.do("POST", bp+"/cancel", nil, &b); err != nil {
				return err
			}
			if asJSON {
				return printJSON(b)
			}
			fmt.Printf("Build #%d: %s\n", b.Number, b.Status)
			return nil
		}
	default:
		fmt.Fprint(os.Stderr, buildUsage)
		return &exitError{code: 2}
	}
}

type apiStep struct {
	Num      int    `json:"num"`
	Name     string `json:"name"`
	Status   string `json:"status"`
	ExitCode int    `json:"exit_code"`
}

func getBuild(c *apiClient, bp string) (apiBuild, []apiStep, error) {
	var out struct {
		Build apiBuild  `json:"build"`
		Steps []apiStep `json:"steps"`
	}
	err := c.do("GET", bp, nil, &out)
	return out.Build, out.Steps, err
}

func printBuild(c *apiClient, bp string) error {
	b, steps, err := getBuild(c, bp)
	if err != nil {
		return err
	}
	fmt.Printf("Build #%d  %s\n%s  %s  %s  %s\n", b.Number, strings.ToUpper(b.Status), b.Event, b.Branch, shortSHA(b.Commit), b.Message)
	if b.Error != "" {
		fmt.Println("Error:", b.Error)
	}
	w := table()
	for _, s := range steps {
		extra := ""
		if s.ExitCode != 0 {
			extra = fmt.Sprintf("exit %d", s.ExitCode)
		}
		fmt.Fprintf(w, "  %d\t%s\t%s\t%s\n", s.Num, s.Name, s.Status, extra)
	}
	return w.Flush()
}

func printLogs(c *apiClient, bp string, asJSON bool) error {
	_, steps, err := getBuild(c, bp)
	if err != nil {
		return err
	}
	type stepLogs struct {
		Step     int      `json:"step"`
		Name     string   `json:"name"`
		Status   string   `json:"status"`
		ExitCode int      `json:"exit_code"`
		Lines    []string `json:"lines"`
	}
	out := []stepLogs{}
	for _, s := range steps {
		var lines []struct {
			Text string `json:"text"`
		}
		if err := c.do("GET", fmt.Sprintf("%s/logs/%d", bp, s.Num), nil, &lines); err != nil {
			return err
		}
		sl := stepLogs{Step: s.Num, Name: s.Name, Status: s.Status, ExitCode: s.ExitCode, Lines: []string{}}
		for _, l := range lines {
			sl.Lines = append(sl.Lines, l.Text)
		}
		if asJSON {
			out = append(out, sl)
			continue
		}
		fmt.Printf("── %s (%s)\n", s.Name, s.Status)
		for _, l := range sl.Lines {
			fmt.Println(l)
		}
	}
	if asJSON {
		return printJSON(out)
	}
	return nil
}

func waitBuild(c *apiClient, repoAPI string, number int64, asJSON bool) error {
	bp := fmt.Sprintf("%s/builds/%d", repoAPI, number)
	last := ""
	for {
		b, steps, err := getBuild(c, bp)
		if err != nil {
			return err
		}
		if b.Status != last && !asJSON {
			if b.Status == "blocked" {
				fmt.Println("  waiting for approval (golaunch approve, or the web UI)")
			} else {
				fmt.Printf("  %s\n", b.Status)
			}
		}
		last = b.Status
		if b.Status == "pending" || b.Status == "running" || b.Status == "blocked" {
			time.Sleep(2 * time.Second)
			continue
		}
		if asJSON {
			_ = printJSON(map[string]any{"build": b, "steps": steps})
		} else if b.Error != "" {
			fmt.Println("  " + b.Error)
		}
		if b.Status == "success" || b.Status == "skipped" {
			return nil
		}
		return &exitError{code: 1}
	}
}

// ---------- golaunch secret ----------

const secretUsage = `Usage:
  golaunch secret list owner/name
  golaunch secret add owner/name NAME [--value v]    reads the value from stdin or a prompt if --value is not given
  golaunch secret rm owner/name NAME
`

func runSecret(args []string) error {
	asJSON, args := takeJSON(args)
	cmd, rest, err := sub(args, secretUsage)
	if err != nil {
		return err
	}
	c, err := newClient()
	if err != nil {
		return err
	}
	switch cmd {
	case "list", "ls":
		if len(rest) != 1 {
			return errors.New("usage: golaunch secret list owner/name")
		}
		p, err := repoPath(rest[0])
		if err != nil {
			return err
		}
		var list []struct {
			Name      string `json:"name"`
			UpdatedAt int64  `json:"updated_at"`
		}
		if err := c.do("GET", p+"/secrets", nil, &list); err != nil {
			return err
		}
		if asJSON {
			return printJSON(list)
		}
		w := table()
		fmt.Fprintln(w, "NAME\tUPDATED")
		for _, s := range list {
			fmt.Fprintf(w, "%s\t%s\n", s.Name, since(s.UpdatedAt))
		}
		return w.Flush()
	case "add", "set":
		fs := flag.NewFlagSet("secret add", flag.ExitOnError)
		value := fs.String("value", "", "secret value (avoid: it ends up in your shell history)")
		var pos []string
		for len(rest) > 0 {
			_ = fs.Parse(rest)
			rest = fs.Args()
			if len(rest) > 0 {
				pos, rest = append(pos, rest[0]), rest[1:]
			}
		}
		if len(pos) != 2 {
			return errors.New("usage: golaunch secret add owner/name NAME [--value v]")
		}
		p, err := repoPath(pos[0])
		if err != nil {
			return err
		}
		v := *value
		if v == "" {
			if v, err = readSecretValue(pos[1]); err != nil {
				return err
			}
		}
		if err := c.do("PUT", p+"/secrets/"+url.PathEscape(pos[1]), map[string]string{"value": v}, nil); err != nil {
			return err
		}
		if asJSON {
			return printJSON(map[string]any{"saved": pos[1]})
		}
		fmt.Printf("Saved %s\n", pos[1])
		return nil
	case "rm", "remove", "delete":
		if len(rest) != 2 {
			return errors.New("usage: golaunch secret rm owner/name NAME")
		}
		p, err := repoPath(rest[0])
		if err != nil {
			return err
		}
		if err := c.do("DELETE", p+"/secrets/"+url.PathEscape(rest[1]), nil, nil); err != nil {
			return err
		}
		if asJSON {
			return printJSON(map[string]any{"deleted": rest[1]})
		}
		fmt.Printf("Deleted %s\n", rest[1])
		return nil
	default:
		fmt.Fprint(os.Stderr, secretUsage)
		return &exitError{code: 2}
	}
}

// readSecretValue prompts without echo on a terminal, or reads all of stdin when piped.
func readSecretValue(name string) (string, error) {
	fd := int(os.Stdin.Fd())
	if term.IsTerminal(fd) {
		fmt.Fprintf(os.Stderr, "Value for %s: ", name)
		b, err := term.ReadPassword(fd)
		fmt.Fprintln(os.Stderr)
		return string(b), err
	}
	b, err := io.ReadAll(os.Stdin)
	return strings.TrimRight(string(b), "\r\n"), err
}

// ---------- small helpers ----------

func shortSHA(s string) string {
	if len(s) > 7 {
		return s[:7]
	}
	return s
}

func clip(s string, n int) string {
	if len([]rune(s)) <= n {
		return s
	}
	return string([]rune(s)[:n-1]) + "…"
}

func since(unix int64) string {
	if unix == 0 {
		return "-"
	}
	d := time.Since(time.Unix(unix, 0)).Round(time.Second)
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return fmt.Sprintf("%dm ago", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh ago", int(d.Hours()))
	default:
		return fmt.Sprintf("%dd ago", int(d.Hours()/24))
	}
}

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func envInt(key string, fallback int) int {
	if n, err := strconv.Atoi(os.Getenv(key)); err == nil {
		return n
	}
	return fallback
}
