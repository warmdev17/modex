package remotehub

import (
	"bufio"
	"bytes"
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/warmdev/modex/internal/bridge"
	"github.com/warmdev/modex/internal/supervisor"
)

const (
	directDialTimeout   = 12 * time.Second
	autoProbeTimeout    = 800 * time.Millisecond
	sshHandshakeTimeout = 15 * time.Second
	sshKeepalivePeriod  = 15 * time.Second
	sshKeepaliveMaxMiss = 3
)

// TestResult summarizes a one-shot SSH/Relay + remote `modex-host --version` check.
type TestResult struct {
	OK            bool   `json:"ok"`
	Transport     string `json:"transport,omitempty"`
	LatencyMS     int64  `json:"latency_ms"`
	RemoteVersion string `json:"remote_version,omitempty"`
	Error         string `json:"error,omitempty"`
}

func quotePosixArg(v string) string {
	return "'" + strings.ReplaceAll(v, "'", "'\"'\"'") + "'"
}

func windowsBinaryNeedsQuote(bin string) bool {
	return strings.ContainsAny(bin, " \t(),")
}

func quoteWindowsDirArg(raw string) string {
	cleaned := raw
	if len(cleaned) > 3 {
		cleaned = strings.TrimRight(cleaned, `\/`)
	}
	if strings.HasSuffix(cleaned, `\`) {
		cleaned += `\`
	}
	return `"` + cleaned + `"`
}

func formatRemoteExecutable(binary, platform string, powerShellCallOp bool) string {
	bin := strings.TrimSpace(binary)
	if platform == PlatformWindows {
		if bin == "" {
			return "modex-host.exe"
		}
		if windowsBinaryNeedsQuote(bin) {
			quoted := `"` + bin + `"`
			if powerShellCallOp {
				return "& " + quoted
			}
			return quoted
		}
		return bin
	}
	if bin == "" {
		return `"$HOME"/.local/bin/modex-host`
	}
	return quotePosixArg(bin)
}

func validClientID(id string) string {
	return supervisor.ValidClientID(id)
}

func sanitizeWinInstance(inst string) bool {
	for i := 0; i < len(inst); i++ {
		c := inst[i]
		ok := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '-' || c == '_' || c == '.' || c == ':'
		if !ok {
			return false
		}
	}
	return true
}

// RemoteAttachCommand formats the SSH exec command for attaching to a remote `modex-host` supervisor.
func RemoteAttachCommand(
	p HostProfile,
	cursor uint64,
	instance string,
	clientID string,
	clientKind string,
	useHub bool,
	powerShellCallOp bool,
) (string, error) {
	platform := p.EffectivePlatform()
	bin := strings.TrimSpace(p.HostBinary)
	state := strings.TrimSpace(p.StateDir)
	if !isSafeRemotePath(bin, platform) || !isSafeRemotePath(state, platform) {
		return "", errors.New("unsafe remote binary or state path")
	}
	if hasControlOrNewline(instance) {
		return "", errors.New("invalid supervisor instance")
	}
	if cursor > 0 && strings.TrimSpace(instance) == "" {
		return "", errors.New("instance is required when resuming a nonzero cursor")
	}
	cid := validClientID(clientID)
	kind := "desktop"
	if k, ok := supervisor.ValidClientKind(clientKind); ok && k != "other" {
		kind = k
	}

	exe := formatRemoteExecutable(bin, platform, powerShellCallOp)
	if platform == PlatformWindows {
		if instance != "" && !sanitizeWinInstance(instance) {
			return "", errors.New("invalid Windows supervisor instance")
		}
		var b strings.Builder
		b.WriteString(exe)
		b.WriteString(" --attach")
		if useHub {
			b.WriteString(" --hub --client-kind ")
			b.WriteString(kind)
		}
		b.WriteString(" --heartbeat")
		if state != "" {
			b.WriteString(" --state-dir ")
			b.WriteString(quoteWindowsDirArg(state))
		}
		b.WriteString(" --cursor ")
		b.WriteString(strconv.FormatUint(cursor, 10))
		if instance != "" {
			b.WriteString(` --instance "`)
			b.WriteString(instance)
			b.WriteByte('"')
		}
		if cid != "" {
			b.WriteString(" --client-id ")
			b.WriteString(cid)
		}
		return b.String(), nil
	}

	stateArg := `"$HOME"/.local/state/modex-phone`
	if state != "" {
		stateArg = quotePosixArg(state)
	}
	envPrefix := ""
	if cid != "" {
		envPrefix = "env MODEX_CLIENT_ID=" + cid + " "
	}
	var b strings.Builder
	b.WriteString("exec ")
	b.WriteString(envPrefix)
	b.WriteString(exe)
	b.WriteString(" --attach")
	if useHub {
		b.WriteString(" --hub --client-kind ")
		b.WriteString(kind)
	}
	b.WriteString(" --heartbeat --state-dir ")
	b.WriteString(stateArg)
	b.WriteString(" --cursor ")
	b.WriteString(strconv.FormatUint(cursor, 10))
	if instance != "" {
		b.WriteString(" --instance ")
		b.WriteString(quotePosixArg(instance))
	}
	return b.String(), nil
}

