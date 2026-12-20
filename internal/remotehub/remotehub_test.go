package remotehub

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/binary"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"golang.org/x/crypto/ssh"

	"github.com/warmdev/modex/internal/hoststate"
	"github.com/warmdev/modex/internal/pair"
	"github.com/warmdev/modex/internal/relayproto"
	"github.com/warmdev/modex/internal/supervisor"
)

func generateTestEd25519(t *testing.T) (privPEM []byte, signer ssh.Signer, fp string) {
	t.Helper()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("GenerateKey: %v", err)
	}
	block, err := ssh.MarshalPrivateKey(priv, "test-key")
	if err != nil {
		t.Fatalf("MarshalPrivateKey: %v", err)
	}
	pemBytes := pem.EncodeToMemory(block)
	s, err := ssh.ParsePrivateKey(pemBytes)
	if err != nil {
		t.Fatalf("ParsePrivateKey: %v", err)
	}
	return pemBytes, s, ssh.FingerprintSHA256(s.PublicKey())
}

func makePrivateTempDir(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "state")
	if err := hoststate.EnsurePrivateDir(dir); err != nil {
		t.Fatalf("EnsurePrivateDir: %v", err)
	}
	return dir
}

func TestProfileStoreLifecycleRedactionAndValidation(t *testing.T) {
	dir := makePrivateTempDir(t)
	store := NewStore(dir)

	clientPEM, _, clientFP := generateTestEd25519(t)
	_, _, hostFP := generateTestEd25519(t)
	if !ValidFingerprint(hostFP) || !ValidFingerprint(clientFP) {
		t.Fatalf("expected valid SHA256 fingerprint, got %s", hostFP)
	}

	// Reject deleting local host.
	if err := store.Delete(LocalProfileID); !errors.Is(err, ErrCannotDeleteLocal) {
		t.Fatalf("expected ErrCannotDeleteLocal, got %v", err)
	}

	// Reject invalid fingerprint / malformed key / missing relay token.
	if _, err := store.Upsert(SaveHostInput{
		Name:            "Bad FP",
		Mode:            ModeDirect,
		Host:            "192.168.1.10",
		User:            "dev",
		HostFingerprint: "not-a-pin",
		PrivateKeyPEM:   string(clientPEM),
	}); err == nil {
		t.Fatal("expected invalid fingerprint rejection")
	}

	if _, err := store.Upsert(SaveHostInput{
		Name:            "Bad Key",
		Mode:            ModeDirect,
		Host:            "192.168.1.10",
		User:            "dev",
		HostFingerprint: hostFP,
		PrivateKeyPEM:   "-----BEGIN FAKE-----\nabc\n-----END FAKE-----",
	}); err == nil {
		t.Fatal("expected invalid private key rejection")
	}

	saved, err := store.Upsert(SaveHostInput{
		Name:            "Workstation",
		Mode:            ModeAuto,
		Platform:        PlatformPOSIX,
		Host:            "100.80.1.5",
		Port:            2222,
		User:            "warmdev",
		HostFingerprint: hostFP,
		PrivateKeyPEM:   string(clientPEM),
		RelayURL:        "https://relay.example.com/",
		RelayTLSPin:     hostFP,
		RelayHostID:     "host-abc-1",
		RelayToken:      "secret-relay-token-xyz",
	})
	if err != nil {
		t.Fatalf("Upsert: %v", err)
	}

	pub := saved.ToPublic()
	pubJSON, _ := json.Marshal(pub)
	if strings.Contains(string(pubJSON), "secret-relay-token-xyz") || strings.Contains(string(pubJSON), "BEGIN OPENSSH") {
		t.Fatalf("PublicProfile leaked secrets: %s", string(pubJSON))
	}
	if !pub.HasRelayToken || !pub.HasKey || pub.KeySource != "managed" {
		t.Fatalf("unexpected public flags: %+v", pub)
	}

	if runtime.GOOS != "windows" {
		if info, sErr := os.Stat(dir); sErr != nil || info.Mode().Perm() != 0700 {
			t.Fatalf("expected 0700 dir perm, got %v %v", info.Mode().Perm(), sErr)
		}
		if info, sErr := os.Stat(store.hostsFile()); sErr != nil || info.Mode().Perm() != 0600 {
			t.Fatalf("expected 0600 profiles perm, got %v %v", info.Mode().Perm(), sErr)
		}
		if info, sErr := os.Stat(store.managedKeyPath(saved.ID)); sErr != nil || info.Mode().Perm() != 0600 {
			t.Fatalf("expected 0600 managed key perm, got %v %v", info.Mode().Perm(), sErr)
		}
	}

	// Editing name without resending RelayToken or PrivateKeyPEM preserves both.
	updated, err := store.Upsert(SaveHostInput{
		ID:              saved.ID,
		Name:            "Workstation Pro",
		Mode:            ModeAuto,
		Platform:        PlatformPOSIX,
		Host:            "[::1]",
		Port:            2222,
		User:            "warmdev",
		HostFingerprint: hostFP,
		RelayURL:        "https://relay.example.com",
		RelayTLSPin:     hostFP,
		RelayHostID:     "host-abc-1",
	})
	if err != nil {
		t.Fatalf("Upsert edit: %v", err)
	}
	if updated.Host != "::1" {
		t.Fatalf("expected bracketed IPv6 normalized to ::1, got %q", updated.Host)
	}
	if updated.RelayToken != "secret-relay-token-xyz" || !updated.HasManagedKey {
		t.Fatalf("edit dropped preserved token/key: %+v", updated)
	}

	loadedKey, err := store.LoadKeyBytes(updated)
	if err != nil || !bytes.Equal(bytes.TrimSpace(loadedKey), bytes.TrimSpace(clientPEM)) {
		t.Fatalf("LoadKeyBytes mismatch: %v", err)
	}

	// Managed keys must strictly fail OpenPrivateFile if permissions loosen on POSIX.
	if runtime.GOOS != "windows" {
		keyPath := store.managedKeyPath(updated.ID)
		if err := os.Chmod(keyPath, 0644); err != nil {
			t.Fatal(err)
		}
		if _, err := store.LoadKeyBytes(updated); err == nil {
			t.Fatal("expected OpenPrivateFile rejection for 0644 managed key")
		}
		if err := os.Chmod(keyPath, 0600); err != nil {
			t.Fatal(err)
		}
	}

	// ClearManagedKey transitions cleanly to external IdentityPath and removes managed key file.
	extKeyPath := filepath.Join(dir, "ext-id_ed25519")
	if err := os.WriteFile(extKeyPath, clientPEM, 0600); err != nil {
		t.Fatal(err)
	}
	switchedKey, err := store.Upsert(SaveHostInput{
		ID:              updated.ID,
		Name:            updated.Name,
		Mode:            ModeAuto,
		Platform:        PlatformPOSIX,
		Host:            "::1",
		Port:            2222,
		User:            "warmdev",
		HostFingerprint: hostFP,
		IdentityPath:    extKeyPath,
		ClearManagedKey: true,
		RelayURL:        "https://relay.example.com",
		RelayTLSPin:     hostFP,
		RelayHostID:     "host-abc-1",
	})
	if err != nil {
		t.Fatalf("ClearManagedKey Upsert: %v", err)
	}
	if switchedKey.HasManagedKey || switchedKey.IdentityPath != extKeyPath {
		t.Fatalf("expected switched identity path without managed key, got %+v", switchedKey)
	}
	if _, err := os.Stat(store.managedKeyPath(saved.ID)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected managed key removed after ClearManagedKey, got %v", err)
	}

	// Reject malformed host smuggling (host/path, host:port, user@host).
	for _, badHost := range []string{"10.0.0.1/path", "10.0.0.1:2222", "user@10.0.0.1", "host\nname"} {
		if _, err := store.Upsert(SaveHostInput{
			Name:            "Bad Host",
			Mode:            ModeDirect,
			Host:            badHost,
			User:            "dev",
			HostFingerprint: hostFP,
			IdentityPath:    extKeyPath,
		}); err == nil {
			t.Fatalf("expected host validation error for %q", badHost)
		}
	}

	// Re-save managed key so Delete cleanup assertion below covers deleting a managed key file.
	reManaged, err := store.Upsert(SaveHostInput{
		ID:              switchedKey.ID,
		Name:            switchedKey.Name,
		Mode:            ModeAuto,
		Platform:        PlatformPOSIX,
		Host:            "::1",
		Port:            2222,
		User:            "warmdev",
		HostFingerprint: hostFP,
		PrivateKeyPEM:   string(clientPEM),
		RelayURL:        "https://relay.example.com",
		RelayTLSPin:     hostFP,
		RelayHostID:     "host-abc-1",
	})
	if err != nil || !reManaged.HasManagedKey {
		t.Fatalf("re-save managed key failed: %+v err=%v", reManaged, err)
	}

	// Delete wipes both entry and managed key file.
	keyFile := store.managedKeyPath(saved.ID)
	if _, err := os.Stat(keyFile); err != nil {
		t.Fatalf("expected managed key file %s: %v", keyFile, err)
	}
	if err := store.Delete(saved.ID); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if _, err := os.Stat(keyFile); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected managed key file deleted, got %v", err)
	}

	// Test ParsePairURI using canonical modex://pair URI encoding.
	pairURI, err := pair.Payload{
		Host:        "100.80.1.2",
		SSHPort:     22,
		SSHUser:     "warmdev",
		SSHPin:      hostFP,
		Platform:    "posix",
		DisplayName: "HomeBox",
	}.Encode()
	if err != nil {
		t.Fatalf("Payload.Encode: %v", err)
	}
	parsed, err := ParsePairURI(pairURI)
	if err != nil {
		t.Fatalf("ParsePairURI: %v", err)
	}
	if parsed.Host != "100.80.1.2" || parsed.User != "warmdev" || parsed.Name != "HomeBox" || parsed.HostFingerprint != hostFP {
		t.Fatalf("unexpected ParsePairURI output: %+v", parsed)
	}
}

