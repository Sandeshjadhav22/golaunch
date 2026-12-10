package runner

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/moby/moby/api/pkg/stdcopy"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/mount"
	"github.com/moby/moby/api/types/network"
	"github.com/moby/moby/client"
)

// WorkspacePath is where the code is mounted inside every step container.
const WorkspacePath = "/workspace"

// Docker runs containers through the Docker Engine API.
type Docker struct {
	cli *client.Client
	// SocketSource is the Docker socket path on the Docker host, mounted into steps with `docker: true`.
	SocketSource string
	// CloneImage is the image used to clone the repository and read files from the workspace.
	CloneImage string
	// Owner labels everything this process creates, so a restarted runner can remove what a crash
	// left behind without touching other runners on the same Docker host.
	Owner string
}

func (d *Docker) labels(buildID string) map[string]string {
	return map[string]string{"golaunch.build": buildID, "golaunch.owner": d.Owner}
}

// CleanupLeftovers removes containers, networks and volumes a previous run of this owner left behind
// (for example after a crash or a power cut).
func (d *Docker) CleanupLeftovers(ctx context.Context) (int, error) {
	f := make(client.Filters).Add("label", "golaunch.owner="+d.Owner)
	removed := 0
	cs, err := d.cli.ContainerList(ctx, client.ContainerListOptions{All: true, Filters: f})
	if err != nil {
		return 0, err
	}
	for _, c := range cs.Items {
		if _, err := d.cli.ContainerRemove(ctx, c.ID, client.ContainerRemoveOptions{Force: true, RemoveVolumes: true}); err == nil {
			removed++
		}
	}
	ns, err := d.cli.NetworkList(ctx, client.NetworkListOptions{Filters: f})
	if err != nil {
		return removed, err
	}
	for _, n := range ns.Items {
		if _, err := d.cli.NetworkRemove(ctx, n.Name, client.NetworkRemoveOptions{}); err == nil {
			removed++
		}
	}
	vs, err := d.cli.VolumeList(ctx, client.VolumeListOptions{Filters: f})
	if err != nil {
		return removed, err
	}
	for _, v := range vs.Items {
		if _, err := d.cli.VolumeRemove(ctx, v.Name, client.VolumeRemoveOptions{Force: true}); err == nil {
			removed++
		}
	}
	return removed, nil
}

// NewDocker connects to Docker using the usual DOCKER_HOST settings. When those are not set and
// /var/run/docker.sock does not exist (Docker Desktop on macOS), it tries ~/.docker/run/docker.sock.
func NewDocker() (*Docker, error) {
	opts := []client.Opt{client.FromEnv}
	if os.Getenv("DOCKER_HOST") == "" {
		if _, err := os.Stat("/var/run/docker.sock"); err != nil {
			if home, herr := os.UserHomeDir(); herr == nil {
				alt := filepath.Join(home, ".docker", "run", "docker.sock")
				if _, err := os.Stat(alt); err == nil {
					opts = append(opts, client.WithHost("unix://"+alt))
				}
			}
		}
	}
	cli, err := client.New(opts...)
	if err != nil {
		return nil, fmt.Errorf("connect to docker: %w", err)
	}
	return &Docker{
		cli:          cli,
		SocketSource: envOr("GOLAUNCH_DOCKER_SOCKET_SOURCE", "/var/run/docker.sock"),
		CloneImage:   envOr("GOLAUNCH_CLONE_IMAGE", "alpine/git:latest"),
		Owner:        "local",
	}, nil
}

// Ping checks that Docker is reachable.
func (d *Docker) Ping(ctx context.Context) error {
	if _, err := d.cli.Ping(ctx, client.PingOptions{}); err != nil {
		return fmt.Errorf("docker is not reachable (is it running?): %w", err)
	}
	return nil
}

// Close releases the Docker connection.
func (d *Docker) Close() error { return d.cli.Close() }

// buildEnv is the per-build Docker setup: one network, and one volume unless a host folder is used.
type buildEnv struct {
	id         string
	network    string
	volume     string // empty when hostDir is used
	hostDir    string
	containers []string
}

