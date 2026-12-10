package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/Sandeshjadhav22/golaunch/runner"
)

func runRunner(args []string) error {
	fs := flag.NewFlagSet("runner", flag.ExitOnError)
	host, _ := os.Hostname()
	serverURL := fs.String("server", os.Getenv("GOLAUNCH_SERVER"), "server URL (env GOLAUNCH_SERVER)")
	name := fs.String("name", envOr("GOLAUNCH_RUNNER_NAME", host), "name shown in the UI (env GOLAUNCH_RUNNER_NAME)")
	capacity := fs.Int("max-jobs", envInt("GOLAUNCH_RUNNER_MAX_JOBS", 1), "builds to run at the same time (env GOLAUNCH_RUNNER_MAX_JOBS)")
	fs.Usage = func() {
		fmt.Fprintln(os.Stderr, "Usage: golaunch runner [flags]\n\nTakes builds from a server and runs them in Docker on this machine.\nThe runner secret comes from GOLAUNCH_RUNNER_SECRET.\n\nFlags:")
		fs.PrintDefaults()
	}
	_ = fs.Parse(args)
	secret := os.Getenv("GOLAUNCH_RUNNER_SECRET")
	if *serverURL == "" || secret == "" {
		return errors.New("set GOLAUNCH_SERVER (or --server) and GOLAUNCH_RUNNER_SECRET")
	}

	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	docker, err := runner.NewDocker()
	if err != nil {
		return err
	}
	defer docker.Close()
	if err := docker.Ping(ctx); err != nil {
		return err
	}
	docker.Owner = "runner:" + *name
	if n, err := docker.CleanupLeftovers(ctx); err != nil {
		log.Warn("could not clean up leftovers from an earlier run", "err", err)
	} else if n > 0 {
		log.Info("removed leftovers from an earlier run", "count", n)
	}
	agent := &runner.Agent{
		Server: *serverURL, Secret: secret, Name: *name, Capacity: *capacity,
		Version: currentVersion(), Docker: docker, Log: log,
	}
	return agent.Run(ctx)
}
