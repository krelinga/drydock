package provision

import (
	"context"
	"strings"
	"testing"

	"github.com/krelinga/drydock/internal/workspace"
)

// TestBootLeavesAPausedContainerAlone: boot's follow-ups give a running
// workspace whose container is paused neither a broker socket nor a Claude
// Code check — the operator's pause stands until a stop and a start or a
// rebuild. The control is the same workspace unpaused, which gets both.
func TestBootLeavesAPausedContainerAlone(t *testing.T) {
	ctx := context.Background()
	e := lifecycleEnv(t)
	v := e.running(t, alpha)
	for _, paused := range []bool{true, false} {
		status := "running"
		if paused {
			status = "paused"
		}
		e.setStatus(t, v.ID, status)
		b := &stubBroker{}
		var started []string
		p := &Provisioner{Workspaces: e.p.Workspaces, Events: e.log, Broker: b,
			Cloner: e.p.Cloner, Containers: e.p.Containers, Logf: t.Logf,
			StartClaude: func(_ context.Context, w workspace.Workspace) error {
				started = append(started, w.ID)
				return nil
			}}
		runIn(t, p)
		before := len(e.cli.callsTo(t, "docker"))
		set := p.PausedAtBoot(ctx)
		if err := p.ReopenSockets(ctx, set); err != nil {
			t.Fatal(err)
		}
		if err := p.ResumeClaude(ctx, set); err != nil {
			t.Fatal(err)
		}
		if got := b.isOpen(v.ID); got == paused {
			t.Errorf("paused=%v: socket open %v", paused, got)
		}
		if got := len(started) == 1; got == paused {
			t.Errorf("paused=%v: Claude Code checks started %v", paused, started)
		}
		// One listing for both follow-ups, never a look per workspace per
		// follow-up for the pause.
		lists, looks := 0, 0
		for _, a := range e.cli.callsTo(t, "docker")[before:] {
			line := strings.Join(a, " ")
			// The listing filters by the label alone; the legacy mount's
			// own look (Find) names the workspace.
			if strings.Contains(line, " ps --all ") && strings.HasSuffix(line, "label="+testPrefix+".workspace") {
				lists++
			}
			if strings.Contains(line, "status=paused") {
				looks++
			}
		}
		if lists != 1 || looks != 0 {
			t.Errorf("paused=%v: %d listings and %d per-workspace looks; want one listing", paused, lists, looks)
		}
	}
}