func remoteVersionCommand(p HostProfile, powerShellCallOp bool) (string, error) {
	platform := p.EffectivePlatform()
	bin := strings.TrimSpace(p.HostBinary)
	if !isSafeRemotePath(bin, platform) {
		return "", errors.New("unsafe remote binary path")
	}
	exe := formatRemoteExecutable(bin, platform, powerShellCallOp)
	if platform == PlatformWindows {
		return exe + " --version", nil
	}
	return "exec " + exe + " --version", nil
}

type boundedSafeBuffer struct {
	mu  sync.Mutex
	max int
	buf bytes.Buffer
}

func (b *boundedSafeBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	rem := b.max - b.buf.Len()
	if rem > 0 {
		chunk := p
		if len(chunk) > rem {
			chunk = chunk[:rem]
		}
		b.buf.Write(chunk)
	}
	return len(p), nil
}

func (b *boundedSafeBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return strings.TrimSpace(b.buf.String())
}

func openRawSSHTransport(ctx context.Context, p HostProfile) (rawConn net.Conn, targetAddr string, transport string, err error) {
	port := p.Port
	if port < 1 || port > 65535 {
		port = 22
	}
	directAddr := net.JoinHostPort(strings.TrimSpace(p.Host), strconv.Itoa(port))

	switch p.Mode {
	case ModeDirect:
		d := &net.Dialer{Timeout: directDialTimeout}
		nc, derr := d.DialContext(ctx, "tcp", directAddr)
		if derr != nil {
			return nil, "", "", fmt.Errorf("SSH dial %s failed: %w", directAddr, derr)
		}
		return nc, directAddr, ModeDirect, nil

	case ModeAuto:
		probeCtx, cancelProbe := context.WithTimeout(ctx, autoProbeTimeout)
		nc, derr := (&net.Dialer{}).DialContext(probeCtx, "tcp", directAddr)
		cancelProbe()
		if derr == nil {
			return nc, directAddr, ModeDirect, nil
		}
		if ctx.Err() != nil {
			return nil, "", "", ctx.Err()
		}
		fallthrough

	case ModeRelay:
		wsURL, effPin, rErr := ResolveRelayConnectURL(ctx, p.RelayURL, p.RelayTLSPin, p.RelayHostID, p.RelayToken)
		if rErr != nil {
			return nil, "", "", rErr
		}
		nc, wErr := DialRelayNetConn(ctx, wsURL, effPin, p.RelayToken)
		if wErr != nil {
			return nil, "", "", wErr
		}
		return nc, "127.0.0.1:22", ModeRelay, nil

	default:
		return nil, "", "", fmt.Errorf("unsupported connection mode %q", p.Mode)
	}
}

