package lifecycle

import (
	"context"
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/jbigler/railswitch/internal/pack"
	"github.com/jbigler/railswitch/internal/podman"
	"github.com/jbigler/railswitch/internal/render"
)

// AgentUpdate rebuilds agent name's image so that what its Containerfile
// downloads at build time (an agent's "latest" release) is fetched again
// (D138): with the build cache when the Containerfile ADDs a URL, which
// the build fetches every time and which reruns what follows it only when
// it changed (D250), else without the cache. The image is the project's: every
// worktree's agent starts on it from then on; a running one keeps the old
// image until it stops. The replaced image is removed when no container
// uses it.
func (l *L) AgentUpdate(ctx context.Context, slug, name string) error {
	if err := l.WS.CheckLock(); err != nil {
		return err
	}
	m, in, err := l.load(ctx, slug)
	if err != nil {
		return err
	}
	if name, err = l.agentName(m, name); err != nil {
		return err
	}
	i := slices.IndexFunc(m.Inputs.Stack.Agents, func(a *pack.ChosenAgent) bool { return a.Name == name })
	step := "agent " + strings.TrimPrefix(m.Inputs.Stack.Agents[i].Agent.Image.File, "Containerfile.")
	j := slices.IndexFunc(in.Builds, func(s render.BuildStep) bool { return s.Name == step })
	if j < 0 {
		return fmt.Errorf("agent %s has no image build in worktree %s", name, slug)
	}
	// The images it builds on first, as up builds them.
	if err := l.build(ctx, in.Builds[:j], func(int) bool { return false }); err != nil {
		return err
	}
	s := in.Builds[j]
	p := l.podman()
	old, err := p.ImageID(ctx, s.Tag)
	if err != nil {
		return err
	}
	data, err := os.ReadFile(s.File)
	if err != nil {
		return err
	}
	noCache := !AddsURL(data)
	if noCache {
		fmt.Fprintf(l.Out, "rebuilding %s (%s) without the cache\n", s.Name, s.Tag)
	} else {
		fmt.Fprintf(l.Out, "rebuilding %s (%s): its release record is fetched again, and only the steps after it rerun when it changed\n", s.Name, s.Tag)
	}
	if err := p.Build(ctx, podman.BuildArgs{File: s.File, Tag: s.Tag, Context: s.Context, Args: s.Args, Prefix: m.Prefix, Progress: l.Out, NoCache: noCache}); err != nil {
		return fmt.Errorf("build %s: %w", s.Name, err)
	}
	if now, err := p.ImageID(ctx, s.Tag); err == nil && old != "" && now != old {
		if p.ImageRemove(ctx, old) != nil {
			fmt.Fprintf(l.Out, "the old image is still used by a running agent: it runs the old version until it stops (railswitch agent stop)\n")
		}
	}
	fmt.Fprintf(l.Out, "updated agent %s: every worktree's next start runs the new image\n", name)
	return nil
}

// AddsURL reports whether a Containerfile has an ADD of an http(s) URL. A
// build fetches such a URL every time and reruns the steps after it when
// what it fetched changed, so a cached build refreshes what they download
// (D250). A line continued from the one before is not an instruction.
func AddsURL(containerfile []byte) bool {
	cont := false
	for _, line := range strings.Split(string(containerfile), "\n") {
		t := strings.TrimSpace(line)
		prev := cont
		cont = strings.HasSuffix(t, "\\")
		if prev || strings.HasPrefix(t, "#") {
			continue
		}
		f := strings.Fields(t)
		if len(f) < 2 || !strings.EqualFold(f[0], "ADD") {
			continue
		}
		for _, a := range f[1:] {
			if strings.HasPrefix(a, "https://") || strings.HasPrefix(a, "http://") {
				return true
			}
		}
	}
	return false
}
