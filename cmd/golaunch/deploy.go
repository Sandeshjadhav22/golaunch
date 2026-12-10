package main

import (
	"errors"
	"flag"
	"fmt"
	"net/url"
	"os"
	"strconv"
	"strings"
)

// positional parses flags that may appear anywhere and returns the other arguments.
func positional(fs *flag.FlagSet, args []string) []string {
	var pos []string
	for len(args) > 0 {
		_ = fs.Parse(args)
		args = fs.Args()
		if len(args) > 0 {
			pos, args = append(pos, args[0]), args[1:]
		}
	}
	return pos
}

type apiDeployment struct {
	ID          int64  `json:"id"`
	Environment string `json:"environment"`
	BuildNumber int64  `json:"build_number"`
	Commit      string `json:"commit"`
	Message     string `json:"message"`
	Branch      string `json:"branch"`
	Kind        string `json:"kind"`
	Status      string `json:"status"`
	StartedBy   string `json:"started_by"`
	ApprovedBy  string `json:"approved_by"`
	CreatedAt   int64  `json:"created_at"`
}

// ---------- golaunch deploy ----------

const deployUsage = `Usage:
  golaunch deploy owner/name [build] --to <environment> [--wait] [--json]

Deploys a successful build's commit to an environment. Without a build number it deploys the newest
successful build of the environment's branch (or the default branch). Deploying a deploy build (for
example what's on staging) to another environment is a promotion. Protected environments wait for
someone to approve.
`

func runDeploy(args []string) error {
	fs := flag.NewFlagSet("deploy", flag.ExitOnError)
	to := fs.String("to", "", "environment to deploy to")
	wait := fs.Bool("wait", false, "wait until the deploy finishes; exit 1 if it fails or is declined")
	asJSON := fs.Bool("json", false, "print the deploy build as JSON")
	fs.Usage = func() { fmt.Fprint(os.Stderr, deployUsage) }
	pos := positional(fs, args)
	if len(pos) < 1 || len(pos) > 2 || *to == "" {
		fmt.Fprint(os.Stderr, deployUsage)
		return &exitError{code: 2}
	}
	p, err := repoPath(pos[0])
	if err != nil {
		return err
	}
	body := map[string]any{"environment": *to}
	if len(pos) == 2 {
		n, err := strconv.ParseInt(strings.TrimPrefix(pos[1], "#"), 10, 64)
		if err != nil {
			return fmt.Errorf("bad build number %q", pos[1])
		}
		body["build"] = n
	}
	c, err := newClient()
	if err != nil {
		return err
	}
	var b apiBuild
	if err := c.do("POST", p+"/deployments", body, &b); err != nil {
		return err
	}
	return reportDeploy(c, p, b, *wait, *asJSON)
}

func reportDeploy(c *apiClient, repoAPI string, b apiBuild, wait, asJSON bool) error {
	if !asJSON {
		fmt.Printf("Build #%d: %s\n", b.Number, b.Message)
		if b.Status == "blocked" {
			fmt.Printf("Waiting for approval: golaunch approve %s %d\n", strings.TrimPrefix(repoAPI, "/api/repos/"), b.Number)
		}
	}
	if wait {
		return waitBuild(c, repoAPI, b.Number, asJSON)
	}
	if asJSON {
		return printJSON(b)
	}
	return nil
}

// ---------- golaunch approve / decline ----------

func runDecision(args []string, action string) error {
	asJSON, args := takeJSON(args)
	if len(args) != 2 {
		fmt.Fprintf(os.Stderr, "Usage: golaunch %s owner/name <build number> [--json]\n", action)
		return &exitError{code: 2}
	}
	p, err := repoPath(args[0])
	if err != nil {
		return err
	}
	n, err := strconv.ParseInt(strings.TrimPrefix(args[1], "#"), 10, 64)
	if err != nil {
		return fmt.Errorf("bad build number %q", args[1])
	}
	c, err := newClient()
	if err != nil {
		return err
	}
	var b apiBuild
	if err := c.do("POST", fmt.Sprintf("%s/builds/%d/%s", p, n, action), nil, &b); err != nil {
		return err
	}
	if asJSON {
		return printJSON(b)
	}
	fmt.Printf("Build #%d: %s\n", b.Number, b.Status)
	return nil
}

// ---------- golaunch rollback ----------