func openSSHClient(ctx context.Context, p HostProfile, keyBytes []byte) (sshClient *ssh.Client, transport string, err error) {
	signer, err := ssh.ParsePrivateKey(keyBytes)
	if err != nil {
		return nil, "", errors.New("Import a valid unencrypted SSH private key.")
	}
	expectedFP := strings.TrimSpace(p.HostFingerprint)
	if !ValidFingerprint(expectedFP) {
		return nil, "", errors.New("Host SSH key fingerprint must match SHA256:...")
	}

	rawConn, addr, tr, err := openRawSSHTransport(ctx, p)
	if err != nil {
		return nil, "", err
	}

	cfg := &ssh.ClientConfig{
		User: strings.TrimSpace(p.User),
		Auth: []ssh.AuthMethod{ssh.PublicKeys(signer)},
		HostKeyCallback: func(_ string, _ net.Addr, key ssh.PublicKey) error {
			actual := ssh.FingerprintSHA256(key)
			if subtle.ConstantTimeCompare([]byte(actual), []byte(expectedFP)) != 1 {
				return fmt.Errorf("SSH host key mismatch: expected %s, got %s", expectedFP, actual)
			}
			return nil
		},
		Timeout: sshHandshakeTimeout,
	}

	deadline := time.Now().Add(sshHandshakeTimeout)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	_ = rawConn.SetDeadline(deadline)
	stopCancel := context.AfterFunc(ctx, func() { _ = rawConn.Close() })
	c, chans, reqs, hErr := ssh.NewClientConn(rawConn, addr, cfg)
	if !stopCancel() || hErr != nil {
		_ = rawConn.Close()
		if ctx.Err() != nil {
			return nil, "", ctx.Err()
		}
		return nil, "", hErr
	}
	_ = rawConn.SetDeadline(time.Time{})

	client := ssh.NewClient(c, chans, reqs)
	return client, tr, nil
}

// TestProfile tests SSH/Relay connectivity, pinned SSH host identity, and remote `modex-host --version`.
func TestProfile(ctx context.Context, p HostProfile, keyBytes []byte) TestResult {
	start := time.Now()
	client, tr, err := openSSHClient(ctx, p, keyBytes)
	if err != nil {
		return TestResult{
			OK:        false,
			LatencyMS: time.Since(start).Milliseconds(),
			Error:     err.Error(),
		}
	}
	defer client.Close()

	runVersion := func(psCallOp bool) (string, string, error) {
		cmdStr, cErr := remoteVersionCommand(p, psCallOp)
		if cErr != nil {
			return "", "", cErr
		}
		sess, sErr := client.NewSession()
		if sErr != nil {
			return "", "", sErr
		}
		defer sess.Close()
		var outBuf, errBuf boundedSafeBuffer
		outBuf.max = 4096
		errBuf.max = 4096
		sess.Stdout = &outBuf
		sess.Stderr = &errBuf
		done := make(chan error, 1)
		go func() {
			done <- sess.Run(cmdStr)
		}()
		select {
		case <-ctx.Done():
			_ = sess.Close()
			return "", "", ctx.Err()
		case rErr := <-done:
			return outBuf.String(), errBuf.String(), rErr
		}
	}

	out, errOut, vErr := runVersion(false)
	if vErr != nil && p.EffectivePlatform() == PlatformWindows && windowsBinaryNeedsQuote(p.HostBinary) {
		if out2, errOut2, vErr2 := runVersion(true); vErr2 == nil {
			out, errOut, vErr = out2, errOut2, nil
		} else if errOut == "" {
			errOut = errOut2
		}
	}
	lat := time.Since(start).Milliseconds()
	if vErr != nil {
		msg := vErr.Error()
		if errOut != "" {
			msg = errOut
		}
		return TestResult{
			OK:        false,
			Transport: tr,
			LatencyMS: lat,
			Error:     msg,
		}
	}
	return TestResult{
		OK:            true,
		Transport:     tr,
		LatencyMS:     lat,
		RemoteVersion: out,
	}
}

