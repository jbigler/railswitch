package lifecycle

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/jbigler/railswitch/internal/render"
	"github.com/jbigler/railswitch/internal/sys"
)

// journalLines is how much of a stopped service's journal logs prints: a
// dev server's can hold days of requests.
const journalLines = 1000

// service is m's service svc ("" = the app), or an error naming the
// services.
func service(m *render.Model, svc string) (*render.Service, error) {
	if svc == "" {
		return &m.Services[0], nil
	}
	i := slices.IndexFunc(m.Services, func(s render.Service) bool { return s.ID == svc })
	if i < 0 {
		ids := make([]string, len(m.Services))
		for j, s := range m.Services {
			ids[j] = s.ID
		}
		return nil, fmt.Errorf("no service %s (services: %s)", svc, strings.Join(ids, ", "))
	}
	return &m.Services[i], nil
}

// Logs streams service svc's logs ("" = the app) of worktree slug to Out:
// a running container's from podman logs; a oneshot's (deps) and a
// stopped service's from its unit's journal, since its container is gone
// (Quadlet runs it with --rm) but its output, logged to journald (D64), is
// not (D248). A stopped one prints its last journalLines lines, or follows
// the journal into its next start. An on-demand agent has no unit:
// podman logs. Following has no deadline; it ends with ctx (Ctrl-C).
func (l *L) Logs(ctx context.Context, slug, svc string, follow bool) error {
	m, err := l.model(ctx)
	if err != nil {
		return err
	}
	if _, err := m.NamesFor(slug); err != nil {
		return err
	}
	s, err := service(m, svc)
	if err != nil {
		return err
	}
	c := sys.Cmd{Stdout: l.Out, Stderr: l.Err}
	if follow {
		c.Timeout = sys.NoTimeout
	}
	journal := s.Oneshot
	if !s.Oneshot && !s.OnDemand {
		run, err := l.podman().Running(ctx, containerOf(m, slug, s.ID))
		if err != nil {
			return err
		}
		journal = !run
		if journal {
			fmt.Fprintf(l.Err, "%s is not running in %s: its unit's journal\n", s.ID, slug)
		}
	}
	if journal {
		c.Name, c.Args = "journalctl", []string{"--user", "-u", unitOf(m, slug, s.ID)}
		if follow {
			c.Args = append(c.Args, "-f")
		} else if !s.Oneshot {
			c.Args = append(c.Args, "-n", strconv.Itoa(journalLines))
		}
		c.Args = append(c.Args, "--no-pager")
	} else {
		c.Name, c.Args = "podman", []string{"logs"}
		if follow {
			c.Args = append(c.Args, "-f")
		}
		c.Args = append(c.Args, containerOf(m, slug, s.ID))
	}
	_, err = l.R.Run(ctx, c)
	return err
}
