package run

import (
	"context"
	"errors"
	"os/exec"
	"strings"
	"testing"
)

func TestQuote(t *testing.T) {
	cases := map[string][]string{
		"tailscale up":                            {"tailscale", "up"},
		"tailscale set --exit-node=100.80.0.20":   {"tailscale", "set", "--exit-node=100.80.0.20"},
		"tailscale file cp '/tmp/my file.txt' h:": {"tailscale", "file", "cp", "/tmp/my file.txt", "h:"},
		`echo 'it'\''s'`:                          {"echo", "it's"},
		"x ''":                                    {"x", ""},
	}
	for want, argv := range cases {
		if got := Quote(argv); got != want {
			t.Errorf("Quote(%q) = %q, want %q", argv, got, want)
		}
	}
}

func TestOSRunnerCapturesOutputAndStderr(t *testing.T) {
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("sh not available")
	}
	out, errOut, err := OS{}.Run(context.Background(), Command{Name: "sh", Args: []string{"-c", "echo out; echo oops >&2; exit 3"}})
	if string(out) != "out\n" || string(errOut) != "oops\n" {
		t.Fatalf("stdout=%q stderr=%q", out, errOut)
	}
	var re *Error
	if !errors.As(err, &re) || re.Error() != "oops" {
		t.Fatalf("err = %v, want *Error with first stderr line", err)
	}
}

func TestOSRunnerAppendsEnv(t *testing.T) {
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("sh not available")
	}
	out, _, err := OS{}.Run(context.Background(), Command{Name: "sh", Args: []string{"-c", "echo $LTS_PROBE"}, Env: []string{"LTS_PROBE=ok"}})
	if err != nil || strings.TrimSpace(string(out)) != "ok" {
		t.Fatalf("out=%q err=%v", out, err)
	}
}

func TestErrorWithoutStderrReportsExitStatus(t *testing.T) {
	if _, err := exec.LookPath("false"); err != nil {
		t.Skip("false not available")
	}
	_, _, err := OS{}.Run(context.Background(), Command{Name: "false"})
	if err == nil || !strings.Contains(err.Error(), "exited with status 1") {
		t.Fatalf("err = %v", err)
	}
}
