// Command claudeimage prints the Dockerfile of the one image Drydock runs
// Claude Code in itself (internal/claudeimage), at Drydock's default base
// and pinned version, or with -tag the tag Drydock gives it. run.sh builds
// L1's logout helper from exactly this text, so the logout runs
// claudeimage's own pinned build, as the design's `logout` helper kind will
// (decision 13), and cannot drift from it.
package main

import (
	"flag"
	"fmt"
	"os"

	"github.com/krelinga/drydock/internal/classify"
	"github.com/krelinga/drydock/internal/claudeimage"
	"github.com/krelinga/drydock/internal/config"
)

func main() {
	tag := flag.Bool("tag", false, "print the image's tag instead of its Dockerfile")
	flag.Parse()
	b := &claudeimage.Builder{Base: config.DefaultClaudeBaseImage, Version: classify.ClaudeCodeVersion}
	if *tag {
		t, err := b.Tag()
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		fmt.Println(t)
		return
	}
	df, err := claudeimage.Dockerfile(b.Base, b.Version)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Print(df)
}
