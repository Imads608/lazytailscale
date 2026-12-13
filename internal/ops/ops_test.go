package ops

import (
	"strings"
	"testing"
)

func TestConstructorsBuildExactArgs(t *testing.T) {
	must := func(o Op, err error) Op {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return o
	}
	cases := []struct {
		op   Op
		name string
		args string
	}{
		{Up(), "up", "up"},
		{Down(), "down", "down"},
		{ListAccounts(), "list-accounts", "switch --list --json"},
		{ListInbox(), "list-inbox", "debug localapi GET /localapi/v0/files/"},
		{ClearExitNode(), "clear-exit-node", "set --exit-node="},
		{must(SetExitNode("100.80.0.20")), "set-exit-node", "set --exit-node=100.80.0.20"},
		{must(SetExitNode("fd7a:115c:a1e0::14")), "set-exit-node", "set --exit-node=fd7a:115c:a1e0::14"},
		{must(SwitchAccount("c3d4")), "switch-account", "switch c3d4"},
		{must(ServeOff("https", 443, "/")), "serve-off", "serve --https=443 --set-path=/ off"},
		{must(ServeOff("https", 443, "/docs")), "serve-off", "serve --https=443 --set-path=/docs off"},
		{must(ServeOff("tcp", 5432, "")), "serve-off", "serve --tcp=5432 off"},
		{must(SendFile("100.80.0.20", "notes.txt")), "send-file", "file cp --name=notes.txt - 100.80.0.20:"},
		{must(SendFile("pixel.tail1234.ts.net", "-rf")), "send-file", "file cp --name=-rf - pixel.tail1234.ts.net:"},
		{must(GetInboxFile("report #1.pdf")), "get-inbox-file", "debug localapi GET /localapi/v0/files/report%20%231.pdf"},
		{must(DeleteInboxFile("report #1.pdf")), "delete-inbox-file", "debug localapi DELETE /localapi/v0/files/report%20%231.pdf"},
	}
	for _, c := range cases {
		if !c.op.Valid() || c.op.Name() != c.name || strings.Join(c.op.Args(), " ") != c.args {
			t.Errorf("%s: got %q %q", c.name, c.op.Name(), c.op.Args())
		}
	}
}

func TestConstructorsRejectInjection(t *testing.T) {
	bad := []func() error{
		func() error { _, err := SetExitNode("--advertise-routes=0.0.0.0/0"); return err },
		func() error { _, err := SetExitNode("raspberrypi"); return err },
		func() error { _, err := SetExitNode("fe80::1%eth0"); return err },
		func() error { _, err := SwitchAccount("--list"); return err },
		func() error { _, err := SwitchAccount("remove"); return err },
		func() error { _, err := SwitchAccount("a b"); return err },
		func() error { _, err := SwitchAccount(""); return err },
		func() error { _, err := ServeOff("funnel", 443, "/"); return err },
		func() error { _, err := ServeOff("https", 0, "/"); return err },
		func() error { _, err := ServeOff("https", 70000, "/"); return err },
		func() error { _, err := ServeOff("https", 443, "docs"); return err },
		func() error { _, err := ServeOff("https", 443, "/a b"); return err },
		func() error { _, err := SendFile("--targets", "a"); return err },
		func() error { _, err := SendFile("fd7a:115c:a1e0::14", "a"); return err },
		func() error { _, err := SendFile("host", "../etc/passwd"); return err },
		func() error { _, err := SendFile("host", ".."); return err },
		func() error { _, err := SendFile("host", ""); return err },
		func() error { _, err := SendFile("host", "a\nb"); return err },
		func() error { _, err := GetInboxFile("../etc/passwd"); return err },
		func() error { _, err := GetInboxFile(".."); return err },
		func() error { _, err := GetInboxFile(""); return err },
		func() error { _, err := GetInboxFile("a/b"); return err },
		func() error { _, err := DeleteInboxFile("a\\b"); return err },
		func() error { _, err := DeleteInboxFile("bad\x00name"); return err },
	}
	for i, f := range bad {
		if f() == nil {
			t.Errorf("case %d: expected validation error", i)
		}
	}
}

func TestArgsAreCopied(t *testing.T) {
	o := Up()
	o.Args()[0] = "down"
	if o.Args()[0] != "up" {
		t.Fatal("Args must return a copy")
	}
}

func TestZeroOpIsInvalid(t *testing.T) {
	if (Op{}).Valid() {
		t.Fatal("zero Op must be invalid")
	}
}
