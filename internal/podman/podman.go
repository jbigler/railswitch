// Package podman wraps the podman and systemctl CLIs. Every object is
// addressed by its exact name: never by --filter, a regex or prune.
package podman

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/netip"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jbigler/railswitch/internal/sys"
)

// BuildTimeout bounds one image build; PullTimeout one pull.
const (
	BuildTimeout  = 30 * time.Minute
	PullTimeout   = 30 * time.Minute
	ImportTimeout = 10 * time.Minute
)

// Podman runs podman through R.
type Podman struct{ R sys.Runner }

// QuadletPaths are where distributions install podman's quadlet generator:
// Fedora, Debian and Ubuntu under libexec, Arch under lib.
var QuadletPaths = []string{"/usr/libexec/podman/quadlet", "/usr/lib/podman/quadlet"}

// FindQuadlet returns the first of QuadletPaths that exists.
func FindQuadlet() (string, bool) {
	for _, p := range QuadletPaths {
		if _, err := os.Stat(p); err == nil {
			return p, true
		}
	}
	return "", false
}

// BuildArgs describes one `podman build`.
type BuildArgs struct {
	File    string            // Containerfile path (-f)
	Tag     string            // image tag (-t)
	Context string            // build context dir
	Args    map[string]string // --build-arg K=V, emitted sorted by key
	Prefix  string            // the project's prefix: --label railswitch.prefix=<prefix>
	NoCache bool              // --no-cache --layers=false: every step runs again (a download of "latest" fetches the current one), and no stage is left behind as an untagged image
	// Progress, when set, receives the build's stdout and stderr as it
	// runs, so a long build shows what it is doing; the stderr tail still
	// ends up in the error.
	Progress io.Writer
}

func (p Podman) run(ctx context.Context, timeout time.Duration, args ...string) (sys.Result, error) {
	return p.R.Run(ctx, sys.Cmd{Name: "podman", Args: args, Timeout: timeout})
}

func (p Podman) out(ctx context.Context, args ...string) (string, error) {
	r, err := p.run(ctx, 0, args...)
	return strings.TrimSpace(string(r.Stdout)), err
}

// isMissing reports whether a failed call failed because the object is
// absent, judged by the stderr text podman prints for that case.
func isMissing(r sys.Result, err error, needles ...string) bool {
	if !errors.Is(err, sys.ErrExit) {
		return false
	}
	msg := strings.ToLower(string(r.Stderr) + "\n" + err.Error())
	return slices.ContainsFunc(needles, func(n string) bool { return strings.Contains(msg, n) })
}

// exists maps `podman … exists` exit 1 to false.
func (p Podman) exists(ctx context.Context, args ...string) (bool, error) {
	r, err := p.run(ctx, 0, args...)
	if err == nil {
		return true, nil
	}
	if errors.Is(err, sys.ErrExit) && r.ExitCode == 1 {
		return false, nil
	}
	return false, err
}

// ImageID is ref's image ID, "" when there is no such image.
func (p Podman) ImageID(ctx context.Context, ref string) (string, error) {
	ok, err := p.ImageExists(ctx, ref)
	if err != nil || !ok {
		return "", err
	}
	return p.out(ctx, "image", "inspect", "--format", "{{.Id}}", ref)
}

// ImageExists runs `podman image exists <ref>`.
func (p Podman) ImageExists(ctx context.Context, ref string) (bool, error) {
	return p.exists(ctx, "image", "exists", ref)
}

// PullOnly runs `podman pull -q <ref>`.
func (p Podman) PullOnly(ctx context.Context, ref string) error {
	_, err := p.run(ctx, PullTimeout, "pull", "-q", ref)
	return err
}

// Pull runs `podman pull -q <ref>` and returns the pulled image's digest.
func (p Podman) Pull(ctx context.Context, ref string) (string, error) {
	if err := p.PullOnly(ctx, ref); err != nil {
		return "", err
	}
	return p.out(ctx, "image", "inspect", "--format", "{{.Digest}}", ref)
}