func (d *Docker) setup(ctx context.Context, id, hostDir string) (*buildEnv, error) {
	env := &buildEnv{id: id, network: "golaunch-" + id, hostDir: hostDir}
	labels := d.labels(id)
	if _, err := d.cli.NetworkCreate(ctx, env.network, client.NetworkCreateOptions{Driver: "bridge", Labels: labels}); err != nil {
		return nil, fmt.Errorf("create network: %w", err)
	}
	if hostDir == "" {
		env.volume = "golaunch-" + id
		if _, err := d.cli.VolumeCreate(ctx, client.VolumeCreateOptions{Name: env.volume, Labels: labels}); err != nil {
			d.teardown(env)
			return nil, fmt.Errorf("create volume: %w", err)
		}
	}
	return env, nil
}

// teardown removes everything the build created. It ignores the caller's context so a cancelled
// build still cleans up.
func (d *Docker) teardown(env *buildEnv) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	for _, id := range env.containers {
		_, _ = d.cli.ContainerRemove(ctx, id, client.ContainerRemoveOptions{Force: true, RemoveVolumes: true})
	}
	if env.volume != "" {
		_, _ = d.cli.VolumeRemove(ctx, env.volume, client.VolumeRemoveOptions{Force: true})
	}
	_, _ = d.cli.NetworkRemove(ctx, env.network, client.NetworkRemoveOptions{})
}

func (env *buildEnv) workspaceMount() mount.Mount {
	if env.hostDir != "" {
		return mount.Mount{Type: mount.TypeBind, Source: env.hostDir, Target: WorkspacePath}
	}
	return mount.Mount{Type: mount.TypeVolume, Source: env.volume, Target: WorkspacePath}
}

// ensureImage pulls the image when it is not on this machine yet.
func (d *Docker) ensureImage(ctx context.Context, image string, log func(string)) error {
	if _, err := d.cli.ImageInspect(ctx, image); err == nil {
		return nil
	}
	log(fmt.Sprintf("Pulling image %s ...", image))
	resp, err := d.cli.ImagePull(ctx, image, client.ImagePullOptions{})
	if err != nil {
		return fmt.Errorf("pull %s: %w", image, err)
	}
	defer resp.Close()
	if err := resp.Wait(ctx); err != nil {
		return fmt.Errorf("pull %s: %w", image, err)
	}
	return nil
}

// containerSpec describes one container to run.
type containerSpec struct {
	name       string
	image      string
	entrypoint []string
	cmd        []string
	env        map[string]string
	alias      string // network name other containers use to reach it
	mountDock  bool   // mount the Docker socket
	noWorkdir  bool   // services don't get the workspace
}

func (d *Docker) create(ctx context.Context, env *buildEnv, spec containerSpec) (string, error) {
	cfg := &container.Config{
		Image:      spec.image,
		Entrypoint: spec.entrypoint,
		Cmd:        spec.cmd,
		Env:        envList(spec.env),
		Labels:     d.labels(env.id),
	}
	host := &container.HostConfig{NetworkMode: container.NetworkMode(env.network)}
	if !spec.noWorkdir {
		cfg.WorkingDir = WorkspacePath
		host.Mounts = append(host.Mounts, env.workspaceMount())
	}
	if spec.mountDock {
		host.Mounts = append(host.Mounts, mount.Mount{Type: mount.TypeBind, Source: d.SocketSource, Target: "/var/run/docker.sock"})
	}
	var aliases []string
	if spec.alias != "" {
		aliases = []string{spec.alias}
	}
	res, err := d.cli.ContainerCreate(ctx, client.ContainerCreateOptions{
		Name:       fmt.Sprintf("golaunch-%s-%s", env.id, spec.name),
		Config:     cfg,
		HostConfig: host,
		NetworkingConfig: &network.NetworkingConfig{
			EndpointsConfig: map[string]*network.EndpointSettings{env.network: {Aliases: aliases}},
		},
	})
	if err != nil {
		return "", fmt.Errorf("create container for %s: %w", spec.name, err)
	}
	env.containers = append(env.containers, res.ID)
	return res.ID, nil
}

