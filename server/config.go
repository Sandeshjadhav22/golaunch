package server

import (
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"

	"github.com/Sandeshjadhav22/golaunch/seal"
)

// Config is the server's settings. Every field comes from a CI_* environment variable.
type Config struct {
	Addr    string // GOLAUNCH_ADDR: where to listen, default :8080
	Host    string // GOLAUNCH_HOST: the public URL people and GitHub use to reach the server
	DataDir string // GOLAUNCH_DATA_DIR: database and generated keys, default ./golaunch-data

	SecretKey    string // GOLAUNCH_SECRET_KEY: encrypts secrets and signs cookies; generated if empty
	RunnerSecret string // GOLAUNCH_RUNNER_SECRET: runners use it to connect; generated if empty
	AdminToken   string // GOLAUNCH_ADMIN_TOKEN: optional token with full admin access (CLI, automation, first login)

	Admins       []string // GOLAUNCH_ADMINS: GitHub logins that are admins
	AllowedUsers []string // GOLAUNCH_ALLOWED_USERS: other GitHub logins that may log in

	GitHubClientID     string // GOLAUNCH_GITHUB_CLIENT_ID
	GitHubClientSecret string // GOLAUNCH_GITHUB_CLIENT_SECRET
	GitHubURL          string // GOLAUNCH_GITHUB_URL: default https://github.com
	GitHubAPIURL       string // GOLAUNCH_GITHUB_API_URL: default https://api.github.com

	StatusContext string // GOLAUNCH_STATUS_CONTEXT: the name shown next to commit statuses, default "golaunch"
	RunnerImage   string // GOLAUNCH_RUNNER_IMAGE: image shown in the "add a runner" command, default ghcr.io/sandeshjadhav22/golaunch:latest
}

// ConfigFromEnv reads the configuration from the environment.
func ConfigFromEnv() Config {
	return Config{
		Addr:               env("GOLAUNCH_ADDR", ":8080"),
		Host:               strings.TrimRight(env("GOLAUNCH_HOST", "http://localhost:8080"), "/"),
		DataDir:            env("GOLAUNCH_DATA_DIR", "golaunch-data"),
		SecretKey:          os.Getenv("GOLAUNCH_SECRET_KEY"),
		RunnerSecret:       os.Getenv("GOLAUNCH_RUNNER_SECRET"),
		AdminToken:         os.Getenv("GOLAUNCH_ADMIN_TOKEN"),
		Admins:             list(os.Getenv("GOLAUNCH_ADMINS")),
		AllowedUsers:       list(os.Getenv("GOLAUNCH_ALLOWED_USERS")),
		GitHubClientID:     os.Getenv("GOLAUNCH_GITHUB_CLIENT_ID"),
		GitHubClientSecret: os.Getenv("GOLAUNCH_GITHUB_CLIENT_SECRET"),
		GitHubURL:          env("GOLAUNCH_GITHUB_URL", "https://github.com"),
		GitHubAPIURL:       env("GOLAUNCH_GITHUB_API_URL", "https://api.github.com"),
		StatusContext:      env("GOLAUNCH_STATUS_CONTEXT", "golaunch"),
		RunnerImage:        env("GOLAUNCH_RUNNER_IMAGE", "ghcr.io/sandeshjadhav22/golaunch:latest"),
	}
}

// prepare creates the data folder and fills in generated keys, saving them so they survive restarts.
func (c *Config) prepare(log *slog.Logger) error {
	if err := os.MkdirAll(c.DataDir, 0o700); err != nil {
		return fmt.Errorf("create data folder: %w", err)
	}
	var err error
	if c.SecretKey == "" {
		if c.SecretKey, err = loadOrCreate(filepath.Join(c.DataDir, "secret.key")); err != nil {
			return err
		}
		log.Info("using generated secret key; back up this file, secrets can't be decrypted without it", "file", filepath.Join(c.DataDir, "secret.key"))
	}
	if c.RunnerSecret == "" {
		if c.RunnerSecret, err = loadOrCreate(filepath.Join(c.DataDir, "runner.secret")); err != nil {
			return err
		}
	}
	if len(c.SecretKey) < 16 {
		return errors.New("GOLAUNCH_SECRET_KEY must be at least 16 characters")
	}
	if c.AdminToken != "" && len(c.AdminToken) < 16 {
		return errors.New("GOLAUNCH_ADMIN_TOKEN must be at least 16 characters")
	}
	if c.GitHubEnabled() && len(c.Admins) == 0 && len(c.AllowedUsers) == 0 {
		log.Warn("GitHub login is on but GOLAUNCH_ADMINS and GOLAUNCH_ALLOWED_USERS are empty, so nobody can log in with GitHub")
	}
	return nil
}

// GitHubEnabled reports whether GitHub login and webhooks are configured.
func (c *Config) GitHubEnabled() bool { return c.GitHubClientID != "" && c.GitHubClientSecret != "" }

func (c *Config) isAdmin(login string) bool { return contains(c.Admins, login) }

func (c *Config) mayLogIn(login string) bool {
	return contains(c.Admins, login) || contains(c.AllowedUsers, login)
}

func loadOrCreate(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err == nil {
		return strings.TrimSpace(string(data)), nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	v := seal.RandomToken(32)
	if err := os.WriteFile(path, []byte(v+"\n"), 0o600); err != nil {
		return "", err
	}
	return v, nil
}

func env(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func list(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func contains(list []string, v string) bool {
	for _, x := range list {
		if strings.EqualFold(x, v) {
			return true
		}
	}
	return false
}