// Build runs `podman build --pull=never`; the caller prepares the pinned
// FROM images first (D36).
func (p Podman) Build(ctx context.Context, b BuildArgs) error {
	args := []string{"build", "--pull=never", "-f", b.File, "-t", b.Tag}
	if b.Prefix != "" {
		// gc knows a removed project's images by it (D120).
		args = append(args, "--label", PrefixLabel+"="+b.Prefix)
	}
	if b.NoCache {
		args = append(args, "--no-cache", "--layers=false")
	}
	keys := make([]string, 0, len(b.Args))
	for k := range b.Args {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for _, k := range keys {
		args = append(args, "--build-arg", k+"="+b.Args[k])
	}
	args = append(args, b.Context)
	_, err := p.R.Run(ctx, sys.Cmd{Name: "podman", Args: args, Timeout: BuildTimeout, Stdout: b.Progress, Stderr: b.Progress})
	return err
}

// PrefixLabel is the label every image railswitch builds carries: the
// project's prefix.
const PrefixLabel = "railswitch.prefix"

// Image is one local image of `podman images --format json`.
type Image struct {
	ID         string            `json:"Id"`
	Names      []string          `json:"Names"`
	Size       int64             `json:"Size"`
	Containers int               `json:"Containers"`
	Labels     map[string]string `json:"Labels"`
}

// builtImageRe is an image railswitch builds: localhost/<prefix>/<repo>:<version>-<hash8>.
var builtImageRe = regexp.MustCompile(`^localhost/([a-z][a-z0-9]{1,15})/[a-z0-9][a-z0-9._-]*:[A-Za-z0-9._-]+-[0-9a-f]{8}$`)

// BuiltPrefix is the project prefix of an image name railswitch builds;
// false for any other name.
func BuiltPrefix(name string) (string, bool) {
	m := builtImageRe.FindStringSubmatch(name)
	if m == nil {
		return "", false
	}
	return m[1], true
}

// Images is every local image.
func (p Podman) Images(ctx context.Context) ([]Image, error) {
	out, err := p.out(ctx, "images", "--format", "json")
	if err != nil {
		return nil, err
	}
	var imgs []Image
	if out == "" {
		return nil, nil
	}
	if err := json.Unmarshal([]byte(out), &imgs); err != nil {
		return nil, fmt.Errorf("podman images: %w", err)
	}
	return imgs, nil
}

// ImageRemove runs `podman rmi <name>`, without -f: an image a container
// uses is refused, and an image with other names only loses this one.
func (p Podman) ImageRemove(ctx context.Context, name string) error {
	_, err := p.run(ctx, 0, "rmi", name)
	return err
}

// Volumes is every volume's name.
func (p Podman) Volumes(ctx context.Context) ([]string, error) {
	out, err := p.out(ctx, "volume", "ls", "--format", "{{.Name}}")
	if err != nil {
		return nil, err
	}
	return strings.Fields(out), nil
}

// Tag runs `podman tag <src> <dst>`.
func (p Podman) Tag(ctx context.Context, src, dst string) error {
	_, err := p.run(ctx, 0, "tag", src, dst)
	return err
}

// VolumeExists runs `podman volume exists <name>`.
func (p Podman) VolumeExists(ctx context.Context, name string) (bool, error) {
	return p.exists(ctx, "volume", "exists", name)
}

// VolumePath is where volume name is on this host, "" when there is none.
func (p Podman) VolumePath(ctx context.Context, name string) (string, error) {
	r, err := p.run(ctx, 0, "volume", "inspect", "--format", "{{.Mountpoint}}", name)
	if err != nil && isMissing(r, err, "no such volume") {
		return "", nil
	}
	return strings.TrimSpace(string(r.Stdout)), err
}

// VolumeCreate runs `podman volume create <name>`.
func (p Podman) VolumeCreate(ctx context.Context, name string) error {
	_, err := p.run(ctx, 0, "volume", "create", name)
	return err
}

// VolumeImport runs `podman volume import <name> <tarball>`.
func (p Podman) VolumeImport(ctx context.Context, name, tarball string) error {
	_, err := p.run(ctx, ImportTimeout, "volume", "import", name, tarball)
	return err
}

// VolumeCopy creates volume dst with src's files. It copies them in podman's
// user namespace: `volume export` and `import` lose the owner and mode of
// the volume's own folder, which a database server checks.
func (p Podman) VolumeCopy(ctx context.Context, src, dst string) error {
	if err := p.VolumeCreate(ctx, dst); err != nil {
		return err
	}
	from, err := p.VolumePath(ctx, src)
	if err != nil {
		return err
	}
	to, err := p.VolumePath(ctx, dst)
	if err != nil {
		return err
	}
	if from == "" || to == "" {
		return fmt.Errorf("podman names no folder for volume %s or %s", src, dst)
	}
	_, err = p.run(ctx, ImportTimeout, "unshare", "cp", "-a", "--reflink=auto", "--", from+"/.", to+"/")
	return err
}

// RemoveContainer runs `podman rm -f --ignore <name>`.
func (p Podman) RemoveContainer(ctx context.Context, name string) error {
	_, err := p.run(ctx, 0, "rm", "-f", "--ignore", name)
	return err
}

// Stop runs `podman stop <name>`.
func (p Podman) Stop(ctx context.Context, name string) error {
	_, err := p.run(ctx, 0, "stop", name)
	return err
}

// RemoveVolume runs `podman volume rm -f <name>`; a missing volume is not an error.
func (p Podman) RemoveVolume(ctx context.Context, name string) error {
	r, err := p.run(ctx, 0, "volume", "rm", "-f", name)
	if err != nil && isMissing(r, err, "no such volume") {
		return nil
	}
	return err
}

// RemoveNetwork runs `podman network rm -f <name>`; a missing network is not an error.
func (p Podman) RemoveNetwork(ctx context.Context, name string) error {
	r, err := p.run(ctx, 0, "network", "rm", "-f", name)
	if err != nil && isMissing(r, err, "network not found") {
		return nil
	}
	return err
}

// NetworkRemove runs `podman network rm <name>`, without -f: a network a
// container still uses is refused, not torn out of it. A missing network is
// not an error.
func (p Podman) NetworkRemove(ctx context.Context, name string) error {
	r, err := p.run(ctx, 0, "network", "rm", name)
	if err != nil && isMissing(r, err, "network not found") {
		return nil
	}
	return err
}

// VolumeRemove runs `podman volume rm <name>`, without -f: a volume a
// container still uses is refused.
func (p Podman) VolumeRemove(ctx context.Context, name string) error {
	_, err := p.run(ctx, 0, "volume", "rm", name)
	return err
}

// NetworkSubnets maps every podman network's name to its subnets, from
// `podman network ls --format json` (a []types.Network: "name",
// "subnets":[{"subnet":"10.88.0.0/16",…}]). Empty output means no networks.
func (p Podman) NetworkSubnets(ctx context.Context) (map[string][]netip.Prefix, error) {
	out, err := p.out(ctx, "network", "ls", "--format", "json")
	if err != nil {
		return nil, err
	}
	nets := map[string][]netip.Prefix{}
	if out == "" {
		return nets, nil
	}
	var ls []struct {
		Name    string `json:"name"`
		Subnets []struct {
			Subnet string `json:"subnet"`
		} `json:"subnets"`
	}
	if err := json.Unmarshal([]byte(out), &ls); err != nil {
		return nil, fmt.Errorf("podman network ls: %w", err)
	}
	for _, n := range ls {
		var subnets []netip.Prefix
		for _, s := range n.Subnets {
			pfx, err := netip.ParsePrefix(s.Subnet)
			if err != nil {
				return nil, fmt.Errorf("podman network %s: %w", n.Name, err)
			}
			subnets = append(subnets, pfx)
		}
		nets[n.Name] = subnets
	}
	return nets, nil
}

// NetworkOptions is network name's options, from `podman network inspect
// <name>` (a []types.Network: "name", "options"). Only the entry with
// exactly that name counts (inspect also matches an ID prefix). A missing
// network is nil, nil; an existing one a non-nil map.
func (p Podman) NetworkOptions(ctx context.Context, name string) (map[string]string, error) {
	r, err := p.run(ctx, 0, "network", "inspect", name)
	if err != nil {
		if isMissing(r, err, "network not found") {
			return nil, nil
		}
		return nil, err
	}
	var ns []struct {
		Name    string            `json:"name"`
		Options map[string]string `json:"options"`
	}
	if out := strings.TrimSpace(string(r.Stdout)); out != "" {
		if err := json.Unmarshal([]byte(out), &ns); err != nil {
			return nil, fmt.Errorf("podman network inspect %s: %w", name, err)
		}
	}
	for _, n := range ns {
		if n.Name == name {
			if n.Options == nil {
				return map[string]string{}, nil
			}
			return n.Options, nil
		}
	}
	return nil, nil
}

// Isolation maps each network of names that exists to whether it has
// isolate=strict (D50). Networks created before Stage 3 keep their old
// options: podman creates a network once and never changes it.
func (p Podman) Isolation(ctx context.Context, names []string) (map[string]bool, error) {
	out := map[string]bool{}
	for _, n := range names {
		opts, err := p.NetworkOptions(ctx, n)
		if err != nil {
			return nil, err
		}
		if opts != nil {
			out[n] = opts["isolate"] == "strict"
		}
	}
	return out, nil
}

// inspectContainer returns the formatted field, or "" for a missing container.
func (p Podman) inspectContainer(ctx context.Context, format, name string) (string, error) {
	r, err := p.run(ctx, 0, "container", "inspect", "--format", format, name)
	if err != nil {
		if isMissing(r, err, "no such container", "no such object") {
			return "", nil
		}
		return "", err
	}
	return strings.TrimSpace(string(r.Stdout)), nil
}

// PID is a container's process ID and its state (running, paused, …);
// 0 and "" for a missing container.
func (p Podman) PID(ctx context.Context, name string) (int, string, error) {
	s, err := p.inspectContainer(ctx, "{{.State.Pid}} {{.State.Status}}", name)
	if err != nil || s == "" {
		return 0, "", err
	}
	pid, status, _ := strings.Cut(s, " ")
	n, err := strconv.Atoi(pid)
	if err != nil {
		return 0, "", fmt.Errorf("podman inspect %s: pid %q", name, pid)
	}
	return n, status, nil
}

// Pause freezes container name's processes (`podman pause`): they stop,
// and the container and its state stay as they are.
func (p Podman) Pause(ctx context.Context, name string) error {
	_, err := p.run(ctx, 10*time.Second, "pause", name)
	return err
}

// Running reports `{{.State.Running}}`; a missing container is not running.
func (p Podman) Running(ctx context.Context, name string) (bool, error) {
	s, err := p.inspectContainer(ctx, "{{.State.Running}}", name)
	return s == "true", err
}

// Labels maps each running container's name to its label key ("" when it
// has none), from one `podman ps -a --format json`. Callers test exact
// names in it; a container missing from it is not running.
func (p Podman) Labels(ctx context.Context, key string) (map[string]string, error) {
	r, err := p.run(ctx, 0, "ps", "-a", "--format", "json")
	if err != nil {
		return nil, err
	}
	var rows []struct {
		Names  []string          `json:"Names"`
		State  string            `json:"State"`
		Labels map[string]string `json:"Labels"`
	}
	if err := json.Unmarshal(r.Stdout, &rows); err != nil {
		return nil, fmt.Errorf("podman ps: %w", err)
	}
	out := map[string]string{}
	for _, c := range rows {
		if c.State != "running" {
			continue
		}
		for _, n := range c.Names {
			out[n] = c.Labels[key]
		}
	}
	return out, nil
}

// GraphRoot returns podman's storage graph root.
func (p Podman) GraphRoot(ctx context.Context) (string, error) {
	return p.out(ctx, "info", "--format", "{{.Store.GraphRoot}}")
}

// ImageDigest returns the image's digest, or "" when the image is absent.
func (p Podman) ImageDigest(ctx context.Context, ref string) (string, error) {
	r, err := p.run(ctx, 0, "image", "inspect", "--format", "{{.Digest}}", ref)
	if err != nil {
		if isMissing(r, err, "no such image", "image not known") {
			return "", nil
		}
		return "", err
	}
	return strings.TrimSpace(string(r.Stdout)), nil
}

// Health returns `{{.State.Health.Status}}`, or "" for a missing container
// or one without a healthcheck.
func (p Podman) Health(ctx context.Context, name string) (string, error) {
	// .State.Health is nil without a healthcheck; guard it so the
	// template prints "" instead of failing.
	return p.inspectContainer(ctx, "{{if .State.Health}}{{.State.Health.Status}}{{end}}", name)
}

// Driver is a podman secret driver with its options (D37). The zero value
// is podman's default driver (file).
type Driver struct {
	Name string
	Opts map[string]string
}

// SecretExists runs `podman secret exists <name>` (exit 1 = false).
func (p Podman) SecretExists(ctx context.Context, name string) (bool, error) {
	return p.exists(ctx, "secret", "exists", name)
}

// SecretCreate runs `podman secret create [--replace] [--driver=<name>
// --driver-opts=<k=v,…>] <name> -`. The value travels on stdin only (D33).
// podman's --replace fails on a missing secret, so the caller passes
// replace = SecretExists(name).
func (p Podman) SecretCreate(ctx context.Context, name string, value io.Reader, replace bool, d Driver) error {
	args := []string{"secret", "create"}
	if replace {
		args = append(args, "--replace")
	}
	if d.Name != "" {
		args = append(args, "--driver="+d.Name)
		if len(d.Opts) > 0 {
			opts := make([]string, 0, len(d.Opts))
			for _, k := range slices.Sorted(maps.Keys(d.Opts)) {
				opts = append(opts, k+"="+d.Opts[k])
			}
			args = append(args, "--driver-opts="+strings.Join(opts, ","))
		}
	}
	args = append(args, name, "-")
	_, err := p.R.Run(ctx, sys.Cmd{Name: "podman", Args: args, Stdin: value})
	return err
}

// SecretDriver returns the driver secret name is stored with.
func (p Podman) SecretDriver(ctx context.Context, name string) (string, error) {
	return p.out(ctx, "secret", "inspect", "--format", "{{.Spec.Driver.Name}}", name)
}

// SecretRemove runs `podman secret rm <name>`.
func (p Podman) SecretRemove(ctx context.Context, name string) error {
	_, err := p.run(ctx, 0, "secret", "rm", name)
	return err
}

// SecretCreated returns when secret name was created
// (`{{.CreatedAt.Unix}}`: CreatedAt is a time.Time).
func (p Podman) SecretCreated(ctx context.Context, name string) (time.Time, error) {
	s, err := p.out(ctx, "secret", "inspect", "--format", "{{.CreatedAt.Unix}}", name)
	if err != nil {
		return time.Time{}, err
	}
	sec, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		return time.Time{}, fmt.Errorf("secret %s: created at %q: %w", name, s, err)
	}
	return time.Unix(sec, 0), nil
}

