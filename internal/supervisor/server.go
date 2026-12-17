package supervisor

import (
	"bufio"
	"bytes"
	"context"
	"crypto/subtle"
	"encoding/json"
	"io"
	"net"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/warmdev/modex/internal/bridge"
)

const MaxFrame = 4 * 1024 * 1024

// Reserved internal and multiplex command ID windows (all positive int32):
//   - 1800000000..1899999999: Hub remote clients (Desktop/Web/Android --hub)
//   - 1900000000..1999999999: Hub local/CLI clients (--hub with CLI:true)
//   - 2000000000..2147483499: Legacy single CLI relay
//   - 2147483500..2147483647: Internal supervisor control commands
const (
	hubRemoteIDStart    = 1800000000
	hubRemoteIDEnd      = 1899999999
	hubLocalIDStart     = 1900000000
	hubLocalIDEnd       = 1999999999
	DrainCommandID      = 2147483644
	StorageCommandID    = 2147483643
	StorageCommandIDStart = 2147483500
	StorageCommandIDEnd   = StorageCommandID
	AttachmentCommandID = 2147483646
	cliIDStart          = 2000000000
	cliIDEnd            = 2147483499
)

// IsStorageCommandID reports whether id belongs to the reserved internal storage control window.
func IsStorageCommandID(id int) bool {
	return id >= StorageCommandIDStart && id <= StorageCommandIDEnd
}

// HubRequest identifies commands assigned by an authenticated multi-client Hub session.
func HubRequest(id int) bool {
	return id >= hubRemoteIDStart && id <= hubLocalIDEnd
}

type Hello struct {
	Token          string          `json:"token"`
	Instance       string          `json:"instance,omitempty"`
	Cursor         uint64          `json:"cursor"`
	Stop           bool            `json:"stop,omitempty"`
	Reload                bool            `json:"reload,omitempty"`
	GatewayOnly           bool            `json:"gateway_only,omitempty"`
	CancelReload   bool            `json:"cancel_reload,omitempty"`
	ReloadStatus   bool            `json:"reload_status,omitempty"`
	StorageStatus  bool            `json:"storage_status,omitempty"`
	StorageCleanup json.RawMessage `json:"storage_cleanup,omitempty"`
	Heartbeat      bool            `json:"heartbeat,omitempty"`
	CLI            bool            `json:"cli,omitempty"`
	Hub            bool            `json:"hub,omitempty"`
	ClientKind     string          `json:"client_kind,omitempty"`
	HubClients     bool            `json:"hub_clients,omitempty"`
	SSHConnection  string          `json:"ssh_connection,omitempty"`
	ClientID       string          `json:"client_id,omitempty"`
}

// ClientInfo describes a connected interactive supervisor client without exposing credentials or IPs.
type ClientInfo struct {
	ClientID    string `json:"client_id,omitempty"`
	Kind        string `json:"kind"`
	Legacy      bool   `json:"legacy,omitempty"`
	Heartbeat   bool   `json:"heartbeat,omitempty"`
	ConnectedAt int64  `json:"connected_at"`
}

type Server struct {
	Journal           *Journal
	Backend           string
	Capabilities      []string
	Runtimes          []string
	ctx               context.Context
	token, instance   string
	child             io.Writer
	stop              context.CancelFunc
	mu                sync.Mutex
	attachMu          sync.Mutex
	attachReported    bool
	attached          bool
	committingReload  bool
	attachedHeartbeat bool
	attachedClientID  string
	attachedSSH       string
	attachedAt        int64
	attachedCancel    context.CancelFunc
	attachedDone      chan struct{}
	attachedLastSeen  *atomic.Int64
	OnAttachment      func(bool, string) error
	OnCLIContext      func(string) error
	OnPublish         func(json.RawMessage)
	OnStop            func()
	OnReload              func() (map[string]any, error)
	OnReloadGateway       func() (map[string]any, error)
	OnReloadGatewayCommit func()
	OnCancelReload    func() (map[string]any, error)
	OnReloadStatus    func() (map[string]any, error)
	OnStorageStatus   func() (map[string]any, error)
	OnStorageCleanup  func(json.RawMessage) (map[string]any, error)
	cli               *cliLease
	nextCLIID         int
	hubSessions       map[uint64]*hubSession
	hubByClientID     map[string]*hubSession
	hubPending        map[int]hubPendingRoute
	nextHubSeq        uint64
	nextHubRemoteID   int
	nextHubLocalID    int
	decisions         map[string]json.RawMessage
	decisionBytes     int
	decisionOverflow  bool
	childMu           sync.Mutex
	leaseTimeout      time.Duration
	stalePreemptAfter time.Duration
}