type remoteWireFrame struct {
	ID        uint64          `json:"id"`
	Result    json.RawMessage `json:"result"`
	Error     json.RawMessage `json:"error"`
	Seq       uint64          `json:"seq"`
	Snapshot  bool            `json:"snapshot"`
	Ephemeral bool            `json:"ephemeral"`
	Message   json.RawMessage `json:"message"`
}

// RemoteHubClient connects a webui.Server to a remote `modex-host` supervisor over
// Direct SSH or Cloud Relay SSH, implementing supervisor Hub semantics alongside
// remote SFTP attachments and `direct-tcpip` loopback tunneling.
type RemoteHubClient struct {
	profile   HostProfile
	transport string
	sshClient *ssh.Client
	sess      *ssh.Session
	stdin     io.WriteCloser
	ready     supervisor.HubReady

	writeMu    sync.Mutex
	mu         sync.Mutex
	next       uint64
	lastCursor uint64
	pending    map[uint64]chan remoteWireFrame
	events     chan supervisor.HubEvent
	done       chan struct{}
	closeOnce  sync.Once
}

// DialProfile connects to a saved remote Modex host over Direct SSH or Cloud Relay
// and attaches to `modex-host` (preferring `--hub`, falling back cleanly to `--attach`
// on older hosts).
func DialProfile(
	ctx context.Context,
	p HostProfile,
	keyBytes []byte,
	instance string,
	opts supervisor.HubDialOptions,
) (*RemoteHubClient, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	sshClient, transport, err := openSSHClient(ctx, p, keyBytes)
	if err != nil {
		return nil, err
	}

	dialAttempt := func(useHub, psCallOp bool) (*ssh.Session, io.WriteCloser, *bufio.Scanner, supervisor.HubReady, error) {
		cmd, err := RemoteAttachCommand(p, opts.Cursor, instance, opts.ClientID, opts.ClientKind, useHub, psCallOp)
		if err != nil {
			return nil, nil, nil, supervisor.HubReady{}, err
		}
		sess, err := sshClient.NewSession()
		if err != nil {
			return nil, nil, nil, supervisor.HubReady{}, err
		}
		inPipe, err := sess.StdinPipe()
		if err != nil {
			_ = sess.Close()
			return nil, nil, nil, supervisor.HubReady{}, err
		}
		outPipe, err := sess.StdoutPipe()
		if err != nil {
			_ = inPipe.Close()
			_ = sess.Close()
			return nil, nil, nil, supervisor.HubReady{}, err
		}
		var errBuf boundedSafeBuffer
		errBuf.max = 4096
		sess.Stderr = &errBuf
		if err := sess.Start(cmd); err != nil {
			_ = inPipe.Close()
			_ = sess.Close()
			return nil, nil, nil, supervisor.HubReady{}, err
		}
		scanner := bufio.NewScanner(outPipe)
		scanner.Buffer(make([]byte, 4096), bridge.MaxResponseFrame)
		type scanResult struct {
			ok   bool
			line []byte
			err  error
		}
		ch := make(chan scanResult, 1)
		go func() {
			ok := scanner.Scan()
			var line []byte
			if ok {
				line = append([]byte(nil), scanner.Bytes()...)
			}
			ch <- scanResult{ok: ok, line: line, err: scanner.Err()}
		}()
		var sr scanResult
		select {
		case <-ctx.Done():
			_ = inPipe.Close()
			_ = sess.Close()
			return nil, nil, nil, supervisor.HubReady{}, ctx.Err()
		case sr = <-ch:
		}
		if !sr.ok {
			_ = inPipe.Close()
			waitDone := make(chan error, 1)
			go func() { waitDone <- sess.Wait() }()
			select {
			case <-waitDone:
			case <-time.After(1 * time.Second):
			}
			_ = sess.Close()
			msg := errBuf.String()
			if msg == "" && sr.err != nil {
				msg = sr.err.Error()
			}
			if msg == "" {
				msg = "remote supervisor closed before handshake"
			}
			return nil, nil, nil, supervisor.HubReady{}, errors.New(msg)
		}
		var ready supervisor.HubReady
		if uErr := json.Unmarshal(sr.line, &ready); uErr != nil {
			_ = inPipe.Close()
			_ = sess.Close()
			return nil, nil, nil, supervisor.HubReady{}, fmt.Errorf("invalid supervisor handshake: %s", errBuf.String())
		}
		if ready.Error != "" {
			_ = inPipe.Close()
			_ = sess.Close()
			return nil, nil, nil, supervisor.HubReady{}, errors.New(ready.Error)
		}
		if !ready.Ready || strings.TrimSpace(ready.Instance) == "" {
			_ = inPipe.Close()
			_ = sess.Close()
			return nil, nil, nil, supervisor.HubReady{}, errors.New("remote supervisor attach rejected")
		}
		if instance != "" && ready.Instance != instance {
			_ = inPipe.Close()
			_ = sess.Close()
			return nil, nil, nil, supervisor.HubReady{}, errors.New("supervisor instance mismatch")
		}
		return sess, inPipe, scanner, ready, nil
	}

	sess, inPipe, scanner, ready, err := dialAttempt(true, false)
	if err != nil && ctx.Err() == nil && shouldRetryLegacyAttach(err) {
		sess, inPipe, scanner, ready, err = dialAttempt(false, false)
	}
	if err != nil && ctx.Err() == nil && p.EffectivePlatform() == PlatformWindows && windowsBinaryNeedsQuote(p.HostBinary) {
		sess2, inPipe2, scanner2, ready2, err2 := dialAttempt(true, true)
		if err2 != nil && shouldRetryLegacyAttach(err2) {
			sess2, inPipe2, scanner2, ready2, err2 = dialAttempt(false, true)
		}
		if err2 == nil {
			sess, inPipe, scanner, ready, err = sess2, inPipe2, scanner2, ready2, nil
		}
	}
	if err != nil {
		_ = sshClient.Close()
		return nil, err
	}

	bufSize := opts.EventBuffer
	if bufSize <= 0 {
		bufSize = 1024
	}
	rc := &RemoteHubClient{
		profile:    p,
		transport:  transport,
		sshClient:  sshClient,
		sess:       sess,
		stdin:      inPipe,
		ready:      ready,
		lastCursor: ready.Cursor,
		pending:    make(map[uint64]chan remoteWireFrame),
		events:     make(chan supervisor.HubEvent, bufSize),
		done:       make(chan struct{}),
	}

	go rc.readLoop(scanner)
	go rc.keepaliveLoop()
	if opts.Heartbeat {
		go rc.heartbeatLoop(25 * time.Second)
	}
	return rc, nil
}

