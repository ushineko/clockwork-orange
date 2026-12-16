/*
Command clockwork-orange is the CLI and daemon (spec 010 R6).

It builds with CGO_ENABLED=0 and needs no display: it drives the desktop
through plasmashell's D-Bus interface and kwriteconfig6 on KDE, the registry and SystemParametersInfo on
Windows, and osascript on macOS. The graphical interface is the separate
clockwork-orange-gui binary, which this one starts when run with no arguments
or with --gui.
*/
package main

import (
	"context"
	"os"

	"github.com/ushineko/clockwork-orange/internal/cli"
	"github.com/ushineko/clockwork-orange/internal/sdworker"
)

func main() {
	// A Stable Diffusion worker serves and exits here, before any flag parsing (spec 035).
	sdworker.MaybeRun()
	os.Exit(cli.NewApp(cli.Options{}).Execute(context.Background(), os.Args[1:], os.Stdout, os.Stderr))
}
