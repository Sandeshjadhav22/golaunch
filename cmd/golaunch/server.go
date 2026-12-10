package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/Sandeshjadhav22/golaunch/server"
)

func runServer(args []string) error {
	fs := flag.NewFlagSet("server", flag.ExitOnError)
	fs.Usage = func() {
		fmt.Fprint(os.Stderr, `Usage: golaunch server

Starts the web UI, the API, GitHub webhooks and the runner endpoint.
Settings come from environment variables:

  GOLAUNCH_HOST                   public URL, e.g. https://golaunch.example.com (default http://localhost:8080)
  GOLAUNCH_ADDR                   listen address (default :8080)
  GOLAUNCH_DATA_DIR               database and generated keys (default ./golaunch-data)
  GOLAUNCH_SECRET_KEY             encrypts secrets, signs cookies (generated into the data folder if unset)
  GOLAUNCH_RUNNER_SECRET          shared secret runners connect with (generated if unset)
  GOLAUNCH_ADMIN_TOKEN            optional token with full admin rights (at least 16 characters)
  GOLAUNCH_ADMINS                 comma-separated GitHub logins that are admins
  GOLAUNCH_ALLOWED_USERS          comma-separated GitHub logins that may log in
  GOLAUNCH_GITHUB_CLIENT_ID       GitHub OAuth app client ID
  GOLAUNCH_GITHUB_CLIENT_SECRET   GitHub OAuth app client secret
  GOLAUNCH_STATUS_CONTEXT         name shown next to commit statuses (default "golaunch")
`)
	}
	_ = fs.Parse(args)

	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	srv, err := server.New(server.ConfigFromEnv(), log, currentVersion())
	if err != nil {
		return err
	}
	defer srv.Close()
	if os.Getenv("GOLAUNCH_RUNNER_SECRET") == "" {
		log.Info("runners connect with the generated secret stored in the data folder (runner.secret); admins can also see it under Settings")
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return srv.Run(ctx)
}