func shouldRetryLegacyAttach(err error) bool {
	if err == nil {
		return false
	}
	lower := strings.ToLower(err.Error())
	return strings.Contains(lower, "-hub") ||
		strings.Contains(lower, "flag provided but not defined") ||
		strings.Contains(lower, "client-kind")
}

func (c *RemoteHubClient) Ready() supervisor.HubReady { return c.ready }

func (c *RemoteHubClient) Transport() string { return c.transport }

func (c *RemoteHubClient) LastCursor() uint64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.lastCursor
}

func (c *RemoteHubClient) Events() <-chan supervisor.HubEvent { return c.events }

func (c *RemoteHubClient) Done() <-chan struct{} { return c.done }

func (c *RemoteHubClient) Close() error {
	c.closeOnce.Do(func() {
		close(c.done)
		// Close the underlying SSH transport first so mux teardown unblocks active writers
		// without touching ssh.channel.sentEOF outside writeMu.
		if c.sshClient != nil {
			_ = c.sshClient.Close()
		}
		if c.sess != nil {
			_ = c.sess.Close()
		}
	})
	return nil
}

func (c *RemoteHubClient) readLoop(scanner *bufio.Scanner) {
	defer close(c.events)
	defer c.Close()
	for scanner.Scan() {
		var frame remoteWireFrame
		if json.Unmarshal(scanner.Bytes(), &frame) != nil {
			return
		}
		if frame.ID > 0 {
			c.mu.Lock()
			ch := c.pending[frame.ID]
			delete(c.pending, frame.ID)
			c.mu.Unlock()
			if ch != nil {
				ch <- frame
			}
			continue
		}
		if len(frame.Message) == 0 {
			continue
		}
		if frame.Seq > 0 {
			c.mu.Lock()
			if frame.Seq > c.lastCursor {
				c.lastCursor = frame.Seq
			}
			c.mu.Unlock()
		}
		var inner struct {
			ID     uint64          `json:"id"`
			Result json.RawMessage `json:"result"`
			Error  json.RawMessage `json:"error"`
			Event  string          `json:"event"`
			Params json.RawMessage `json:"params"`
		}
		if json.Unmarshal(frame.Message, &inner) != nil {
			continue
		}
		// Legacy `--attach` responses arrive inside `seq` journal messages.
		if inner.ID > 0 {
			c.mu.Lock()
			ch := c.pending[inner.ID]
			delete(c.pending, inner.ID)
			c.mu.Unlock()
			if ch != nil {
				ch <- remoteWireFrame{ID: inner.ID, Result: inner.Result, Error: inner.Error}
			}
			continue
		}
		if inner.Event == "" {
			continue
		}
		ev := supervisor.HubEvent{
			Seq:       frame.Seq,
			Snapshot:  frame.Snapshot,
			Ephemeral: frame.Ephemeral,
			Event:     inner.Event,
			Params:    inner.Params,
			Raw:       append(json.RawMessage(nil), frame.Message...),
		}
		if ev.Ephemeral {
			select {
			case c.events <- ev:
			default:
			}
			continue
		}
		select {
		case c.events <- ev:
		case <-c.done:
			return
		}
	}
}

