// Package github talks to GitHub: OAuth login, repositories, webhooks and commit statuses.
package github

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Client is a GitHub OAuth app plus the REST API.
type Client struct {
	// WebURL is github.com (or a GitHub Enterprise URL); APIURL is its REST API.
	WebURL       string
	APIURL       string
	ClientID     string
	ClientSecret string
	HTTP         *http.Client
}

// New returns a client for github.com.
func New(clientID, clientSecret string) *Client {
	return &Client{
		WebURL:       "https://github.com",
		APIURL:       "https://api.github.com",
		ClientID:     clientID,
		ClientSecret: clientSecret,
		HTTP:         &http.Client{Timeout: 30 * time.Second},
	}
}

// Scopes the OAuth app asks for: private repos and commit statuses (repo) and webhooks (admin:repo_hook).
const Scopes = "repo,admin:repo_hook,read:user"

// AuthorizeURL is where the user is sent to approve the login.
func (c *Client) AuthorizeURL(redirectURL, state string) string {
	q := url.Values{
		"client_id":    {c.ClientID},
		"redirect_uri": {redirectURL},
		"scope":        {Scopes},
		"state":        {state},
	}
	return c.WebURL + "/login/oauth/authorize?" + q.Encode()
}

// Exchange trades the code GitHub sent back for an access token.
func (c *Client) Exchange(ctx context.Context, code, redirectURL string) (string, error) {
	body, _ := json.Marshal(map[string]string{
		"client_id": c.ClientID, "client_secret": c.ClientSecret, "code": code, "redirect_uri": redirectURL,
	})
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, c.WebURL+"/login/oauth/access_token", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	var out struct {
		AccessToken string `json:"access_token"`
		Error       string `json:"error"`
		Description string `json:"error_description"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return "", fmt.Errorf("github token exchange: %w", err)
	}
	if out.AccessToken == "" {
		return "", fmt.Errorf("github token exchange failed: %s %s", out.Error, out.Description)
	}
	return out.AccessToken, nil
}

// APIError is a non-2xx answer from the API.
type APIError struct {
	Status  int
	Message string
}

func (e *APIError) Error() string { return fmt.Sprintf("github: %d %s", e.Status, e.Message) }

func (c *Client) do(ctx context.Context, token, method, path string, in, out any) error {
	var body io.Reader
	if in != nil {
		data, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(data)
	}
	u := path
	if !strings.HasPrefix(path, "http") {
		u = c.APIURL + path
	}
	req, err := http.NewRequestWithContext(ctx, method, u, body)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	req.Header.Set("Authorization", "Bearer "+token)
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		var e struct {
			Message string `json:"message"`
		}
		_ = json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&e)
		return &APIError{Status: resp.StatusCode, Message: e.Message}
	}
	if out != nil {
		return json.NewDecoder(resp.Body).Decode(out)
	}
	return nil
}

// User is a GitHub account.
type User struct {
	Login     string `json:"login"`
	Name      string `json:"name"`
	AvatarURL string `json:"avatar_url"`
}

// CurrentUser returns the account the token belongs to.
func (c *Client) CurrentUser(ctx context.Context, token string) (*User, error) {
	var u User
	if err := c.do(ctx, token, http.MethodGet, "/user", nil, &u); err != nil {
		return nil, err
	}
	return &u, nil
}

// Repo is a repository as GitHub describes it.
type Repo struct {
	FullName      string `json:"full_name"`
	CloneURL      string `json:"clone_url"`
	HTMLURL       string `json:"html_url"`
	DefaultBranch string `json:"default_branch"`
	Private       bool   `json:"private"`
	Admin         bool   `json:"admin"`
}

type apiRepo struct {
	FullName      string `json:"full_name"`
	CloneURL      string `json:"clone_url"`
	HTMLURL       string `json:"html_url"`
	DefaultBranch string `json:"default_branch"`
	Private       bool   `json:"private"`
	Permissions   struct {
		Admin bool `json:"admin"`
	} `json:"permissions"`
}

func (r apiRepo) toRepo() Repo {
	return Repo{r.FullName, r.CloneURL, r.HTMLURL, r.DefaultBranch, r.Private, r.Permissions.Admin}
}

// Repos lists repositories the user can see (up to 1,000), most recently pushed first.
func (c *Client) Repos(ctx context.Context, token string) ([]Repo, error) {
	var out []Repo
	for page := 1; page <= 10; page++ {
		var batch []apiRepo
		path := fmt.Sprintf("/user/repos?per_page=100&sort=pushed&page=%d", page)
		if err := c.do(ctx, token, http.MethodGet, path, nil, &batch); err != nil {
			return nil, err
		}
		for _, r := range batch {
			out = append(out, r.toRepo())
		}
		if len(batch) < 100 {
			break
		}
	}
	return out, nil
}

// Repo fetches one repository, including whether the token's user is an admin of it.
func (c *Client) Repo(ctx context.Context, token, fullName string) (*Repo, error) {
	var r apiRepo
	if err := c.do(ctx, token, http.MethodGet, "/repos/"+fullName, nil, &r); err != nil {
		return nil, err
	}
	repo := r.toRepo()
	return &repo, nil
}

// CreateHook adds a webhook that sends push and pull request events to hookURL.
func (c *Client) CreateHook(ctx context.Context, token, fullName, hookURL, secret string) (int64, error) {
	in := map[string]any{
		"name":   "web",
		"active": true,
		"events": []string{"push", "pull_request"},
		"config": map[string]string{"url": hookURL, "content_type": "json", "secret": secret, "insecure_ssl": "0"},
	}
	var out struct {
		ID int64 `json:"id"`
	}
	if err := c.do(ctx, token, http.MethodPost, "/repos/"+fullName+"/hooks", in, &out); err != nil {
		return 0, err
	}
	return out.ID, nil
}

// DeleteHook removes a webhook. A hook that is already gone is not an error.
func (c *Client) DeleteHook(ctx context.Context, token, fullName string, id int64) error {
	err := c.do(ctx, token, http.MethodDelete, fmt.Sprintf("/repos/%s/hooks/%d", fullName, id), nil, nil)
	if e, ok := err.(*APIError); ok && e.Status == http.StatusNotFound {
		return nil
	}
	return err
}

// Commit statuses GitHub understands.
const (
	StatePending = "pending"
	StateSuccess = "success"
	StateFailure = "failure"
	StateError   = "error"
)

// SetStatus shows a ✅/❌/⏳ next to a commit and on pull requests.
func (c *Client) SetStatus(ctx context.Context, token, fullName, sha, state, targetURL, description, statusContext string) error {
	if len(description) > 140 {
		description = description[:137] + "..."
	}
	in := map[string]string{"state": state, "target_url": targetURL, "description": description, "context": statusContext}
	return c.do(ctx, token, http.MethodPost, fmt.Sprintf("/repos/%s/statuses/%s", fullName, sha), in, nil)
}

// Commit is the head commit of a branch.
type Commit struct {
	SHA       string
	Message   string
	Author    string
	AvatarURL string
	HTMLURL   string
}

// Commit looks up a branch, tag or SHA.
func (c *Client) Commit(ctx context.Context, token, fullName, ref string) (*Commit, error) {
	var out struct {
		SHA     string `json:"sha"`
		HTMLURL string `json:"html_url"`
		Commit  struct {
			Message string `json:"message"`
			Author  struct {
				Name string `json:"name"`
			} `json:"author"`
		} `json:"commit"`
		Author *struct {
			Login     string `json:"login"`
			AvatarURL string `json:"avatar_url"`
		} `json:"author"`
	}
	if err := c.do(ctx, token, http.MethodGet, "/repos/"+fullName+"/commits/"+url.PathEscape(ref), nil, &out); err != nil {
		return nil, err
	}
	cm := &Commit{SHA: out.SHA, Message: out.Commit.Message, Author: out.Commit.Author.Name, HTMLURL: out.HTMLURL}
	if out.Author != nil {
		cm.Author, cm.AvatarURL = out.Author.Login, out.Author.AvatarURL
	}
	return cm, nil
}

// VerifySignature checks the X-Hub-Signature-256 header GitHub puts on webhooks.
func VerifySignature(secret string, body []byte, header string) bool {
	sig, ok := strings.CutPrefix(header, "sha256=")
	if !ok || secret == "" {
		return false
	}
	got, err := hex.DecodeString(sig)
	if err != nil {
		return false
	}
	m := hmac.New(sha256.New, []byte(secret))
	m.Write(body)
	return hmac.Equal(got, m.Sum(nil))
}