const rollbackUsage = `Usage:
  golaunch rollback owner/name --env <environment> [--to <deployment id>] [--wait] [--json]

Redeploys an earlier successful deployment. Without --to it goes back to the newest successful
deployment whose commit differs from what's live now. See ids with: golaunch deployments owner/name
`

func runRollback(args []string) error {
	fs := flag.NewFlagSet("rollback", flag.ExitOnError)
	env := fs.String("env", "", "environment to roll back")
	to := fs.Int64("to", 0, "deployment id to go back to")
	wait := fs.Bool("wait", false, "wait until the rollback finishes")
	asJSON := fs.Bool("json", false, "print the rollback build as JSON")
	fs.Usage = func() { fmt.Fprint(os.Stderr, rollbackUsage) }
	pos := positional(fs, args)
	if len(pos) != 1 || *env == "" {
		fmt.Fprint(os.Stderr, rollbackUsage)
		return &exitError{code: 2}
	}
	p, err := repoPath(pos[0])
	if err != nil {
		return err
	}
	c, err := newClient()
	if err != nil {
		return err
	}
	body := map[string]any{}
	if *to > 0 {
		body["deployment"] = *to
	}
	var b apiBuild
	if err := c.do("POST", p+"/environments/"+url.PathEscape(*env)+"/rollback", body, &b); err != nil {
		return err
	}
	return reportDeploy(c, p, b, *wait, *asJSON)
}

// ---------- golaunch deployments ----------

func runDeployments(args []string) error {
	fs := flag.NewFlagSet("deployments", flag.ExitOnError)
	env := fs.String("env", "", "only this environment")
	asJSON := fs.Bool("json", false, "print as JSON")
	pos := positional(fs, args)
	if len(pos) != 1 {
		fmt.Fprintln(os.Stderr, "Usage: golaunch deployments owner/name [--env production] [--json]")
		return &exitError{code: 2}
	}
	p, err := repoPath(pos[0])
	if err != nil {
		return err
	}
	c, err := newClient()
	if err != nil {
		return err
	}
	q := ""
	if *env != "" {
		q = "?environment=" + url.QueryEscape(*env)
	}
	var list []apiDeployment
	if err := c.do("GET", p+"/deployments"+q, nil, &list); err != nil {
		return err
	}
	if *asJSON {
		return printJSON(list)
	}
	w := table()
	fmt.Fprintln(w, "ID\tENVIRONMENT\tSTATUS\tKIND\tBUILD\tCOMMIT\tBY\tAPPROVED BY\tWHEN")
	for _, d := range list {
		fmt.Fprintf(w, "%d\t%s\t%s\t%s\t#%d\t%s\t%s\t%s\t%s\n", d.ID, d.Environment, d.Status, d.Kind, d.BuildNumber,
			shortSHA(d.Commit), dash(d.StartedBy), dash(d.ApprovedBy), since(d.CreatedAt))
	}
	return w.Flush()
}

func dash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

// ---------- golaunch env ----------

const envUsage = `Usage:
  golaunch env list owner/name [--json]
  golaunch env set  owner/name <environment> [--require-approval=true|false] [--approvers a,b]
                    [--branches main,release/*] [--self-approval=true|false]
  golaunch env secret list owner/name <environment>
  golaunch env secret add  owner/name <environment> NAME     (value from stdin or a prompt)
  golaunch env secret rm   owner/name <environment> NAME
`