type fakeSSHServer struct {
	addr       string
	ln         net.Listener
	hostFP     string
	stateRoot  string
	legacyOnly bool
	lastCmdMu  sync.Mutex
	lastCmd    string
}

func startFakeSSHServer(t *testing.T, clientSigner ssh.Signer, stateRoot string, legacyOnly bool) *fakeSSHServer {
	t.Helper()
	_, hostSigner, hostFP := generateTestEd25519(t)

	cfg := &ssh.ServerConfig{
		PublicKeyCallback: func(_ ssh.ConnMetadata, pub ssh.PublicKey) (*ssh.Permissions, error) {
			if bytes.Equal(pub.Marshal(), clientSigner.PublicKey().Marshal()) {
				return &ssh.Permissions{}, nil
			}
			return nil, errors.New("unauthorized key")
		},
	}
	cfg.AddHostKey(hostSigner)

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen fake ssh: %v", err)
	}

	srv := &fakeSSHServer{
		addr:       ln.Addr().String(),
		ln:         ln,
		hostFP:     hostFP,
		stateRoot:  stateRoot,
		legacyOnly: legacyOnly,
	}

	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go srv.serveConn(conn, cfg)
		}
	}()

	t.Cleanup(func() { _ = ln.Close() })
	return srv
}

func (s *fakeSSHServer) serveConn(raw net.Conn, cfg *ssh.ServerConfig) {
	sconn, chans, reqs, err := ssh.NewServerConn(raw, cfg)
	if err != nil {
		_ = raw.Close()
		return
	}
	defer sconn.Close()

	go func() {
		for req := range reqs {
			if req.WantReply {
				_ = req.Reply(true, nil)
			}
		}
	}()

	for newCh := range chans {
		switch newCh.ChannelType() {
		case "session":
			ch, reqs, err := newCh.Accept()
			if err != nil {
				continue
			}
			go s.serveSession(ch, reqs)
		case "direct-tcpip":
			var d struct {
				DestHost string
				DestPort uint32
				OrigHost string
				OrigPort uint32
			}
			if err := ssh.Unmarshal(newCh.ExtraData(), &d); err != nil {
				_ = newCh.Reject(ssh.Prohibited, "bad payload")
				continue
			}
			target, err := net.DialTimeout("tcp", net.JoinHostPort(d.DestHost, strconvItoa(int(d.DestPort))), 2*time.Second)
			if err != nil {
				_ = newCh.Reject(ssh.ConnectionFailed, err.Error())
				continue
			}
			ch, reqs, err := newCh.Accept()
			if err != nil {
				_ = target.Close()
				continue
			}
			go ssh.DiscardRequests(reqs)
			go func() {
				defer ch.Close()
				defer target.Close()
				go io.Copy(target, ch)
				_, _ = io.Copy(ch, target)
			}()
		default:
			_ = newCh.Reject(ssh.UnknownChannelType, "unsupported")
		}
	}
}

func strconvItoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b [20]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}

func (s *fakeSSHServer) serveSession(ch ssh.Channel, reqs <-chan *ssh.Request) {
	defer ch.Close()
	for req := range reqs {
		switch req.Type {
		case "exec":
			var p struct{ Command string }
			_ = ssh.Unmarshal(req.Payload, &p)
			s.lastCmdMu.Lock()
			s.lastCmd = p.Command
			s.lastCmdMu.Unlock()
			_ = req.Reply(true, nil)

			if strings.Contains(p.Command, "--version") {
				_, _ = ch.Write([]byte("modex-host 0.1.0-test (abc123)\n"))
				_, _ = ch.SendRequest("exit-status", false, ssh.Marshal(struct{ Status uint32 }{0}))
				return
			}
			if strings.Contains(p.Command, "--hub") && s.legacyOnly {
				_, _ = ch.Stderr().Write([]byte("flag provided but not defined: -hub\n"))
				_, _ = ch.SendRequest("exit-status", false, ssh.Marshal(struct{ Status uint32 }{2}))
				return
			}

			isHub := strings.Contains(p.Command, "--hub")
			ready := map[string]any{
				"ready":        true,
				"hub":          isHub,
				"instance":     "inst-remote-1",
				"backend":      "codex",
				"capabilities": []string{"preview_tunnel", "multi_client"},
				"runtimes":     []string{"codex", "claude"},
			}
			b, _ := json.Marshal(ready)
			_, _ = ch.Write(append(b, '\n'))

			if isHub {
				ev, _ := json.Marshal(map[string]any{
					"seq": 1,
					"message": map[string]any{
						"event":  "thread/name/updated",
						"params": map[string]any{"thread_id": "t-1", "title": "Remote Hello"},
					},
				})
				_, _ = ch.Write(append(ev, '\n'))
			}

			sc := bufio.NewScanner(ch)
			for sc.Scan() {
				var cmd map[string]any
				if json.Unmarshal(sc.Bytes(), &cmd) != nil {
					continue
				}
				if _, hb := cmd["heartbeat"]; hb {
					continue
				}
				idFloat, _ := cmd["id"].(float64)
				method, _ := cmd["method"].(string)
				if isHub {
					rep, _ := json.Marshal(map[string]any{
						"id":     uint64(idFloat),
						"result": map[string]any{"echo_method": method},
					})
					_, _ = ch.Write(append(rep, '\n'))
				} else {
					rep, _ := json.Marshal(map[string]any{
						"seq": 2,
						"message": map[string]any{
							"id":     uint64(idFloat),
							"result": map[string]any{"legacy_echo": method},
						},
					})
					_, _ = ch.Write(append(rep, '\n'))
				}
			}
			return

		case "subsystem":
			var p struct{ Subsystem string }
			_ = ssh.Unmarshal(req.Payload, &p)
			if p.Subsystem != "sftp" {
				_ = req.Reply(false, nil)
				return
			}
			_ = req.Reply(true, nil)
			serveFakeSFTP(ch, s.stateRoot)
			return

		default:
			if req.WantReply {
				_ = req.Reply(false, nil)
			}
		}
	}
}

func sftpWireToLocalPath(wirePath string) string {
	p := wirePath
	if runtime.GOOS == "windows" && len(p) >= 3 && p[0] == '/' &&
		((p[1] >= 'A' && p[1] <= 'Z') || (p[1] >= 'a' && p[1] <= 'z')) && p[2] == ':' {
		p = p[1:]
	}
	return filepath.FromSlash(p)
}

func localToSFTPWirePath(localPath string) string {
	slash := filepath.ToSlash(localPath)
	if runtime.GOOS == "windows" && isWindowsDrivePath(slash) && !strings.HasPrefix(slash, "/") {
		return "/" + slash
	}
	return slash
}

