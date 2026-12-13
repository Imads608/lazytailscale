// Package ops is the allowlist of operations lazytailscale may run with
// elevated privileges. An Op can only be built by this package's validating
// constructors, so no caller can smuggle arbitrary arguments into a root
// process. Args never contain the tailscale binary itself.
package ops

import (
	"errors"
	"fmt"
	"net/netip"
	"net/url"
	"regexp"
	"strings"
)

// Op is one named privileged tailscale invocation.
type Op struct {
	name string
	args []string
}

// Name identifies the operation, e.g. "down" or "set-exit-node".
func (o Op) Name() string { return o.name }

// Args are the tailscale arguments, e.g. ["set", "--exit-node=100.80.0.20"].
func (o Op) Args() []string { return append([]string(nil), o.args...) }

// Valid reports whether the Op was built by a constructor.
func (o Op) Valid() bool { return o.name != "" }

func (o Op) String() string { return "tailscale " + strings.Join(o.args, " ") }

func Up() Op           { return Op{"up", []string{"up"}} }
func Down() Op         { return Op{"down", []string{"down"}} }
func ListAccounts() Op { return Op{"list-accounts", []string{"switch", "--list", "--json"}} }
func ListInbox() Op {
	return Op{"list-inbox", []string{"debug", "localapi", "GET", "/localapi/v0/files/"}}
}
func ClearExitNode() Op {
	return Op{"clear-exit-node", []string{"set", "--exit-node="}}
}

// SetExitNode routes internet traffic through the peer at addr.
func SetExitNode(addr string) (Op, error) {
	ip, err := netip.ParseAddr(addr)
	if err != nil {
		return Op{}, fmt.Errorf("exit node must be an IP address: %w", err)
	}
	if ip.Zone() != "" {
		return Op{}, fmt.Errorf("exit node address must not have a zone")
	}
	return Op{"set-exit-node", []string{"set", "--exit-node=" + ip.String()}}, nil
}

var profileID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._@+-]{0,127}$`)

// SwitchAccount switches to the login profile with the given ID.
func SwitchAccount(id string) (Op, error) {
	// "remove" would be parsed as the `tailscale switch remove` subcommand.
	if !profileID.MatchString(id) || id == "remove" {
		return Op{}, fmt.Errorf("invalid account id %q", id)
	}
	return Op{"switch-account", []string{"switch", id}}, nil
}

var serveProtos = map[string]bool{"https": true, "http": true, "tcp": true, "tls-terminated-tcp": true}

// ServeOff removes one Serve route. path applies to web routes only.
func ServeOff(proto string, port int, path string) (Op, error) {
	if !serveProtos[proto] {
		return Op{}, fmt.Errorf("unsupported serve protocol %q", proto)
	}
	if port < 1 || port > 65535 {
		return Op{}, fmt.Errorf("invalid port %d", port)
	}
	args := []string{"serve", fmt.Sprintf("--%s=%d", proto, port)}
	if proto == "https" || proto == "http" {
		if err := checkPath(path); err != nil {
			return Op{}, err
		}
		// Always name the mount: without --set-path, tailscale removes every
		// handler on the port, and its confirmation defaults to yes without a TTY.
		args = append(args, "--set-path="+path)
	}
	return Op{"serve-off", append(args, "off")}, nil
}

var hostName = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9-]*[A-Za-z0-9])?(\.[A-Za-z0-9]([A-Za-z0-9-]*[A-Za-z0-9])?)*$`)

// SendFile sends stdin to target over Taildrop under the given file name.
// Taildrop needs write access to tailscaled, so this is privileged for
// non-operators; the caller streams the file itself, so root never opens a
// path the user chose. target is a peer's IPv4 address or MagicDNS name.
func SendFile(target, name string) (Op, error) {
	if ip, err := netip.ParseAddr(target); err == nil {
		if !ip.Is4() {
			return Op{}, errors.New("Taildrop target must be an IPv4 address or a host name")
		}
	} else if !hostName.MatchString(target) {
		return Op{}, fmt.Errorf("invalid Taildrop target %q", target)
	}
	if err := checkFileName(name); err != nil {
		return Op{}, err
	}
	return Op{"send-file", []string{"file", "cp", "--name=" + name, "-", target + ":"}}, nil
}

// GetInboxFile streams one waiting Taildrop file to stdout via LocalAPI.
// lazytailscale writes stdout to the user's chosen destination as the user,
// so the privileged process never opens or creates paths in the user's tree.
func GetInboxFile(name string) (Op, error) {
	if err := checkFileName(name); err != nil {
		return Op{}, err
	}
	return Op{"get-inbox-file", []string{"debug", "localapi", "GET", "/localapi/v0/files/" + url.PathEscape(name)}}, nil
}

// DeleteInboxFile removes one waiting Taildrop file from this device's inbox.
func DeleteInboxFile(name string) (Op, error) {
	if err := checkFileName(name); err != nil {
		return Op{}, err
	}
	return Op{"delete-inbox-file", []string{"debug", "localapi", "DELETE", "/localapi/v0/files/" + url.PathEscape(name)}}, nil
}

func checkFileName(name string) error {
	if name == "" || name == "." || name == ".." || len(name) > 255 || strings.ContainsAny(name, "/\\") {
		return fmt.Errorf("invalid file name %q", name)
	}
	for _, r := range name {
		if r < ' ' || r == 0x7f {
			return errors.New("file name contains control characters")
		}
	}
	return nil
}

func checkPath(p string) error {
	if !strings.HasPrefix(p, "/") {
		return errors.New("serve path must start with /")
	}
	for _, r := range p {
		if r <= ' ' || r == 0x7f {
			return errors.New("serve path contains whitespace or control characters")
		}
	}
	return nil
}