func (c *RemoteHubClient) keepaliveLoop() {
	ticker := time.NewTicker(sshKeepalivePeriod)
	defer ticker.Stop()
	misses := 0
	for {
		select {
		case <-c.done:
			return
		case <-ticker.C:
			doneCh := make(chan error, 1)
			go func() {
				_, _, err := c.sshClient.SendRequest("keepalive@openssh.com", true, nil)
				doneCh <- err
			}()
			timer := time.NewTimer(10 * time.Second)
			var err error
			select {
			case <-c.done:
				timer.Stop()
				return
			case err = <-doneCh:
				timer.Stop()
			case <-timer.C:
				err = errors.New("ssh keepalive timeout")
			}
			if err != nil {
				misses++
				if misses >= sshKeepaliveMaxMiss {
					_ = c.Close()
					return
				}
			} else {
				misses = 0
			}
		}
	}
}

func (c *RemoteHubClient) heartbeatLoop(interval time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-c.done:
			return
		case <-ticker.C:
			c.writeMu.Lock()
			_, err := c.stdin.Write([]byte(`{"heartbeat":true}` + "\n"))
			c.writeMu.Unlock()
			if err != nil {
				_ = c.Close()
				return
			}
		}
	}
}

// Call invokes a Modex bridge command over the remote SSH channel.
func (c *RemoteHubClient) Call(ctx context.Context, method string, params any) (json.RawMessage, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	c.mu.Lock()
	select {
	case <-c.done:
		c.mu.Unlock()
		return nil, errors.New("remote host disconnected")
	default:
	}
	c.next++
	id := c.next
	ch := make(chan remoteWireFrame, 1)
	c.pending[id] = ch
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
	}()

	payload, err := json.Marshal(map[string]any{"id": id, "method": method, "params": params})
	if err != nil {
		return nil, err
	}
	if len(payload) >= bridge.MaxResponseFrame {
		return nil, errors.New("request exceeds frame limit")
	}

	c.writeMu.Lock()
	if err = ctx.Err(); err != nil {
		c.writeMu.Unlock()
		return nil, err
	}
	_, err = c.stdin.Write(append(payload, '\n'))
	c.writeMu.Unlock()
	if err != nil {
		_ = c.Close()
		return nil, err
	}

	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-c.done:
		return nil, errors.New("remote host disconnected")
	case reply := <-ch:
		if len(reply.Error) > 0 && string(reply.Error) != "null" {
			var e struct {
				Message string `json:"message"`
			}
			if json.Unmarshal(reply.Error, &e) == nil && e.Message != "" {
				return nil, fmt.Errorf("%s", e.Message)
			}
			return nil, errors.New("remote supervisor request failed")
		}
		return reply.Result, nil
	}
}