func serveFakeSFTP(rw io.ReadWriter, stateRoot string) {
	handles := map[string]string{}
	hseq := 0
	for {
		var lbuf [4]byte
		if _, err := io.ReadFull(rw, lbuf[:]); err != nil {
			return
		}
		plen := binary.BigEndian.Uint32(lbuf[:])
		pkt := make([]byte, plen)
		if _, err := io.ReadFull(rw, pkt); err != nil {
			return
		}
		typ := pkt[0]
		body := pkt[1:]

		sendPkt := func(rTyp byte, rBody []byte) {
			out := make([]byte, 0, 5+len(rBody))
			out = appendUint32(out, uint32(1+len(rBody)))
			out = append(out, rTyp)
			out = append(out, rBody...)
			_, _ = rw.Write(out)
		}
		sendStatus := func(id, code uint32, msg string) {
			var b []byte
			b = appendUint32(b, id)
			b = appendUint32(b, code)
			b = appendString(b, msg)
			b = appendString(b, "en")
			sendPkt(sshFXPStatus, b)
		}

		if typ == sshFXPInit {
			sendPkt(sshFXPVersion, appendUint32(nil, 3))
			continue
		}
		if len(body) < 4 {
			return
		}
		id := binary.BigEndian.Uint32(body[:4])
		rest := body[4:]

		switch typ {
		case sshFXPRealpath:
			p, _, _ := readString(rest)
			if p == "." {
				p = localToSFTPWirePath(filepath.Dir(filepath.Dir(stateRoot)))
			} else {
				local := filepath.Clean(sftpWireToLocalPath(p))
				if resolved, err := filepath.EvalSymlinks(local); err == nil {
					local = resolved
				}
				p = localToSFTPWirePath(local)
			}
			var b []byte
			b = appendUint32(b, id)
			b = appendUint32(b, 1)
			b = appendString(b, p)
			b = appendString(b, p)
			b = appendUint32(b, 0)
			sendPkt(sshFXPName, b)

		case sshFXPStat:
			p, _, _ := readString(rest)
			info, err := os.Stat(sftpWireToLocalPath(p))
			if err != nil {
				sendStatus(id, 2, err.Error())
			} else {
				var b []byte
				b = appendUint32(b, id)
				b = appendUint32(b, sshAttrSize|sshAttrPermissions)
				b = appendUint64(b, uint64(info.Size()))
				perm := uint32(info.Mode().Perm())
				if info.Mode().IsRegular() {
					perm |= 0o100000
				} else if info.IsDir() {
					perm |= 0o040000
				}
				b = appendUint32(b, perm)
				sendPkt(sshFXPAttrs, b)
			}

		case sshFXPMkdir:
			p, _, _ := readString(rest)
			if err := os.MkdirAll(sftpWireToLocalPath(p), 0700); err != nil {
				sendStatus(id, 4, err.Error())
			} else {
				sendStatus(id, sshFXOK, "ok")
			}

		case sshFXPOpen:
			p, afterP, _ := readString(rest)
			if len(afterP) < 4 {
				sendStatus(id, 4, "bad flags")
				continue
			}
			pflags := binary.BigEndian.Uint32(afterP[:4])
			localPath := sftpWireToLocalPath(p)
			if pflags&sshFXFWrite != 0 {
				if err := os.WriteFile(localPath, nil, 0600); err != nil {
					sendStatus(id, 4, err.Error())
					continue
				}
			} else if _, err := os.Stat(localPath); err != nil {
				sendStatus(id, 2, err.Error())
				continue
			}
			hseq++
			h := "h" + strconvItoa(hseq)
			handles[h] = localPath
			var b []byte
			b = appendUint32(b, id)
			b = appendString(b, h)
			sendPkt(sshFXPHandle, b)

		case sshFXPWrite:
			h, r1, _ := readString(rest)
			if len(r1) < 8 {
				sendStatus(id, 4, "short write")
				continue
			}
			off := binary.BigEndian.Uint64(r1[:8])
			data, _, _ := readString(r1[8:])
			f, err := os.OpenFile(handles[h], os.O_WRONLY, 0600)
			if err != nil {
				sendStatus(id, 4, err.Error())
				continue
			}
			_, err = f.WriteAt([]byte(data), int64(off))
			_ = f.Close()
			if err != nil {
				sendStatus(id, 4, err.Error())
			} else {
				sendStatus(id, sshFXOK, "ok")
			}

		case sshFXPRead:
			h, r1, _ := readString(rest)
			if len(r1) < 12 {
				sendStatus(id, 4, "short read")
				continue
			}
			off := binary.BigEndian.Uint64(r1[:8])
			sz := binary.BigEndian.Uint32(r1[8:12])
			rawFile, err := os.ReadFile(handles[h])
			if err != nil {
				sendStatus(id, 4, err.Error())
				continue
			}
			if int(off) >= len(rawFile) {
				sendStatus(id, sshFXEOF, "eof")
				continue
			}
			end := int(off) + int(sz)
			if end > len(rawFile) {
				end = len(rawFile)
			}
			var b []byte
			b = appendUint32(b, id)
			b = appendString(b, string(rawFile[off:end]))
			sendPkt(sshFXPData, b)

		case sshFXPClose:
			h, _, _ := readString(rest)
			delete(handles, h)
			sendStatus(id, sshFXOK, "ok")

		case sshFXPRemove:
			p, _, _ := readString(rest)
			_ = os.Remove(sftpWireToLocalPath(p))
			sendStatus(id, sshFXOK, "ok")
		}
	}
}