type leaseReader struct {
	net.Conn
	timeout  time.Duration
	enabled  bool
	lastSeen *atomic.Int64
}

func (r *leaseReader) Read(p []byte) (int, error) {
	n, err := r.Conn.Read(p)
	if n > 0 {
		if r.lastSeen != nil {
			r.lastSeen.Store(time.Now().UnixNano())
		}
		if r.enabled {
			_ = r.SetReadDeadline(time.Now().Add(r.timeout))
		}
	}
	return n, err
}

func NewServer(ctx context.Context, token, instance string, child io.Writer, stop context.CancelFunc) *Server {
	return &Server{
		Journal:           NewJournal(4096, 2*bridge.MaxResponseFrame),
		ctx:               ctx,
		token:             token,
		instance:          instance,
		child:             child,
		stop:              stop,
		leaseTimeout:      90 * time.Second,
		stalePreemptAfter: 15 * time.Second,
	}
}

// effectiveStalePreemptAfter returns the silence duration after which a new
// heartbeat client may preempt an attached heartbeat client before full lease expiry.
func (s *Server) effectiveStalePreemptAfter() time.Duration {
	ceiling := s.leaseTimeout * 2 / 3
	if s.stalePreemptAfter > 0 && (ceiling <= 0 || s.stalePreemptAfter < ceiling) {
		return s.stalePreemptAfter
	}
	return ceiling
}

// ValidClientID validates a per-client random attach identity (16-64 ASCII hex/_/- chars).
// Empty or invalid values disable same-client immediate preemption and fall back to stalePreemptAfter.
func ValidClientID(value string) string {
	trimmed := strings.TrimSpace(value)
	if len(trimmed) < 16 || len(trimmed) > 64 {
		return ""
	}
	for i := 0; i < len(trimmed); i++ {
		c := trimmed[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F') || c == '-' || c == '_') {
			return ""
		}
	}
	return trimmed
}

// canPreemptAttachedLocked reports whether hello is permitted to preempt the
// currently attached client. Caller MUST hold s.mu.
func (s *Server) canPreemptAttachedLocked(hello Hello, now time.Time) bool {
	if !hello.Heartbeat || !s.attachedHeartbeat {
		return false
	}
	if s.attachedLastSeen == nil || s.attachedCancel == nil || s.attachedDone == nil {
		return false
	}
	// Same authenticated phone reconnecting after a network handoff (e.g. 5G <-> Wi-Fi)
	// preempts its own half-open zombie socket immediately instead of waiting stalePreemptAfter.
	incomingID := ValidClientID(hello.ClientID)
	if incomingID != "" && s.attachedClientID != "" &&
		subtle.ConstantTimeCompare([]byte(incomingID), []byte(s.attachedClientID)) == 1 {
		return true
	}
	threshold := s.effectiveStalePreemptAfter()
	if threshold <= 0 {
		return false
	}
	return now.Sub(time.Unix(0, s.attachedLastSeen.Load())) >= threshold
}

func (s *Server) Attached() bool { s.mu.Lock(); defer s.mu.Unlock(); return s.attached }

// SetCommittingReload toggles attachment refusal while the supervisor commits execve replacement.
func (s *Server) SetCommittingReload(committing bool) {
	s.mu.Lock()
	s.committingReload = committing
	s.mu.Unlock()
}

// WriteChildLine serializes a newline-delimited frame write to the supervised child.
func (s *Server) WriteChildLine(raw []byte) error {
	s.childMu.Lock()
	defer s.childMu.Unlock()
	if s.ctx.Err() != nil {
		return s.ctx.Err()
	}
	_, err := s.child.Write(append(append([]byte(nil), raw...), '\n'))
	return err
}

func validSSHConnection(value string) string {
	fields := strings.Fields(value)
	if len(fields) != 4 {
		return ""
	}
	for _, i := range []int{0, 2} {
		if _, err := netip.ParseAddr(fields[i]); err != nil {
			return ""
		}
	}
	for _, i := range []int{1, 3} {
		for _, c := range fields[i] {
			if c < '0' || c > '9' {
				return ""
			}
		}
		port, err := strconv.ParseUint(fields[i], 10, 16)
		if err != nil || port == 0 {
			return ""
		}
	}
	return strings.Join(fields, " ")
}

