// Command claudeimage prints the Dockerfile of the one image Drydock runs
// Claude Code in itself (internal/claudeimage), at Drydock's default base
// and pinned version. run.sh builds L1's logout helper from exactly this
// text, so the logout runs claudeimage's own pinned build, as the design's
// `logout` helper kind will (decision 13), and cannot drift from it. run.sh
// tags the build with its own name, never Drydock's: on a Drydock host an
// image under Drydock's tag would stand in for the one Drydock builds.
package main

import (
	"fmt"
	"os"

	"github.com/krelinga/drydock/internal/classify"
	"github.com/krelinga/drydock/internal/claudeimage"
	"github.com/krelinga/drydock/internal/config"
)

func main() {
	df, err := claudeimage.Dockerfile(config.DefaultClaudeBaseImage, classify.ClaudeCodeVersion)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Print(df)
}