func TestDirectSSHAttachSFTPLoopbackAndLegacyFallback(t *testing.T) {
	homeRoot := makePrivateTempDir(t)
	remoteState := filepath.Join(homeRoot, ".local", "state", "modex-phone")
	if err := os.MkdirAll(filepath.Join(remoteState, "attachments"), 0700); err != nil {
		t.Fatal(err)
	}

	clientPEM, clientSigner, _ := generateTestEd25519(t)
	srv := startFakeSSHServer(t, clientSigner, remoteState, false)

	host, portStr, _ := net.SplitHostPort(srv.addr)
	port := 0
	for i := 0; i < len(portStr); i++ {
		port = port*10 + int(portStr[i]-'0')
	}

	prof := HostProfile{
		ID:              "host_direct",
		Name:            "Remote Box",
		Mode:            ModeDirect,
		Platform:        PlatformPOSIX,
		Host:            host,
		Port:            port,
		User:            "warmdev",
		HostFingerprint: srv.hostFP,
		StateDir:        remoteState,
	}

	// Host key mismatch must fail immediately.
	badProf := prof
	badProf.HostFingerprint = "SHA256:" + strings.Repeat("A", 43)
	resBad := TestProfile(context.Background(), badProf, clientPEM)
	if resBad.OK || !strings.Contains(resBad.Error, "mismatch") {
		t.Fatalf("expected SSH host key mismatch, got %+v", resBad)
	}

	// TestProfile verifies SSH + remote modex-host --version.
	resOK := TestProfile(context.Background(), prof, clientPEM)
	if !resOK.OK || resOK.Transport != ModeDirect || resOK.RemoteVersion != "modex-host 0.1.0-test (abc123)" {
		t.Fatalf("TestProfile failed: %+v", resOK)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	rc, err := DialProfile(ctx, prof, clientPEM, "", supervisor.HubDialOptions{
		ClientID:   "desktop0000000001",
		ClientKind: "desktop",
		Heartbeat:  true,
	})
	if err != nil {
		t.Fatalf("DialProfile: %v", err)
	}
	defer rc.Close()

	if !rc.Ready().Hub || rc.Transport() != ModeDirect {
		t.Fatalf("unexpected ready/transport: %+v tr=%s", rc.Ready(), rc.Transport())
	}

	select {
	case ev := <-rc.Events():
		if ev.Event != "thread/name/updated" {
			t.Fatalf("unexpected event: %+v", ev)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for hub event")
	}

	rawRes, err := rc.Call(ctx, "threads/list", map[string]any{})
	if err != nil || !strings.Contains(string(rawRes), `"echo_method":"threads/list"`) {
		t.Fatalf("Call over SSH failed: res=%s err=%v", string(rawRes), err)
	}

	// SFTP upload + read + path traversal rejection.
	upPath, upBytes, err := rc.UploadAttachment(ctx, "pic.png", []byte("\x89PNG"), bytes.NewReader([]byte("\r\n\x1a\nDATA")), 1024)
	if err != nil || upBytes != 12 || !strings.Contains(upPath, "/attachments/att-") {
		t.Fatalf("UploadAttachment failed: path=%s bytes=%d err=%v", upPath, upBytes, err)
	}
	gotBytes, err := rc.ReadAttachment(ctx, upPath, 1024)
	if err != nil || !bytes.Equal(gotBytes, []byte("\x89PNG\r\n\x1a\nDATA")) {
		t.Fatalf("ReadAttachment failed: len=%d err=%v", len(gotBytes), err)
	}
	if _, err := rc.ReadAttachment(ctx, filepath.Join(homeRoot, "secret.txt"), 1024); !errors.Is(err, ErrForbiddenPath) {
		t.Fatalf("expected ErrForbiddenPath outside attachments dir, got %v", err)
	}
	t.Run("SymlinkEscape", func(t *testing.T) {
		outsideFile := filepath.Join(homeRoot, "outside-secret.png")
		if err := os.WriteFile(outsideFile, []byte("\x89PNG\r\n\x1a\nSECRET"), 0600); err != nil {
			t.Fatal(err)
		}
		escapeLink := filepath.Join(remoteState, "attachments", "escape.png")
		if err := os.Symlink(outsideFile, escapeLink); err != nil {
			t.Skipf("symlink creation unavailable: %v", err)
		}
		if _, err := rc.ReadAttachment(ctx, escapeLink, 1024); !errors.Is(err, ErrForbiddenPath) {
			t.Fatalf("expected ErrForbiddenPath for symlink escape, got %v", err)
		}
	})

	t.Run("WorkspaceFileReadTruncateAndJail", func(t *testing.T) {
		wsRoot := filepath.Join(homeRoot, "ws-repo")
		if err := os.MkdirAll(filepath.Join(wsRoot, "src"), 0700); err != nil {
			t.Fatal(err)
		}
		codeFile := filepath.Join(wsRoot, "src", "main.go")
		content := "package main\nfunc main() { println(\"hello world\") }\n"
		if err := os.WriteFile(codeFile, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
		data, canon, size, truncated, err := rc.ReadWorkspaceFile(ctx, wsRoot, wsRoot, "src/main.go", 1024, true)
		if err != nil || string(data) != content || size != int64(len(content)) || truncated || !strings.HasSuffix(canon, "src/main.go") {
			t.Fatalf("ReadWorkspaceFile valid: err=%v len=%d size=%d trunc=%v canon=%q", err, len(data), size, truncated, canon)
		}
		// Truncation when allowTruncate=true.
		data, _, size, truncated, err = rc.ReadWorkspaceFile(ctx, wsRoot, wsRoot, "src/main.go", 12, true)
		if err != nil || string(data) != content[:12] || size != int64(len(content)) || !truncated {
			t.Fatalf("ReadWorkspaceFile truncate: err=%v data=%q size=%d trunc=%v", err, string(data), size, truncated)
		}
		// Strict size error when allowTruncate=false.
		if _, _, _, _, err := rc.ReadWorkspaceFile(ctx, wsRoot, wsRoot, "src/main.go", 12, false); err == nil || !strings.Contains(err.Error(), "exceeds") {
			t.Fatalf("expected size limit error when allowTruncate=false, got %v", err)
		}
		// Traversal rejection.
		if _, _, _, _, err := rc.ReadWorkspaceFile(ctx, wsRoot, wsRoot, "../secret.txt", 1024, true); !errors.Is(err, ErrForbiddenPath) {
			t.Fatalf("expected ErrForbiddenPath on ../ traversal, got %v", err)
		}
		// Symlink escape rejection (both file symlink and symlinked subdir workspace).
		outsideDir := filepath.Join(homeRoot, "outside-dir")
		if err := os.MkdirAll(outsideDir, 0700); err != nil {
			t.Fatal(err)
		}
		outside := filepath.Join(outsideDir, "outside.txt")
		if err := os.WriteFile(outside, []byte("nope"), 0600); err != nil {
			t.Fatal(err)
		}
		wsLink := filepath.Join(wsRoot, "escape.txt")
		if err := os.Symlink(outside, wsLink); err == nil {
			if _, _, _, _, err := rc.ReadWorkspaceFile(ctx, wsRoot, wsRoot, "escape.txt", 1024, true); !errors.Is(err, ErrForbiddenPath) {
				t.Fatalf("expected ErrForbiddenPath on workspace symlink escape, got %v", err)
			}
		}
		dirLink := filepath.Join(wsRoot, "link-dir")
		if err := os.Symlink(outsideDir, dirLink); err == nil {
			if _, _, _, _, err := rc.ReadWorkspaceFile(ctx, wsRoot, dirLink, "outside.txt", 1024, true); !errors.Is(err, ErrForbiddenPath) {
				t.Fatalf("expected ErrForbiddenPath on symlinked subdir workspace escape, got %v", err)
			}
		}
	})

	// DialLoopback (`direct-tcpip`) against a local TCP echo listener.
	echoLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer echoLn.Close()
	go func() {
		c, e := echoLn.Accept()
		if e != nil {
			return
		}
		defer c.Close()
		_, _ = c.Write([]byte("HTTP/1.1 200 OK\r\n\r\nhi"))
	}()
	echoPort := echoLn.Addr().(*net.TCPAddr).Port
	tunConn, err := rc.DialLoopback(ctx, "127.0.0.1", echoPort)
	if err != nil {
		t.Fatalf("DialLoopback: %v", err)
	}
	buf, _ := io.ReadAll(tunConn)
	_ = tunConn.Close()
	if !strings.Contains(string(buf), "200 OK") {
		t.Fatalf("unexpected loopback tunnel bytes: %q", string(buf))
	}
	if _, err := rc.DialLoopback(ctx, "169.254.169.254", 80); err == nil {
		t.Fatal("expected non-loopback DialLoopback rejection")
	}

	// Legacy supervisor without --hub falls back cleanly to --attach.
	legacySrv := startFakeSSHServer(t, clientSigner, remoteState, true)
	lHost, lPortStr, _ := net.SplitHostPort(legacySrv.addr)
	lPort := 0
	for i := 0; i < len(lPortStr); i++ {
		lPort = lPort*10 + int(lPortStr[i]-'0')
	}
	legacyProf := prof
	legacyProf.Host = lHost
	legacyProf.Port = lPort
	legacyProf.HostFingerprint = legacySrv.hostFP
	rcLegacy, err := DialProfile(ctx, legacyProf, clientPEM, "", supervisor.HubDialOptions{
		ClientID:   "desktop0000000002",
		ClientKind: "desktop",
	})
	if err != nil {
		t.Fatalf("legacy DialProfile failed: %v", err)
	}
	defer rcLegacy.Close()
	rawLegacy, err := rcLegacy.Call(ctx, "status", nil)
	if err != nil || !strings.Contains(string(rawLegacy), `"legacy_echo":"status"`) {
		t.Fatalf("legacy Call failed: res=%s err=%v", string(rawLegacy), err)
	}
}

func TestCloudRelayDiscoveryPOPSelectionTLSPinAndAutoFallback(t *testing.T) {
	clientPEM, clientSigner, _ := generateTestEd25519(t)
	stateRoot := makePrivateTempDir(t)
	sshSrv := startFakeSSHServer(t, clientSigner, stateRoot, false)

	var relaySrv *httptest.Server
	relaySrv = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer tok-relay-123" && r.URL.Path != "/v1/ping" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/v1/ping":
			w.WriteHeader(http.StatusOK)
		case "/v1/relays":
			_ = json.NewEncoder(w).Encode(relayproto.RelaysResponse{
				Relays: []relayproto.RelayPOP{
					{ID: "sgp", Region: "sg", WSURL: httpToWSBase(relaySrv.URL), PingURL: relaySrv.URL + "/v1/ping", Healthy: true},
				},
				TTLSeconds: 60,
			})
		case "/v1/hosts":
			_ = json.NewEncoder(w).Encode(relayproto.HostsResponse{
				Hosts: []relayproto.HostSummary{
					{
						HostID:     "host-cloud-1",
						Name:       "Home Desktop",
						Kind:       "posix",
						Online:     true,
						SSHUser:    "warmdev",
						SSHHostPin: sshSrv.hostFP,
						HomePOP:    "sgp",
					},
				},
			})
		case "/v1/client/ws":
			ws, err := websocket.Accept(w, r, nil)
			if err != nil {
				return
			}
			nc := websocket.NetConn(context.Background(), ws, websocket.MessageBinary)
			sshTCP, err := net.Dial("tcp", sshSrv.addr)
			if err != nil {
				_ = nc.Close()
				return
			}
			go func() {
				defer nc.Close()
				defer sshTCP.Close()
				_, _ = io.Copy(sshTCP, nc)
			}()
			_, _ = io.Copy(nc, sshTCP)
			_ = nc.Close()
			_ = sshTCP.Close()
		default:
			http.NotFound(w, r)
		}
	}))
	defer relaySrv.Close()

	relayPin := certFingerprintSHA256(relaySrv.Certificate().Raw)

	// TLS pin mismatch must be rejected.
	if _, err := DiscoverRelayHosts(context.Background(), relaySrv.URL, "SHA256:"+strings.Repeat("B", 43), "tok-relay-123"); err == nil {
		t.Fatal("expected relay TLS pin mismatch error")
	}

	hosts, err := DiscoverRelayHosts(context.Background(), relaySrv.URL, relayPin, "tok-relay-123")
	if err != nil || len(hosts) != 1 || hosts[0].HostID != "host-cloud-1" || hosts[0].SSHHostPin != sshSrv.hostFP {
		t.Fatalf("DiscoverRelayHosts failed: hosts=%+v err=%v", hosts, err)
	}

	// Pick an unreachable local port so ModeAuto drops immediately into Cloud Relay.
	closedLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	deadPort := closedLn.Addr().(*net.TCPAddr).Port
	_ = closedLn.Close()

	prof := HostProfile{
		ID:              "host_auto_relay",
		Name:            "Cloud Box",
		Mode:            ModeAuto,
		Platform:        PlatformPOSIX,
		Host:            "127.0.0.1",
		Port:            deadPort,
		User:            "warmdev",
		HostFingerprint: sshSrv.hostFP,
		RelayURL:        relaySrv.URL,
		RelayTLSPin:     relayPin,
		RelayHostID:     "host-cloud-1",
		RelayToken:      "tok-relay-123",
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	rc, err := DialProfile(ctx, prof, clientPEM, "", supervisor.HubDialOptions{
		ClientID:   "desktop0000000003",
		ClientKind: "desktop",
	})
	if err != nil {
		t.Fatalf("DialProfile Auto->Relay failed: %v", err)
	}
	defer rc.Close()

	if rc.Transport() != ModeRelay {
		t.Fatalf("expected ModeRelay transport on fallback, got %q", rc.Transport())
	}
	raw, err := rc.Call(ctx, "agents/list", nil)
	if err != nil || !strings.Contains(string(raw), `"echo_method":"agents/list"`) {
		t.Fatalf("Call over Cloud Relay SSH failed: res=%s err=%v", string(raw), err)
	}
}