// startService starts a container in the background and leaves it running until teardown.
func (d *Docker) startService(ctx context.Context, env *buildEnv, spec containerSpec, log func(string)) error {
	if err := d.ensureImage(ctx, spec.image, log); err != nil {
		return err
	}
	id, err := d.create(ctx, env, spec)
	if err != nil {
		return err
	}
	if _, err := d.cli.ContainerStart(ctx, id, client.ContainerStartOptions{}); err != nil {
		return fmt.Errorf("start service %s: %w", spec.name, err)
	}
	return nil
}

// run starts a container, streams its output line by line to log, and returns its exit code.
// If ctx is cancelled the container is stopped and ctx.Err() is returned.
func (d *Docker) run(ctx context.Context, env *buildEnv, spec containerSpec, log func(string)) (int, error) {
	if err := d.ensureImage(ctx, spec.image, log); err != nil {
		return -1, err
	}
	id, err := d.create(ctx, env, spec)
	if err != nil {
		return -1, err
	}
	// Ask for the exit code before starting, so a very fast container can't finish unseen.
	wait := d.cli.ContainerWait(ctx, id, client.ContainerWaitOptions{Condition: container.WaitConditionNextExit})
	if _, err := d.cli.ContainerStart(ctx, id, client.ContainerStartOptions{}); err != nil {
		return -1, fmt.Errorf("start %s: %w", spec.name, err)
	}

	logsDone := make(chan struct{})
	go func() {
		defer close(logsDone)
		rc, err := d.cli.ContainerLogs(ctx, id, client.ContainerLogsOptions{ShowStdout: true, ShowStderr: true, Follow: true})
		if err != nil {
			log("could not read logs: " + err.Error())
			return
		}
		defer rc.Close()
		w := &lineWriter{emit: log}
		_, _ = stdcopy.StdCopy(w, w, rc)
		w.Flush()
	}()

	select {
	case <-ctx.Done():
		stopCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		timeout := 3 // seconds before Docker kills it; `sh -c` as PID 1 ignores SIGTERM
		_, _ = d.cli.ContainerStop(stopCtx, id, client.ContainerStopOptions{Timeout: &timeout})
		return -1, ctx.Err()
	case err := <-wait.Error:
		return -1, fmt.Errorf("wait for %s: %w", spec.name, err)
	case res := <-wait.Result:
		<-logsDone
		if res.Error != nil && res.Error.Message != "" {
			return int(res.StatusCode), errors.New(res.Error.Message)
		}
		return int(res.StatusCode), nil
	}
}

// capture runs a short command and returns its stdout. Used to read files out of the workspace volume.
func (d *Docker) capture(ctx context.Context, env *buildEnv, spec containerSpec) (string, int, error) {
	var (
		mu  sync.Mutex
		out bytes.Buffer
	)
	code, err := d.run(ctx, env, spec, func(line string) {
		mu.Lock()
		defer mu.Unlock()
		out.WriteString(line)
		out.WriteByte('\n')
	})
	mu.Lock()
	defer mu.Unlock()
	return out.String(), code, err
}

// lineWriter turns a byte stream into lines.
type lineWriter struct {
	buf  []byte
	emit func(string)
}

const maxLine = 64 * 1024

func (w *lineWriter) Write(p []byte) (int, error) {
	w.buf = append(w.buf, p...)
	for {
		i := bytes.IndexByte(w.buf, '\n')
		if i < 0 {
			if len(w.buf) > maxLine {
				w.emit(string(w.buf[:maxLine]))
				w.buf = w.buf[maxLine:]
				continue
			}
			return len(p), nil
		}
		w.emit(strings.TrimSuffix(string(w.buf[:i]), "\r"))
		w.buf = w.buf[i+1:]
	}
}

// Flush emits whatever is left after the last newline.
func (w *lineWriter) Flush() {
	if len(w.buf) > 0 {
		w.emit(strings.TrimSuffix(string(w.buf), "\r"))
		w.buf = nil
	}
}

var _ io.Writer = (*lineWriter)(nil)

func envList(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for k, v := range m {
		out = append(out, k+"="+v)
	}
	sort.Strings(out)
	return out
}

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
