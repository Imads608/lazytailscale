package elevate

import (
	"strings"
	"testing"

	"github.com/Imads608/lazytailscale/internal/ops"
)

const bin = "/usr/bin/tailscale"

func join(name string, args []string) string { return name + " " + strings.Join(args, " ") }

func TestQuiet(t *testing.T) {
	cases := map[Method]string{
		Sudo: "sudo -n -- /usr/bin/tailscale down",
		Doas: "doas -n /usr/bin/tailscale down",
		None: "/usr/bin/tailscale down",
	}
	for m, want := range cases {
		c, ok := Elevator{Method: m, Bin: bin}.Quiet(ops.Down())
		if !ok || join(c.Name, c.Args) != want {
			t.Errorf("%s: got %q ok=%v, want %q", m, join(c.Name, c.Args), ok, want)
		}
		if m != None && (len(c.Env) != 1 || c.Env[0] != "LC_ALL=C") {
			t.Errorf("%s: quiet mode must force the C locale for message detection, env=%v", m, c.Env)
		}
	}
	if _, ok := (Elevator{Method: Pkexec, Bin: bin}).Quiet(ops.Down()); ok {
		t.Error("pkexec has no non-interactive mode")
	}
}

func TestInteractive(t *testing.T) {
	op, _ := ops.SetExitNode("100.80.0.20")
	c, ok := Elevator{Method: Sudo, Bin: bin}.Interactive(op)
	if !ok || c.Name != "sudo" || c.Args[0] != "-p" || strings.Join(c.Args[2:], " ") != "-- /usr/bin/tailscale set --exit-node=100.80.0.20" {
		t.Fatalf("sudo interactive = %q %q", c.Name, c.Args)
	}
	if !strings.Contains(c.Args[1], "%p") || !strings.Contains(c.Args[1], "tailscale set --exit-node=100.80.0.20") {
		t.Fatalf("sudo prompt = %q", c.Args[1])
	}
	for m, want := range map[Method]string{Doas: "doas /usr/bin/tailscale up", Pkexec: "pkexec /usr/bin/tailscale up"} {
		c, ok := Elevator{Method: m, Bin: bin}.Interactive(ops.Up())
		if !ok || join(c.Name, c.Args) != want {
			t.Errorf("%s interactive = %q", m, join(c.Name, c.Args))
		}
	}
	if _, ok := (Elevator{Method: None, Bin: bin}).Interactive(ops.Up()); ok {
		t.Error("none never prompts")
	}
}

func TestDisplayAndRunsAs(t *testing.T) {
	op, _ := ops.ServeOff("https", 443, "/docs")
	if got := (Elevator{Method: Sudo, Bin: bin}).Display(op); got != "sudo /usr/bin/tailscale serve --https=443 --set-path=/docs off" {
		t.Fatal(got)
	}
	if got := (Elevator{Method: None, Bin: bin}).Display(ops.Down()); got != "/usr/bin/tailscale down" {
		t.Fatal(got)
	}
	if got := (Elevator{Method: Doas}).RunsAs(); got != "root via doas" {
		t.Fatal(got)
	}
}

func TestParseMethod(t *testing.T) {
	for in, want := range map[string]Method{"": Sudo, "SUDO": Sudo, " doas ": Doas, "pkexec": Pkexec, "none": None} {
		if got, err := ParseMethod(in); err != nil || got != want {
			t.Errorf("ParseMethod(%q) = %q, %v", in, got, err)
		}
	}
	if _, err := ParseMethod("su"); err == nil {
		t.Error("expected error for unknown method")
	}
}

func TestNeedsAuth(t *testing.T) {
	yes := []string{
		"sudo: a password is required\n",
		"sudo: a terminal is required to read the password; either use the -S option...",
		"sudo: sorry, you must have a tty to run sudo",
		"doas: Authorization required",
	}
	for _, s := range yes {
		if !NeedsAuth([]byte(s)) {
			t.Errorf("NeedsAuth(%q) = false", s)
		}
	}
	no := []string{"", "Access denied: serve config denied", "sudo: tailscale: command not found", "user is not in the sudoers file"}
	for _, s := range no {
		if NeedsAuth([]byte(s)) {
			t.Errorf("NeedsAuth(%q) = true", s)
		}
	}
}

func TestInlinePasswordCommandsAndWrongPassword(t *testing.T) {
	e := Elevator{Method: Sudo, Bin: bin}
	if !e.CanPromptInline() {
		t.Fatal("sudo should support inline prompting")
	}
	c, ok := e.WithStdinPassword(ops.Down())
	if !ok || join(c.Name, c.Args) != "sudo -S -p  -- /usr/bin/tailscale down" || len(c.Env) != 1 || c.Env[0] != "LC_ALL=C" {
		t.Fatalf("WithStdinPassword = %q env=%v ok=%v", join(c.Name, c.Args), c.Env, ok)
	}
	v, ok := e.ValidateStdin()
	if !ok || join(v.Name, v.Args) != "sudo -v -S -p " || len(v.Env) != 1 || v.Env[0] != "LC_ALL=C" {
		t.Fatalf("ValidateStdin = %q env=%v ok=%v", join(v.Name, v.Args), v.Env, ok)
	}
	for _, m := range []Method{Doas, Pkexec, None} {
		other := Elevator{Method: m, Bin: bin}
		if other.CanPromptInline() {
			t.Errorf("%s should not claim inline prompting", m)
		}
		if _, ok := other.WithStdinPassword(ops.Down()); ok {
			t.Errorf("%s WithStdinPassword should be false", m)
		}
		if _, ok := other.ValidateStdin(); ok {
			t.Errorf("%s ValidateStdin should be false", m)
		}
	}
	for _, s := range []string{"Sorry, try again.\nsudo: 1 incorrect password attempt", "sudo: no password was provided"} {
		if !WrongPassword([]byte(s)) {
			t.Errorf("WrongPassword(%q) = false", s)
		}
	}
	for _, s := range []string{"", "user is not in the sudoers file", "403 Forbidden"} {
		if WrongPassword([]byte(s)) {
			t.Errorf("WrongPassword(%q) = true", s)
		}
	}
}