func TestRelayURLValidationRedirectsMultiPOPAndSFTPCancel(t *testing.T) {
	// URL validation rejects userinfo, query, fragment, non-loopback cleartext, invalid ports.
	badURLs := []string{
		"",
		"https://user:pass@relay.example.com",
		"https://relay.example.com?q=1",
		"https://relay.example.com#frag",
		"http://relay.example.com",
		"ws://relay.example.com",
		"ftp://relay.example.com",
		"https://relay.example.com:99999",
		"https://relay.example.com\nX",
	}
	for _, u := range badURLs {
		if ValidRelayControlURL(u) {
			t.Fatalf("ValidRelayControlURL accepted unsafe URL %q", u)
		}
	}
	for _, u := range []string{
		"https://relay.example.com:8443",
		"wss://relay.example.com",
		"http://127.0.0.1:8080",
		"http://[::1]:8080",
		"ws://localhost:9000",
	} {
		if !ValidRelayControlURL(u) {
			t.Fatalf("ValidRelayControlURL rejected valid URL %q", u)
		}
	}
	if !ValidateRelayWSURL("wss://relay.example.com/v1/client/ws?host_id=h1") {
		t.Fatal("ValidateRelayWSURL rejected valid wss URL with query")
	}
	if ValidateRelayWSURL("https://relay.example.com/v1/client/ws?host_id=h1") || ValidateRelayWSURL("ws://evil.example.com/v1/client/ws?host_id=h1") {
		t.Fatal("ValidateRelayWSURL accepted non-wss or remote ws scheme")
	}
	if _, err := DialRelayNetConn(context.Background(), "ws://evil.example.com/v1/client/ws?host_id=h1", "", "tok"); err == nil {
		t.Fatal("DialRelayNetConn allowed non-loopback ws:// URL")
	}

	// Negative ParsePairURI checks.
	for _, badPair := range []string{"http://not-pair", "modex://pair/v1?h=127.0.0.1&u=dev"} {
		if _, err := ParsePairURI(badPair); err == nil {
			t.Fatalf("expected ParsePairURI error for %q", badPair)
		}
	}

	// SSRF ping target must never be dialed; multi-POP picks fastest healthy valid POP.
	ssrfHit := false
	ssrfSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ssrfHit = true
		w.WriteHeader(http.StatusOK)
	}))
	defer ssrfSrv.Close()

	var fastSrv, slowSrv *httptest.Server
	fastSrv = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer fastSrv.Close()
	slowSrv = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(80 * time.Millisecond)
		w.WriteHeader(http.StatusOK)
	}))
	defer slowSrv.Close()

	fastPin := certFingerprintSHA256(fastSrv.Certificate().Raw)
	slowPin := certFingerprintSHA256(slowSrv.Certificate().Raw)

	var ctrlMode string
	var ctrlSrv *httptest.Server
	ctrlSrv = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch ctrlMode {
		case "redirect":
			http.Redirect(w, r, ssrfSrv.URL, http.StatusFound)
			return
		case "error500":
			http.Error(w, "boom", http.StatusInternalServerError)
			return
		case "notfound":
			http.NotFound(w, r)
			return
		case "bad_ws":
			_ = json.NewEncoder(w).Encode(relayproto.RelaysResponse{
				Relays: []relayproto.RelayPOP{{ID: "bad", WSURL: "ws://downgrade.example.com", Healthy: true}},
			})
			return
		}
		switch r.URL.Path {
		case "/v1/relays":
			_ = json.NewEncoder(w).Encode(relayproto.RelaysResponse{
				Relays: []relayproto.RelayPOP{
					{ID: "slow", WSURL: httpToWSBase(slowSrv.URL), PingURL: slowSrv.URL + "/ping", TLSPin: slowPin, Healthy: true},
					{ID: "fast", WSURL: httpToWSBase(fastSrv.URL), PingURL: fastSrv.URL + "/ping", TLSPin: fastPin, Healthy: true},
					{ID: "evil_ping", WSURL: httpToWSBase(fastSrv.URL), PingURL: strings.Replace(ssrfSrv.URL, "127.0.0.1", "evil.example", 1), TLSPin: fastPin, Healthy: true},
				},
			})
		case "/v1/hosts":
			_ = json.NewEncoder(w).Encode(relayproto.HostsResponse{})
		default:
			http.NotFound(w, r)
		}
	}))
	defer ctrlSrv.Close()
	ctrlPin := certFingerprintSHA256(ctrlSrv.Certificate().Raw)

	ctrlMode = "multipop"
	wsURL, effPin, err := ResolveRelayConnectURL(context.Background(), ctrlSrv.URL, ctrlPin, "h1", "tok")
	if err != nil {
		t.Fatalf("multi-POP ResolveRelayConnectURL failed: %v", err)
	}
	if !strings.HasPrefix(wsURL, httpToWSBase(fastSrv.URL)+"/v1/client/ws") || effPin != fastPin {
		t.Fatalf("expected fastest POP %s (%s), got %s (%s)", fastSrv.URL, fastPin, wsURL, effPin)
	}
	if ssrfHit {
		t.Fatal("non-loopback PingURL was contacted")
	}

	ctrlMode = "redirect"
	if _, err := DiscoverRelayHosts(context.Background(), ctrlSrv.URL, ctrlPin, "tok"); err == nil {
		t.Fatal("expected redirect rejection on DiscoverRelayHosts")
	}
	if _, _, err := ResolveRelayConnectURL(context.Background(), ctrlSrv.URL, ctrlPin, "h1", "tok"); err == nil {
		t.Fatal("expected redirect rejection on ResolveRelayConnectURL")
	}
	if ssrfHit {
		t.Fatal("redirect target was followed")
	}

	ctrlMode = "error500"
	if _, _, err := ResolveRelayConnectURL(context.Background(), ctrlSrv.URL, ctrlPin, "h1", "tok"); err == nil {
		t.Fatal("expected fail-closed error on HTTP 500 from /v1/relays")
	}

	ctrlMode = "bad_ws"
	if _, _, err := ResolveRelayConnectURL(context.Background(), ctrlSrv.URL, ctrlPin, "h1", "tok"); err == nil {
		t.Fatal("expected rejection of non-loopback ws:// POP URL")
	}

	ctrlMode = "notfound"
	fbURL, fbPin, err := ResolveRelayConnectURL(context.Background(), ctrlSrv.URL, ctrlPin, "h1", "tok")
	if err != nil || !strings.HasPrefix(fbURL, httpToWSBase(ctrlSrv.URL)+"/v1/client/ws") || fbPin != ctrlPin {
		t.Fatalf("expected clean 404 fallback to single endpoint, got url=%s pin=%s err=%v", fbURL, fbPin, err)
	}

	// Verify context cancellation unblocks a stalled SFTP roundTrip immediately.
	clientPEM, clientSigner, _ := generateTestEd25519(t)
	_, hostSigner, hostFP := generateTestEd25519(t)
	stallCfg := &ssh.ServerConfig{
		PublicKeyCallback: func(_ ssh.ConnMetadata, pub ssh.PublicKey) (*ssh.Permissions, error) {
			if bytes.Equal(pub.Marshal(), clientSigner.PublicKey().Marshal()) {
				return &ssh.Permissions{}, nil
			}
			return nil, errors.New("unauthorized")
		},
	}
	stallCfg.AddHostKey(hostSigner)
	stallLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer stallLn.Close()
	go func() {
		for {
			tc, aErr := stallLn.Accept()
			if aErr != nil {
				return
			}
			go func(nc net.Conn) {
				_, chans, reqs, hErr := ssh.NewServerConn(nc, stallCfg)
				if hErr != nil {
					_ = nc.Close()
					return
				}
				go ssh.DiscardRequests(reqs)
				for newCh := range chans {
					if newCh.ChannelType() != "session" {
						_ = newCh.Reject(ssh.Prohibited, "no")
						continue
					}
					ch, sReqs, _ := newCh.Accept()
					go func() {
						for req := range sReqs {
							if req.Type == "subsystem" && len(req.Payload) >= 4 && string(req.Payload[4:]) == "sftp" {
								_ = req.Reply(true, nil)
								// Complete SFTP version handshake then intentionally stall forever.
								var lbuf [4]byte
								_, _ = io.ReadFull(ch, lbuf[:])
								plen := binary.BigEndian.Uint32(lbuf[:])
								_, _ = io.ReadFull(ch, make([]byte, plen))
								ver := appendUint32(append(appendUint32(nil, 5), sshFXPVersion), 3)
								_, _ = ch.Write(ver)
								_, _ = io.Copy(io.Discard, ch)
								return
							}
							if req.WantReply {
								_ = req.Reply(false, nil)
							}
						}
					}()
				}
			}(tc)
		}
	}()

	sHost, sPortStr, _ := net.SplitHostPort(stallLn.Addr().String())
	sPort := 0
	for i := 0; i < len(sPortStr); i++ {
		sPort = sPort*10 + int(sPortStr[i]-'0')
	}
	stallClient, _, err := openSSHClient(context.Background(), HostProfile{
		Mode:            ModeDirect,
		Host:            sHost,
		Port:            sPort,
		User:            "dev",
		HostFingerprint: hostFP,
	}, clientPEM)
	if err != nil {
		t.Fatalf("openSSHClient to stall server: %v", err)
	}
	defer stallClient.Close()

	cCtx, cCancel := context.WithTimeout(context.Background(), 120*time.Millisecond)
	defer cCancel()
	start := time.Now()
	if _, _, err := SFTPUpload(cCtx, stallClient, "", PlatformPOSIX, "a.png", []byte("\x89PNG"), bytes.NewReader([]byte("x")), 1024); err == nil {
		t.Fatal("expected SFTPUpload timeout error on stalled server")
	}
	if time.Since(start) > 2*time.Second {
		t.Fatalf("SFTPUpload cancellation blocked too long (%v)", time.Since(start))
	}
}

