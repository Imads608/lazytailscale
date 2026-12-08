// Command lazytailscale is a keyboard-driven terminal UI for Tailscale.
package main

import (
	"flag"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/Imads608/lazytailscale/internal/actions"
	"github.com/Imads608/lazytailscale/internal/elevate"
	"github.com/Imads608/lazytailscale/internal/run"
	"github.com/Imads608/lazytailscale/internal/tailscale"
	"github.com/Imads608/lazytailscale/internal/ui"
)

var version = "dev"

func main() {
	interval := flag.Duration("interval", 3*time.Second, "how often to re-read Tailscale state (minimum 1s)")
	method := flag.String("elevate", envOr("LAZYTAILSCALE_ELEVATE", "sudo"),
		"how to run privileged operations: sudo, doas, pkexec, or none (if you are a Tailscale operator)")
	bin := flag.String("tailscale", envOr("LAZYTAILSCALE_TAILSCALE", "tailscale"), "tailscale binary to use")
	showVersion := flag.Bool("version", false, "print the version and exit")
	flag.Parse()

	if *showVersion {
		fmt.Println("lazytailscale", buildVersion())
		return
	}
	m, err := elevate.ParseMethod(*method)
	if err != nil {
		fail(2, err)
	}
	path, err := exec.LookPath(*bin)
	if err != nil {
		fail(1, fmt.Errorf("cannot find the tailscale CLI (%s); install Tailscale or pass --tailscale", *bin))
	}
	if path, err = filepath.Abs(path); err != nil {
		fail(1, err)
	}
	if *interval < time.Second {
		*interval = time.Second
	}

	runner := run.OS{}
	model := ui.New(ui.Config{
		Source: tailscale.Client{Bin: path, Runner: runner},
		Exec: &ui.Executor{
			Bin:    path,
			Runner: runner,
			Elev:   elevate.Elevator{Method: m, Bin: path},
			HTTP:   &http.Client{Timeout: 10 * time.Second},
		},
		Interval:    *interval,
		OverTailnet: actions.OverTailnet(os.Getenv("SSH_CONNECTION")),
		GOOS:        runtime.GOOS,
	})
	if _, err := tea.NewProgram(model).Run(); err != nil {
		fail(1, err)
	}
}

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func buildVersion() string {
	if version != "dev" {
		return version
	}
	if bi, ok := debug.ReadBuildInfo(); ok && bi.Main.Version != "" && bi.Main.Version != "(devel)" {
		return bi.Main.Version
	}
	return version
}

func fail(code int, err error) {
	fmt.Fprintln(os.Stderr, "lazytailscale:", err)
	os.Exit(code)
}