// Label returns the running container's label key, or "" for a missing
// container or label.
func (p Podman) Label(ctx context.Context, name, key string) (string, error) {
	return p.inspectContainer(ctx, `{{index .Config.Labels "`+key+`"}}`, name)
}

// NetworkConnect runs `podman network connect --ip <ip> <network> <container>`.
// A container already connected (another up got there first) is not an
// error.
func (p Podman) NetworkConnect(ctx context.Context, network, container, ip string) error {
	r, err := p.run(ctx, 0, "network", "connect", "--ip", ip, network, container)
	if err != nil && isMissing(r, err, "network is already connected") {
		return nil
	}
	return err
}

// NetworkDisconnect runs `podman network disconnect <network> <container>`.
func (p Podman) NetworkDisconnect(ctx context.Context, network, container string) error {
	_, err := p.run(ctx, 0, "network", "disconnect", network, container)
	return err
}

// Networks names the networks container is attached to, none for a missing
// container.
func (p Podman) Networks(ctx context.Context, container string) ([]string, error) {
	s, err := p.inspectContainer(ctx, `{{range $k, $v := .NetworkSettings.Networks}}{{$k}} {{end}}`, container)
	return strings.Fields(s), err
}

// Mounts are the destinations of a container's mounts; none for a missing
// container.
func (p Podman) Mounts(ctx context.Context, name string) ([]string, error) {
	s, err := p.inspectContainer(ctx, "{{range .Mounts}}{{.Destination}}\n{{end}}", name)
	if err != nil || s == "" {
		return nil, err
	}
	return strings.Split(s, "\n"), nil
}