func TestRemoteHubClientCloseRaceAndCanceledCtxCall(t *testing.T) {
	clientPEM, clientSigner, _ := generateTestEd25519(t)
	srv := startFakeSSHServer(t, clientSigner, makePrivateTempDir(t), false)

	prof := HostProfile{
		ID:              "host_race_test",
		Name:            "Race Box",
		Mode:            ModeDirect,
		Platform:        PlatformPOSIX,
		Host:            "127.0.0.1",
		Port:            parseHostPort(t, srv.addr),
		User:            "warmdev",
		HostFingerprint: srv.hostFP,
	}

	// 1. Pre-canceled Call context must fail without tearing down shared SSH connection.
	rc, err := DialProfile(context.Background(), prof, clientPEM, "", supervisor.HubDialOptions{
		ClientID:   "desktop0000000099",
		ClientKind: "desktop",
	})
	if err != nil {
		t.Fatalf("DialProfile: %v", err)
	}
	canceledCtx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := rc.Call(canceledCtx, "agents/list", nil); !errors.Is(err, context.Canceled) {
		_ = rc.Close()
		t.Fatalf("expected context.Canceled, got %v", err)
	}
	select {
	case <-rc.Done():
		t.Fatal("canceled Call context tore down healthy shared RemoteHubClient")
	default:
	}
	if _, err := rc.Call(context.Background(), "agents/list", nil); err != nil {
		_ = rc.Close()
		t.Fatalf("subsequent healthy Call failed after canceled Call: %v", err)
	}
	_ = rc.Close()

	// 2. Concurrent Call vs Close iterations must never trigger x/crypto/ssh sentEOF data race.
	for i := 0; i < 10; i++ {
		c, derr := DialProfile(context.Background(), prof, clientPEM, "", supervisor.HubDialOptions{
			ClientID:   "desktop0000000098",
			ClientKind: "desktop",
		})
		if derr != nil {
			t.Fatalf("DialProfile iter %d: %v", i, derr)
		}
		var wg sync.WaitGroup
		wg.Add(2)
		go func() {
			defer wg.Done()
			for j := 0; j < 20; j++ {
				if _, cerr := c.Call(context.Background(), "agents/list", nil); cerr != nil {
					return
				}
			}
		}()
		go func() {
			defer wg.Done()
			time.Sleep(time.Millisecond)
			_ = c.Close()
		}()
		wg.Wait()
	}
}