func (s *Server) Handle(conn net.Conn) {
	defer conn.Close()
	ctx, cancel := context.WithCancel(s.ctx)
	defer cancel()
	go func() { <-ctx.Done(); _ = conn.Close() }()
	input := &leaseReader{Conn: conn, timeout: s.leaseTimeout}
	scanner := bufio.NewScanner(input)
	scanner.Buffer(make([]byte, 4096), MaxFrame)
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
	send := func(value any) error {
		_ = conn.SetWriteDeadline(time.Now().Add(15 * time.Second))
		return json.NewEncoder(conn).Encode(value)
	}
	reject := func(message string) { _ = send(map[string]string{"error": message}) }
	if !scanner.Scan() || len(scanner.Bytes()) > 4096 {
		return
	}
	var hello Hello
	if json.Unmarshal(scanner.Bytes(), &hello) != nil || subtle.ConstantTimeCompare([]byte(hello.Token), []byte(s.token)) != 1 {
		reject("authentication failed")
		return
	}
	if hello.Stop {
		_ = send(map[string]bool{"stopping": true})
		if s.OnStop != nil {
			s.OnStop()
		}
		s.stop()
		return
	}
	trimmedCleanup := bytes.TrimSpace(hello.StorageCleanup)
	hasStorageCleanup := len(trimmedCleanup) > 0 && !bytes.Equal(trimmedCleanup, []byte("null"))
	if hello.Reload || hello.GatewayOnly || hello.CancelReload || hello.ReloadStatus || hello.StorageStatus || hasStorageCleanup || hello.HubClients {
		if hello.GatewayOnly && !hello.Reload {
			reject("gateway_only requires reload")
			return
		}
		reloadCount := 0
		for _, v := range []bool{hello.Reload, hello.CancelReload, hello.ReloadStatus} {
			if v {
				reloadCount++
			}
		}
		storageCount := 0
		for _, v := range []bool{hello.StorageStatus, hasStorageCleanup} {
			if v {
				storageCount++
			}
		}
		hubCtrlCount := 0
		if hello.HubClients {
			hubCtrlCount = 1
		}
		if reloadCount+storageCount+hubCtrlCount != 1 {
			if storageCount == 0 && hubCtrlCount == 0 {
				reject("choose only one reload control action")
			} else {
				reject("choose only one supervisor control action")
			}
			return
		}
		var (
			fn          func() (map[string]any, error)
			missingMsg  = "supervisor reload is unsupported"
			ctrlTimeout = time.Duration(0)
		)
		switch {
		case hello.HubClients:
			fn = s.hubClientsControlReply
		case hello.Reload:
			if hello.GatewayOnly {
				missingMsg = "gateway-only reload is unsupported"
				fn = s.OnReloadGateway
			} else {
				fn = s.OnReload
			}
		case hello.CancelReload:
			fn = s.OnCancelReload
		case hello.ReloadStatus:
			fn = s.OnReloadStatus
		case hello.StorageStatus:
			missingMsg = "supervisor storage is unsupported"
			ctrlTimeout = 20 * time.Second
			fn = s.OnStorageStatus
		case hasStorageCleanup:
			missingMsg = "supervisor storage is unsupported"
			ctrlTimeout = 80 * time.Second
			if s.OnStorageCleanup != nil {
				fn = func() (map[string]any, error) {
					return s.OnStorageCleanup(trimmedCleanup)
				}
			}
		}
		if storageCount > 0 {
			s.mu.Lock()
			committing := s.committingReload
			s.mu.Unlock()
			if committing {
				reject("supervisor is unavailable; reload in progress")
				return
			}
		}
		if fn == nil {
			reject(missingMsg)
			return
		}
		if ctrlTimeout > 0 {
			_ = conn.SetDeadline(time.Now().Add(ctrlTimeout))
		}
		res, err := fn()
		if err != nil {
			reject(err.Error())
			return
		}
		_ = send(res)
		if hello.Reload && hello.GatewayOnly && s.OnReloadGatewayCommit != nil {
			s.OnReloadGatewayCommit()
		}
		return
	}
	s.mu.Lock()
	committing := s.committingReload
	s.mu.Unlock()
	if committing {
		reject("supervisor is unavailable; reload in progress")
		return
	}
	if hello.Hub {
		s.handleHub(ctx, cancel, conn, input, scanner, hello, send, reject)
		return
	}
	if hello.CLI {
		s.handleCLI(ctx, cancel, conn, scanner, hello, send)
		return
	}
	if (hello.Cursor > 0 && hello.Instance != s.instance) || (hello.Instance != "" && hello.Instance != s.instance) {
		reject("supervisor instance changed; do not reuse cursor")
		return
	}
	cursor := hello.Cursor
	resynced := false
	if _, _, err := s.Journal.After(cursor); err != nil {
		if cursor != 0 {
			reject(err.Error())
			return
		}
		// A deliberate reset starts from current state, not an expired replay.
		cursor = s.Journal.Checkpoint()
		resynced = true
	}
	s.mu.Lock()
	if s.attached {
		if s.canPreemptAttachedLocked(hello, time.Now()) {
			staleCancel, staleDone := s.attachedCancel, s.attachedDone
			s.mu.Unlock()
			staleCancel()
			waitTimer := time.NewTimer(2 * time.Second)
			select {
			case <-staleDone:
			case <-waitTimer.C:
			case <-ctx.Done():
			}
			waitTimer.Stop()
			s.mu.Lock()
		}
		if ctx.Err() != nil {
			s.mu.Unlock()
			return
		}
		if s.attached {
			s.mu.Unlock()
			reject("another client is attached")
			return
		}
	}
	sshConn := validSSHConnection(hello.SSHConnection)
	lastSeen := &atomic.Int64{}
	lastSeen.Store(time.Now().UnixNano())
	attachedDone := make(chan struct{})
	s.attached = true
	s.attachedHeartbeat = hello.Heartbeat
	s.attachedClientID = ValidClientID(hello.ClientID)
	s.attachedSSH = sshConn
	s.attachedAt = time.Now().Unix()
	s.attachedCancel = cancel
	s.attachedDone = attachedDone
	s.attachedLastSeen = lastSeen
	s.mu.Unlock()
	input.lastSeen = lastSeen
	var readerDone chan struct{}
	defer func() {
		if readerDone != nil {
			select {
			case <-readerDone:
			default:
				cancel()
				<-readerDone
			}
		}
		s.mu.Lock()
		if s.attachedDone == attachedDone {
			s.attached = false
			s.attachedHeartbeat = false
			s.attachedClientID = ""
			s.attachedSSH = ""
			s.attachedAt = 0
			s.attachedCancel = nil
			s.attachedDone = nil
			s.attachedLastSeen = nil
		}
		s.mu.Unlock()
		if err := s.syncAttachmentState(false, ""); err != nil {
			s.stop()
		}
		close(attachedDone)
	}()
	if err := s.syncAttachmentState(hello.Cursor == 0, sshConn); err != nil {
		s.stop()
		return
	}
	ready := map[string]any{"ready": true, "instance": s.instance}
	if s.Backend != "" {
		ready["backend"], ready["capabilities"] = s.Backend, s.Capabilities
	}
	if len(s.Runtimes) > 0 {
		ready["runtimes"] = s.Runtimes
	}
	if resynced {
		ready["resynced"], ready["cursor"] = true, cursor
	}
	if send(ready) != nil {
		return
	}
	input.enabled = hello.Heartbeat
	if hello.Heartbeat {
		_ = conn.SetReadDeadline(time.Now().Add(s.leaseTimeout))
	} else {
		_ = conn.SetReadDeadline(time.Time{})
	}
	readerDone = make(chan struct{})
	go func() {
		defer close(readerDone)
		for scanner.Scan() {
			if hello.Heartbeat {
				if bytes.Equal(scanner.Bytes(), []byte(`{"heartbeat":true}`)) {
					continue
				}
			}
			command, err := bridge.DecodeCommand(scanner.Bytes())
			if err != nil || command.Method == "client/attached" || command.Method == "supervisor/drain" ||
				(command.ID >= cliIDStart && command.ID <= cliIDEnd) ||
				HubRequest(command.ID) ||
				IsStorageCommandID(command.ID) || command.ID == DrainCommandID || command.ID == AttachmentCommandID || command.ID == 2147483647 {
				return
			}
			s.childMu.Lock()
			if ctx.Err() != nil {
				s.childMu.Unlock()
				return
			}
			_, err = s.child.Write(append(append([]byte(nil), scanner.Bytes()...), '\n'))
			s.childMu.Unlock()
			if err != nil {
				s.stop()
				return
			}
		}
	}()
	for {
		entries, wake, err := s.Journal.After(cursor)
		if err != nil {
			reject(err.Error())
			return
		}
		for _, entry := range entries {
			if send(entry) != nil {
				return
			}
			cursor = entry.Seq
		}
		select {
		case <-ctx.Done():
			return
		case <-readerDone:
			return
		case <-wake:
		}
	}
}