func runEnv(args []string) error {
	asJSON, args := takeJSON(args)
	if len(args) == 0 {
		fmt.Fprint(os.Stderr, envUsage)
		return &exitError{code: 2}
	}
	c, err := newClient()
	if err != nil {
		return err
	}
	switch args[0] {
	case "list", "ls":
		if len(args) != 2 {
			return errors.New("usage: golaunch env list owner/name")
		}
		p, err := repoPath(args[1])
		if err != nil {
			return err
		}
		var envs []struct {
			Name            string         `json:"name"`
			RequireApproval bool           `json:"require_approval"`
			Approvers       []string       `json:"approvers"`
			Branches        []string       `json:"branches"`
			Waiting         int            `json:"waiting"`
			Current         *apiDeployment `json:"current"`
		}
		if asJSON {
			var raw any
			if err := c.do("GET", p+"/environments", nil, &raw); err != nil {
				return err
			}
			return printJSON(raw)
		}
		if err := c.do("GET", p+"/environments", nil, &envs); err != nil {
			return err
		}
		w := table()
		fmt.Fprintln(w, "ENVIRONMENT\tAPPROVAL\tBRANCHES\tLIVE\tDEPLOYED\tWAITING")
		for _, e := range envs {
			approval := "no"
			if e.RequireApproval {
				approval = "yes"
				if len(e.Approvers) > 0 {
					approval += " (" + strings.Join(e.Approvers, ",") + ")"
				}
			}
			live, when := "-", "-"
			if e.Current != nil {
				live, when = fmt.Sprintf("%s (#%d)", shortSHA(e.Current.Commit), e.Current.BuildNumber), since(e.Current.CreatedAt)
			}
			fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%d\n", e.Name, approval, dash(strings.Join(e.Branches, ",")), live, when, e.Waiting)
		}
		return w.Flush()
	case "set":
		fs := flag.NewFlagSet("env set", flag.ExitOnError)
		approval := fs.String("require-approval", "", "true or false")
		approvers := fs.String("approvers", "\x00", "comma-separated logins (empty: anyone who manages the repository)")
		branches := fs.String("branches", "\x00", "comma-separated branch patterns (empty: any branch)")
		self := fs.String("self-approval", "", "true or false: may people approve their own deploys?")
		pos := positional(fs, args[1:])
		if len(pos) != 2 {
			fmt.Fprint(os.Stderr, envUsage)
			return &exitError{code: 2}
		}
		p, err := repoPath(pos[0])
		if err != nil {
			return err
		}
		body := map[string]any{}
		for key, v := range map[string]string{"require_approval": *approval, "allow_self_approval": *self} {
			if v != "" {
				b, err := strconv.ParseBool(v)
				if err != nil {
					return fmt.Errorf("%s must be true or false", key)
				}
				body[key] = b
			}
		}
		if *approvers != "\x00" {
			body["approvers"] = splitComma(*approvers)
		}
		if *branches != "\x00" {
			body["branches"] = splitComma(*branches)
		}
		var out map[string]any
		if err := c.do("PUT", p+"/environments/"+url.PathEscape(pos[1]), body, &out); err != nil {
			return err
		}
		if asJSON {
			return printJSON(out)
		}
		fmt.Printf("Saved %s: approval %v, approvers %v, branches %v, self-approval %v\n",
			out["name"], out["require_approval"], out["approvers"], out["branches"], out["allow_self_approval"])
		return nil
	case "secret", "secrets":
		if len(args) < 4 {
			fmt.Fprint(os.Stderr, envUsage)
			return &exitError{code: 2}
		}
		p, err := repoPath(args[2])
		if err != nil {
			return err
		}
		base := p + "/environments/" + url.PathEscape(args[3]) + "/secrets"
		switch args[1] {
		case "list", "ls":
			var list []struct {
				Name      string `json:"name"`
				UpdatedAt int64  `json:"updated_at"`
			}
			if err := c.do("GET", base, nil, &list); err != nil {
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
			if len(args) != 5 {
				return errors.New("usage: golaunch env secret add owner/name <environment> NAME")
			}
			v, err := readSecretValue(args[4])
			if err != nil {
				return err
			}
			if err := c.do("PUT", base+"/"+url.PathEscape(args[4]), map[string]string{"value": v}, nil); err != nil {
				return err
			}
			if asJSON {
				return printJSON(map[string]any{"saved": args[4], "environment": args[3]})
			}
			fmt.Printf("Saved %s for %s\n", args[4], args[3])
			return nil
		case "rm", "remove", "delete":
			if len(args) != 5 {
				return errors.New("usage: golaunch env secret rm owner/name <environment> NAME")
			}
			if err := c.do("DELETE", base+"/"+url.PathEscape(args[4]), nil, nil); err != nil {
				return err
			}
			if asJSON {
				return printJSON(map[string]any{"deleted": args[4], "environment": args[3]})
			}
			fmt.Printf("Deleted %s from %s\n", args[4], args[3])
			return nil
		}
	}
	fmt.Fprint(os.Stderr, envUsage)
	return &exitError{code: 2}
}

func splitComma(s string) []string {
	out := []string{}
	for _, p := range strings.Split(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}