func TestRelayNetConnCloseDoesNotWaitForHandshakeOnBlackholedServer(t *testing.T) {
	accepted := make(chan struct{})
	hangClose := make(chan struct{})
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		close(accepted)
		<-hangClose
		_ = c.CloseNow()
	}))
	defer func() {
		close(hangClose)
		srv.Close()
	}()

	pin := certFingerprintSHA256(srv.Certificate().Raw)
	wsURL := httpToWSBase(srv.URL) + "/v1/client/ws?host_id=h1"
	conn, err := DialRelayNetConn(context.Background(), wsURL, pin, "tok")
	if err != nil {
		t.Fatalf("DialRelayNetConn: %v", err)
	}
	<-accepted

	start := time.Now()
	if err := conn.Close(); err != nil && !errors.Is(err, net.ErrClosed) {
		// CloseNow returns nil; tolerate net.ErrClosed only.
		t.Logf("Close returned %v", err)
	}
	if elapsed := time.Since(start); elapsed > 400*time.Millisecond {
		t.Fatalf("relayNetConn.Close stalled for %v on blackholed WS peer", elapsed)
	}
}

func parseHostPort(t *testing.T, addr string) int {
	t.Helper()
	_, p, err := net.SplitHostPort(addr)
	if err != nil {
		t.Fatalf("SplitHostPort(%q): %v", addr, err)
	}
	port := 0
	for i := 0; i < len(p); i++ {
		port = port*10 + int(p[i]-'0')
	}
	return port
}