// UploadAttachment streams an uploaded file into the remote host's private attachments dir over SFTP.
func (c *RemoteHubClient) UploadAttachment(
	ctx context.Context,
	safeName string,
	head []byte,
	rest io.Reader,
	maxBytes int64,
) (string, int64, error) {
	return SFTPUpload(ctx, c.sshClient, c.profile.StateDir, c.profile.EffectivePlatform(), safeName, head, rest, maxBytes)
}

// ReadAttachment reads a bounded attachment preview inside the remote host's allowed directories over SFTP.
func (c *RemoteHubClient) ReadAttachment(ctx context.Context, reqPath string, maxBytes int64) ([]byte, error) {
	return SFTPReadFile(ctx, c.sshClient, c.profile.StateDir, c.profile.EffectivePlatform(), reqPath, maxBytes)
}

// ReadWorkspaceFile reads a bounded regular file strictly contained inside both allowedRoot and workspaceRoot over SFTP.
func (c *RemoteHubClient) ReadWorkspaceFile(ctx context.Context, allowedRoot, workspaceRoot, reqPath string, maxBytes int64, allowTruncate bool) ([]byte, string, int64, bool, error) {
	return SFTPReadWorkspaceFile(ctx, c.sshClient, allowedRoot, workspaceRoot, c.profile.EffectivePlatform(), reqPath, maxBytes, allowTruncate)
}

// DialLoopback opens an encrypted SSH `direct-tcpip` stream to a loopback port on the remote host.
func (c *RemoteHubClient) DialLoopback(ctx context.Context, host string, port int) (net.Conn, error) {
	if port < 1 || port > 65535 {
		return nil, errors.New("loopback preview port must be 1..65535")
	}
	h := strings.ToLower(strings.Trim(strings.TrimSpace(host), "[]"))
	if h == "" || h == "localhost" {
		h = "127.0.0.1"
	} else if h != "127.0.0.1" && h != "::1" {
		return nil, errors.New("refusing non-loopback remote tunnel target")
	}

	dial := func(targetHost string) (net.Conn, error) {
		type res struct {
			conn net.Conn
			err  error
		}
		ch := make(chan res)
		go func() {
			nc, err := c.sshClient.Dial("tcp", net.JoinHostPort(targetHost, strconv.Itoa(port)))
			select {
			case ch <- res{conn: nc, err: err}:
			case <-ctx.Done():
				if nc != nil {
					_ = nc.Close()
				}
			case <-c.done:
				if nc != nil {
					_ = nc.Close()
				}
			}
		}()
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-c.done:
			return nil, errors.New("remote host disconnected")
		case r := <-ch:
			return r.conn, r.err
		}
	}

	conn, err := dial(h)
	if err != nil && strings.TrimSpace(host) == "localhost" && h == "127.0.0.1" {
		if conn6, err6 := dial("::1"); err6 == nil {
			return conn6, nil
		}
	}
	return conn, err
}
