// Package hubclient resolves local modex-host state endpoints and establishes
// authenticated multi-client Hub connections without leaking supervisor secrets.
package hubclient

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"
	"unicode"

	"github.com/warmdev/modex/internal/service"
	"github.com/warmdev/modex/internal/supervisor"
)

// DefaultClientIDLength is the fixed hex character length returned by NewClientID.
const DefaultClientIDLength = 32

var fallbackSeq atomic.Uint64

// ResolveDeps injects host discovery dependencies for deterministic unit tests.
type ResolveDeps struct {
	UserHomeDir    func() (string, error)
	InspectService func(home string) (string, service.RegistrationInfo, error)
	ReadEndpoint   func(stateDir string) (supervisor.Endpoint, error)
	DialHub        func(ctx context.Context, addr, token, instance string, opts supervisor.HubDialOptions) (*supervisor.HubClient, error)
}

func (d ResolveDeps) withDefaults() ResolveDeps {
	if d.UserHomeDir == nil {
		d.UserHomeDir = os.UserHomeDir
	}
	if d.InspectService == nil {
		d.InspectService = service.InspectRegistration
	}
	if d.ReadEndpoint == nil {
		d.ReadEndpoint = supervisor.ReadEndpoint
	}
	if d.DialHub == nil {
		d.DialHub = supervisor.DialHub
	}
	return d
}

// ResolveStateDir resolves the active modex-host state directory from an explicit
// override, the installed service registration, or the default user state path.
func ResolveStateDir(flagStateDir string) (string, error) {
	return ResolveStateDirWithDeps(flagStateDir, ResolveDeps{})
}

// ResolveStateDirWithDeps resolves the supervisor state directory using deps.
func ResolveStateDirWithDeps(flagStateDir string, deps ResolveDeps) (string, error) {
	deps = deps.withDefaults()
	if raw := strings.TrimSpace(flagStateDir); raw != "" {
		abs, err := filepath.Abs(raw)
		if err != nil {
			return "", err
		}
		return filepath.Clean(abs), nil
	}
	home, err := deps.UserHomeDir()
	if err != nil || strings.TrimSpace(home) == "" {
		return "", errors.New("cannot resolve user home directory; pass --state-dir")
	}
	if _, reg, regErr := deps.InspectService(home); regErr == nil && strings.TrimSpace(reg.State) != "" {
		return filepath.Clean(strings.TrimSpace(reg.State)), nil
	}
	return filepath.Join(home, ".local", "state", "modex-phone"), nil
}

// NewClientID generates a fresh 32-character hex ClientID accepted by supervisor.ValidClientID.
func NewClientID() string {
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err == nil {
		return hex.EncodeToString(raw[:])
	}
	n := fallbackSeq.Add(1)
	return fmt.Sprintf("%016x%016x", uint64(time.Now().UnixNano()), n)
}

// DialLocal connects to the local modex-host supervisor using the additive Hub handshake.
func DialLocal(ctx context.Context, flagStateDir string, opts supervisor.HubDialOptions) (*supervisor.HubClient, supervisor.Endpoint, error) {
	return DialLocalWithDeps(ctx, flagStateDir, opts, ResolveDeps{})
}

// DialLocalWithDeps connects to the local modex-host supervisor using injected discovery/dial deps.
func DialLocalWithDeps(ctx context.Context, flagStateDir string, opts supervisor.HubDialOptions, deps ResolveDeps) (*supervisor.HubClient, supervisor.Endpoint, error) {
	deps = deps.withDefaults()
	stateDir, err := ResolveStateDirWithDeps(flagStateDir, deps)
	if err != nil {
		return nil, supervisor.Endpoint{}, err
	}
	ep, err := deps.ReadEndpoint(stateDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, supervisor.Endpoint{}, fmt.Errorf("modex-host is not running (missing endpoint in %s); run 'modex service status' or start modex-host", stateDir)
		}
		return nil, supervisor.Endpoint{}, err
	}
	if supervisor.ValidClientID(opts.ClientID) == "" {
		opts.ClientID = NewClientID()
	}
	if strings.TrimSpace(opts.ClientKind) == "" {
		opts.ClientKind = "cli"
	}
	hc, err := deps.DialHub(ctx, ep.Address, ep.Token, expectedInstanceForDial(ep.Instance, opts.Cursor), opts)
	// Never return endpoint token to callers outside the dial handshake itself.
	ep.Token = ""
	if err != nil {
		return nil, ep, mapHubDialError(err, stateDir)
	}
	return hc, ep, nil
}

// SanitizeTerminalText strips terminal escape/control runes other than newline and tab
// so untrusted remote payloads cannot spoof terminal sequences when rendered as text.
func SanitizeTerminalText(s string) string {
	return strings.Map(func(r rune) rune {
		if r == '\n' || r == '\t' {
			return r
		}
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return -1
		}
		return r
	}, s)
}

func expectedInstanceForDial(endpointInstance string, cursor uint64) string {
	if cursor > 0 {
		return endpointInstance
	}
	return ""
}

func mapHubDialError(err error, stateDir string) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("modex-host is not running in %s; start modex service first", stateDir)
	}
	var opErr *net.OpError
	if errors.As(err, &opErr) && opErr.Op == "dial" {
		return fmt.Errorf("cannot connect to modex-host in %s (host appears offline); start modex service or check 'modex doctor'", stateDir)
	}
	msg := err.Error()
	switch {
	case strings.Contains(msg, "supervisor Hub attach rejected"),
		strings.Contains(msg, "another client is attached"):
		return errors.New("running modex-host does not support multi-client Hub yet; upgrade/reload modex-host and retry")
	default:
		return err
	}
}

// Caller is implemented by *supervisor.HubClient and mock transports in tests.
type Caller interface {
	Call(ctx context.Context, method string, params any) (json.RawMessage, error)
}

// CallJSON performs a typed JSON-RPC call over c and decodes the result into T.
func CallJSON[T any](ctx context.Context, c Caller, method string, params any) (T, error) {
	var zero T
	if c == nil {
		return zero, errors.New("not connected to modex-host")
	}
	raw, err := c.Call(ctx, method, params)
	if err != nil {
		return zero, err
	}
	if len(raw) == 0 || string(raw) == "null" {
		return zero, nil
	}
	var out T
	if err := json.Unmarshal(raw, &out); err != nil {
		return zero, fmt.Errorf("invalid %s response: %w", method, err)
	}
	return out, nil
}
