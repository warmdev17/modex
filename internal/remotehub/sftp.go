package remotehub

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"path"
	"strings"
	"sync"
	"sync/atomic"

	"golang.org/x/crypto/ssh"
)

const (
	sftpProtoVersion = 3

	sshFXPInit     byte = 1
	sshFXPVersion  byte = 2
	sshFXPOpen     byte = 3
	sshFXPClose    byte = 4
	sshFXPRead     byte = 5
	sshFXPWrite    byte = 6
	sshFXPRemove   byte = 13
	sshFXPMkdir    byte = 14
	sshFXPStat     byte = 17
	sshFXPRealpath byte = 16
	sshFXPStatus   byte = 101
	sshFXPHandle   byte = 102
	sshFXPData     byte = 103
	sshFXPName     byte = 104
	sshFXPAttrs    byte = 105

	sshFXOK            uint32 = 0
	sshFXEOF           uint32 = 1
	sshFXFileAlreadyEx uint32 = 11

	sshFXFRead  uint32 = 0x00000001
	sshFXFWrite uint32 = 0x00000002
	sshFXFCreat uint32 = 0x00000008
	sshFXFExcl  uint32 = 0x00000020

	sshAttrPermissions uint32 = 0x00000004
	sshAttrSize        uint32 = 0x00000001
	sshAttrUIDGID      uint32 = 0x00000002
	sshAttrACModTime   uint32 = 0x00000008
	sshAttrExtended    uint32 = 0x80000000

	sftpChunkBytes    = 32 * 1024
	sftpMaxPacketSize = 256 * 1024
)

type sftpClient struct {
	mu        sync.Mutex
	sess      *ssh.Session
	in        io.Reader
	out       io.WriteCloser
	nextID    uint32
	closeOnce sync.Once
	closed    atomic.Bool
}

func openSFTP(ctx context.Context, client *ssh.Client) (*sftpClient, error) {
	if client == nil {
		return nil, errors.New("SSH client is disconnected")
	}
	type dialRes struct {
		c   *sftpClient
		err error
	}
	ch := make(chan dialRes)
	sendResult := func(r dialRes) {
		select {
		case ch <- r:
		case <-ctx.Done():
			if r.c != nil {
				r.c.close()
			}
		}
	}
	go func() {
		sess, err := client.NewSession()
		if err != nil {
			sendResult(dialRes{err: err})
			return
		}
		in, err := sess.StdoutPipe()
		if err != nil {
			_ = sess.Close()
			sendResult(dialRes{err: err})
			return
		}
		out, err := sess.StdinPipe()
		if err != nil {
			_ = sess.Close()
			sendResult(dialRes{err: err})
			return
		}
		if err := sess.RequestSubsystem("sftp"); err != nil {
			_ = sess.Close()
			sendResult(dialRes{err: fmt.Errorf("request sftp subsystem: %w", err)})
			return
		}
		c := &sftpClient{sess: sess, in: in, out: out, nextID: 1}
		stopInitCancel := context.AfterFunc(ctx, c.close)
		err = c.handshake()
		stopInitCancel()
		if err != nil {
			c.close()
			sendResult(dialRes{err: err})
			return
		}
		sendResult(dialRes{c: c})
	}()

	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case res := <-ch:
		return res.c, res.err
	}
}

func (c *sftpClient) close() {
	c.closeOnce.Do(func() {
		c.closed.Store(true)
		if c.sess != nil {
			_ = c.sess.Close()
		}
	})
}

func appendUint32(b []byte, v uint32) []byte {
	var tmp [4]byte
	binary.BigEndian.PutUint32(tmp[:], v)
	return append(b, tmp[:]...)
}

func appendUint64(b []byte, v uint64) []byte {
	var tmp [8]byte
	binary.BigEndian.PutUint64(tmp[:], v)
	return append(b, tmp[:]...)
}

func appendString(b []byte, s string) []byte {
	b = appendUint32(b, uint32(len(s)))
	return append(b, s...)
}

func readString(buf []byte) (string, []byte, error) {
	if len(buf) < 4 {
		return "", nil, errors.New("truncated sftp string length")
	}
	n := binary.BigEndian.Uint32(buf[:4])
	buf = buf[4:]
	if uint32(len(buf)) < n {
		return "", nil, errors.New("truncated sftp string payload")
	}
	return string(buf[:n]), buf[n:], nil
}

func (c *sftpClient) writePacket(typ byte, payload []byte) error {
	pktLen := uint32(1 + len(payload))
	buf := make([]byte, 0, 4+pktLen)
	buf = appendUint32(buf, pktLen)
	buf = append(buf, typ)
	buf = append(buf, payload...)
	_, err := c.out.Write(buf)
	return err
}

func (c *sftpClient) readPacket() (byte, []byte, error) {
	var lenBuf [4]byte
	if _, err := io.ReadFull(c.in, lenBuf[:]); err != nil {
		return 0, nil, err
	}
	n := binary.BigEndian.Uint32(lenBuf[:])
	if n < 1 || n > sftpMaxPacketSize {
		return 0, nil, fmt.Errorf("invalid sftp packet length %d", n)
	}
	body := make([]byte, n)
	if _, err := io.ReadFull(c.in, body); err != nil {
		return 0, nil, err
	}
	return body[0], body[1:], nil
}

func (c *sftpClient) handshake() error {
	payload := appendUint32(nil, sftpProtoVersion)
	if err := c.writePacket(sshFXPInit, payload); err != nil {
		return err
	}
	typ, body, err := c.readPacket()
	if err != nil {
		return err
	}
	if typ != sshFXPVersion || len(body) < 4 {
		return errors.New("unexpected sftp version reply")
	}
	return nil
}

func (c *sftpClient) roundTrip(typ byte, body []byte) (byte, []byte, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed.Load() {
		return 0, nil, errors.New("sftp session closed")
	}
	id := c.nextID
	c.nextID++
	req := make([]byte, 0, 4+len(body))
	req = appendUint32(req, id)
	req = append(req, body...)
	if err := c.writePacket(typ, req); err != nil {
		return 0, nil, err
	}
	for {
		rTyp, rBody, err := c.readPacket()
		if err != nil {
			return 0, nil, err
		}
		if len(rBody) < 4 {
			return 0, nil, errors.New("short sftp reply")
		}
		rID := binary.BigEndian.Uint32(rBody[:4])
		if rID != id {
			continue
		}
		return rTyp, rBody[4:], nil
	}
}

func parseStatusError(body []byte) (uint32, string) {
	if len(body) < 4 {
		return ^uint32(0), "sftp failure"
	}
	code := binary.BigEndian.Uint32(body[:4])
	rest := body[4:]
	msg, _, err := readString(rest)
	if err != nil || strings.TrimSpace(msg) == "" {
		msg = fmt.Sprintf("sftp status %d", code)
	}
	return code, msg
}

func (c *sftpClient) realpath(p string) (string, error) {
	rTyp, body, err := c.roundTrip(sshFXPRealpath, appendString(nil, p))
	if err != nil {
		return "", err
	}
	if rTyp == sshFXPStatus {
		_, msg := parseStatusError(body)
		return "", errors.New(msg)
	}
	if rTyp != sshFXPName || len(body) < 4 {
		return "", errors.New("unexpected sftp realpath reply")
	}
	cnt := binary.BigEndian.Uint32(body[:4])
	if cnt == 0 {
		return "", errors.New("empty sftp realpath reply")
	}
	resolved, _, err := readString(body[4:])
	return resolved, err
}

type sftpFileAttrs struct {
	hasSize bool
	size    int64
	hasPerm bool
	perm    uint32
}

func parseSFTPAttrs(buf []byte) (sftpFileAttrs, error) {
	if len(buf) < 4 {
		return sftpFileAttrs{}, errors.New("truncated sftp attrs")
	}
	flags := binary.BigEndian.Uint32(buf[:4])
	rest := buf[4:]
	var attrs sftpFileAttrs
	if flags&sshAttrSize != 0 {
		if len(rest) < 8 {
			return sftpFileAttrs{}, errors.New("truncated sftp attrs size")
		}
		attrs.hasSize = true
		attrs.size = int64(binary.BigEndian.Uint64(rest[:8]))
		rest = rest[8:]
	}
	if flags&sshAttrUIDGID != 0 {
		if len(rest) < 8 {
			return sftpFileAttrs{}, errors.New("truncated sftp attrs uid/gid")
		}
		rest = rest[8:]
	}
	if flags&sshAttrPermissions != 0 {
		if len(rest) < 4 {
			return sftpFileAttrs{}, errors.New("truncated sftp attrs perms")
		}
		attrs.hasPerm = true
		attrs.perm = binary.BigEndian.Uint32(rest[:4])
	}
	return attrs, nil
}

func (c *sftpClient) statFile(p string) (sftpFileAttrs, error) {
	rTyp, body, err := c.roundTrip(sshFXPStat, appendString(nil, p))
	if err != nil {
		return sftpFileAttrs{}, err
	}
	if rTyp == sshFXPStatus {
		_, msg := parseStatusError(body)
		return sftpFileAttrs{}, errors.New(msg)
	}
	if rTyp != sshFXPAttrs {
		return sftpFileAttrs{}, errors.New("unexpected sftp stat reply")
	}
	return parseSFTPAttrs(body)
}

func (c *sftpClient) exists(p string) bool {
	rTyp, body, err := c.roundTrip(sshFXPStat, appendString(nil, p))
	if err != nil {
		return false
	}
	if rTyp == sshFXPAttrs {
		return true
	}
	if rTyp == sshFXPStatus {
		code, _ := parseStatusError(body)
		return code == sshFXOK
	}
	return false
}

func (c *sftpClient) mkdirAll(dir string) error {
	clean := path.Clean(strings.ReplaceAll(dir, `\`, `/`))
	if clean == "" || clean == "." || clean == "/" {
		return nil
	}
	if c.exists(clean) {
		return nil
	}
	parts := strings.Split(clean, "/")
	cur := ""
	start := 0
	if strings.HasPrefix(clean, "/") {
		cur = "/"
		start = 1
	}
	for i := start; i < len(parts); i++ {
		seg := parts[i]
		if seg == "" {
			continue
		}
		if cur == "" {
			cur = seg
		} else if cur == "/" {
			cur = "/" + seg
		} else {
			cur = cur + "/" + seg
		}
		// Skip bare Windows drive roots such as `/C:` or `C:`.
		trimmedDrive := strings.TrimPrefix(cur, "/")
		if len(trimmedDrive) == 2 && trimmedDrive[1] == ':' {
			continue
		}
		if c.exists(cur) {
			continue
		}
		var payload []byte
		payload = appendString(payload, cur)
		payload = appendUint32(payload, 0) // default attrs
		rTyp, body, err := c.roundTrip(sshFXPMkdir, payload)
		if err != nil {
			return err
		}
		if rTyp == sshFXPStatus {
			code, msg := parseStatusError(body)
			if code != sshFXOK && code != sshFXFileAlreadyEx && !c.exists(cur) {
				return fmt.Errorf("sftp mkdir %s: %s", cur, msg)
			}
		}
	}
	return nil
}

func (c *sftpClient) open(p string, pflags uint32, mode uint32) (string, error) {
	var payload []byte
	payload = appendString(payload, p)
	payload = appendUint32(payload, pflags)
	if mode != 0 {
		payload = appendUint32(payload, sshAttrPermissions)
		payload = appendUint32(payload, mode)
	} else {
		payload = appendUint32(payload, 0)
	}
	rTyp, body, err := c.roundTrip(sshFXPOpen, payload)
	if err != nil {
		return "", err
	}
	if rTyp == sshFXPStatus {
		_, msg := parseStatusError(body)
		return "", errors.New(msg)
	}
	if rTyp != sshFXPHandle {
		return "", errors.New("unexpected sftp open reply")
	}
	handle, _, err := readString(body)
	return handle, err
}

func (c *sftpClient) closeHandle(handle string) {
	_, _, _ = c.roundTrip(sshFXPClose, appendString(nil, handle))
}

func (c *sftpClient) remove(p string) {
	_, _, _ = c.roundTrip(sshFXPRemove, appendString(nil, p))
}

func (c *sftpClient) writeChunk(handle string, offset uint64, data []byte) error {
	var payload []byte
	payload = appendString(payload, handle)
	payload = appendUint64(payload, offset)
	payload = appendUint32(payload, uint32(len(data)))
	payload = append(payload, data...)
	rTyp, body, err := c.roundTrip(sshFXPWrite, payload)
	if err != nil {
		return err
	}
	if rTyp == sshFXPStatus {
		code, msg := parseStatusError(body)
		if code != sshFXOK {
			return errors.New(msg)
		}
	}
	return nil
}

func (c *sftpClient) readChunk(handle string, offset uint64, size uint32) ([]byte, bool, error) {
	var payload []byte
	payload = appendString(payload, handle)
	payload = appendUint64(payload, offset)
	payload = appendUint32(payload, size)
	rTyp, body, err := c.roundTrip(sshFXPRead, payload)
	if err != nil {
		return nil, false, err
	}
	if rTyp == sshFXPStatus {
		code, msg := parseStatusError(body)
		if code == sshFXEOF {
			return nil, true, nil
		}
		return nil, false, errors.New(msg)
	}
	if rTyp != sshFXPData || len(body) < 4 {
		return nil, false, errors.New("unexpected sftp read reply")
	}
	n := binary.BigEndian.Uint32(body[:4])
	if uint32(len(body)-4) < n {
		return nil, false, errors.New("truncated sftp data chunk")
	}
	return body[4 : 4+n], n == 0, nil
}

func toSFTPPath(raw, platform string) string {
	slash := strings.ReplaceAll(strings.TrimSpace(raw), `\`, `/`)
	if platform == PlatformWindows && isWindowsDrivePath(slash) && !strings.HasPrefix(slash, "/") {
		return "/" + slash
	}
	return slash
}

func fromSFTPPath(sftpPath, platform string) string {
	if platform == PlatformWindows && len(sftpPath) > 3 && sftpPath[0] == '/' && sftpPath[2] == ':' {
		return sftpPath[1:]
	}
	return sftpPath
}

func (c *sftpClient) resolveRemoteStateDir(configuredStateDir, platform string) (string, error) {
	trimmed := strings.TrimSpace(configuredStateDir)
	if trimmed != "" {
		sftpTarget := toSFTPPath(trimmed, platform)
		if resolved, err := c.realpath(sftpTarget); err == nil && resolved != "" {
			return resolved, nil
		}
		return path.Clean(sftpTarget), nil
	}
	home, err := c.realpath(".")
	if err != nil || strings.TrimSpace(home) == "" {
		return "", errors.New("could not resolve remote home directory over SFTP")
	}
	home = strings.TrimRight(home, "/")
	if home == "" {
		return "/.local/state/modex-phone", nil
	}
	return home + "/.local/state/modex-phone", nil
}

// SFTPUpload streams an uploaded attachment directly into `<remoteStateDir>/attachments/`
// on the remote host without storing intermediate files locally.
func SFTPUpload(
	ctx context.Context,
	client *ssh.Client,
	remoteStateDir string,
	platform string,
	safeName string,
	head []byte,
	rest io.Reader,
	maxBytes int64,
) (remotePath string, written int64, err error) {
	sc, err := openSFTP(ctx, client)
	if err != nil {
		return "", 0, err
	}
	stopCancel := context.AfterFunc(ctx, sc.close)
	defer stopCancel()
	defer sc.close()

	baseState, err := sc.resolveRemoteStateDir(remoteStateDir, platform)
	if err != nil {
		if ctx.Err() != nil {
			return "", 0, ctx.Err()
		}
		return "", 0, err
	}
	attDir := strings.TrimRight(baseState, "/") + "/attachments"
	if err := sc.mkdirAll(attDir); err != nil {
		if ctx.Err() != nil {
			return "", 0, ctx.Err()
		}
		return "", 0, err
	}

	var tok [8]byte
	if _, err := rand.Read(tok[:]); err != nil {
		return "", 0, err
	}
	sftpDst := attDir + "/att-" + hex.EncodeToString(tok[:]) + "-" + safeName
	handle, err := sc.open(sftpDst, sshFXFWrite|sshFXFCreat|sshFXFExcl, 0600)
	if err != nil {
		if ctx.Err() != nil {
			return "", 0, ctx.Err()
		}
		return "", 0, fmt.Errorf("create remote attachment: %w", err)
	}

	ok := false
	defer func() {
		sc.closeHandle(handle)
		if !ok {
			sc.remove(sftpDst)
		}
	}()

	src := io.LimitReader(io.MultiReader(bytes.NewReader(head), rest), maxBytes+1)
	buf := make([]byte, sftpChunkBytes)
	var offset uint64
	for {
		if ctx.Err() != nil {
			return "", offsetInt64(offset), ctx.Err()
		}
		n, rErr := src.Read(buf)
		if n > 0 {
			if offsetInt64(offset)+int64(n) > maxBytes {
				return "", offsetInt64(offset) + int64(n), errors.New("attachment exceeds size limit")
			}
			if err := sc.writeChunk(handle, offset, buf[:n]); err != nil {
				if ctx.Err() != nil {
					return "", offsetInt64(offset), ctx.Err()
				}
				return "", offsetInt64(offset), err
			}
			offset += uint64(n)
		}
		if rErr == io.EOF {
			break
		}
		if rErr != nil {
			return "", offsetInt64(offset), rErr
		}
	}
	ok = true
	return fromSFTPPath(sftpDst, platform), offsetInt64(offset), nil
}

func offsetInt64(u uint64) int64 {
	return int64(u)
}

func isSFTPRootPath(p string) bool {
	c := path.Clean(strings.ReplaceAll(strings.TrimSpace(p), `\`, `/`))
	trimmed := strings.TrimPrefix(c, "/")
	return c == "" || c == "." || c == "/" ||
		(len(trimmed) == 2 && trimmed[1] == ':') ||
		(len(trimmed) == 3 && trimmed[1] == ':' && trimmed[2] == '/')
}

func pathWithinRoot(candidate, root, platform string) bool {
	c := path.Clean(strings.ReplaceAll(candidate, `\`, `/`))
	r := strings.TrimRight(path.Clean(strings.ReplaceAll(root, `\`, `/`)), "/")
	if c == r || c == "" || r == "" || isSFTPRootPath(r) {
		return false
	}
	if platform == PlatformWindows {
		return strings.HasPrefix(strings.ToLower(c), strings.ToLower(r)+"/")
	}
	return strings.HasPrefix(c, r+"/")
}

// SFTPReadFile reads a bounded attachment preview inside `<remoteStateDir>/{attachments,ui-attachments,clipboard-attachments}`.
func SFTPReadFile(
	ctx context.Context,
	client *ssh.Client,
	remoteStateDir string,
	platform string,
	reqPath string,
	maxBytes int64,
) ([]byte, error) {
	if strings.ContainsAny(reqPath, "\r\n\x00") {
		return nil, ErrForbiddenPath
	}
	sc, err := openSFTP(ctx, client)
	if err != nil {
		return nil, err
	}
	stopCancel := context.AfterFunc(ctx, sc.close)
	defer stopCancel()
	defer sc.close()

	baseState, err := sc.resolveRemoteStateDir(remoteStateDir, platform)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, err
	}
	sftpReq := toSFTPPath(reqPath, platform)
	resolvedReq, err := sc.realpath(sftpReq)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, fmt.Errorf("attachment not found: %w", err)
	}
	allowed := []string{
		strings.TrimRight(baseState, "/") + "/attachments",
		strings.TrimRight(baseState, "/") + "/ui-attachments",
		strings.TrimRight(baseState, "/") + "/clipboard-attachments",
	}
	permitted := false
	for _, dir := range allowed {
		rootResolved := dir
		if realDir, rErr := sc.realpath(dir); rErr == nil && realDir != "" {
			rootResolved = realDir
		}
		if pathWithinRoot(resolvedReq, rootResolved, platform) {
			permitted = true
			break
		}
	}
	if !permitted {
		return nil, ErrForbiddenPath
	}

	handle, err := sc.open(resolvedReq, sshFXFRead, 0)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, fmt.Errorf("open remote attachment: %w", err)
	}
	defer sc.closeHandle(handle)

	var out bytes.Buffer
	var offset uint64
	for {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		chunk, eof, err := sc.readChunk(handle, offset, sftpChunkBytes)
		if err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			return nil, err
		}
		if len(chunk) > 0 {
			if int64(out.Len()+len(chunk)) > maxBytes {
				return nil, errors.New("attachment exceeds preview limit")
			}
			_, _ = out.Write(chunk)
			offset += uint64(len(chunk))
		}
		if eof {
			break
		}
	}
	return out.Bytes(), nil
}

// SFTPReadWorkspaceFile reads a bounded regular file strictly contained inside both
// allowedRoot (the server-allowlisted project/thread root) and workspaceRoot.
// When allowTruncate is true, files larger than maxBytes return the first maxBytes bytes with
// truncated=true and the full file size. When false, oversized files return an error.
func SFTPReadWorkspaceFile(
	ctx context.Context,
	client *ssh.Client,
	allowedRoot string,
	workspaceRoot string,
	platform string,
	reqPath string,
	maxBytes int64,
	allowTruncate bool,
) ([]byte, string, int64, bool, error) {
	if maxBytes <= 0 {
		return nil, "", 0, false, errors.New("invalid maxBytes limit")
	}
	if strings.TrimSpace(allowedRoot) == "" || strings.TrimSpace(workspaceRoot) == "" || strings.TrimSpace(reqPath) == "" ||
		strings.ContainsAny(allowedRoot, "\r\n\x00") ||
		strings.ContainsAny(workspaceRoot, "\r\n\x00") ||
		strings.ContainsAny(reqPath, "\r\n\x00") {
		return nil, "", 0, false, ErrForbiddenPath
	}
	sc, err := openSFTP(ctx, client)
	if err != nil {
		return nil, "", 0, false, err
	}
	stopCancel := context.AfterFunc(ctx, sc.close)
	defer stopCancel()
	defer sc.close()

	allowedResolved, err := sc.realpath(toSFTPPath(allowedRoot, platform))
	if err != nil || allowedResolved == "" || isSFTPRootPath(allowedResolved) {
		if ctx.Err() != nil {
			return nil, "", 0, false, ctx.Err()
		}
		if err != nil {
			return nil, "", 0, false, fmt.Errorf("workspace not found: %w", err)
		}
		return nil, "", 0, false, ErrForbiddenPath
	}

	rootResolved := allowedResolved
	wsClean := strings.TrimRight(path.Clean(strings.ReplaceAll(workspaceRoot, `\`, `/`)), "/")
	allowedClean := strings.TrimRight(path.Clean(strings.ReplaceAll(allowedRoot, `\`, `/`)), "/")
	sameWS := wsClean == allowedClean || (platform == PlatformWindows && strings.EqualFold(wsClean, allowedClean))
	if !sameWS {
		wsReal, wsErr := sc.realpath(toSFTPPath(workspaceRoot, platform))
		if wsErr != nil || wsReal == "" {
			if ctx.Err() != nil {
				return nil, "", 0, false, ctx.Err()
			}
			return nil, "", 0, false, fmt.Errorf("workspace not found: %w", wsErr)
		}
		if !pathWithinRoot(wsReal, allowedResolved, platform) {
			return nil, "", 0, false, ErrForbiddenPath
		}
		rootResolved = wsReal
	}

	targetInput := strings.ReplaceAll(strings.TrimSpace(reqPath), `\`, `/`)
	var targetSFTP string
	isAbs := strings.HasPrefix(targetInput, "/") ||
		(platform == PlatformWindows && len(targetInput) >= 3 && targetInput[1] == ':' && targetInput[2] == '/')
	if isAbs {
		targetSFTP = toSFTPPath(reqPath, platform)
	} else {
		targetSFTP = path.Clean(strings.TrimRight(rootResolved, "/") + "/" + targetInput)
	}
	resolvedTarget, err := sc.realpath(targetSFTP)
	if err != nil {
		if ctx.Err() != nil {
			return nil, "", 0, false, ctx.Err()
		}
		return nil, "", 0, false, fmt.Errorf("file not found: %w", err)
	}
	if !pathWithinRoot(resolvedTarget, rootResolved, platform) || !pathWithinRoot(resolvedTarget, allowedResolved, platform) {
		return nil, "", 0, false, ErrForbiddenPath
	}

	attrs, err := sc.statFile(resolvedTarget)
	if err != nil {
		if ctx.Err() != nil {
			return nil, "", 0, false, ctx.Err()
		}
		return nil, "", 0, false, fmt.Errorf("stat file: %w", err)
	}
	// Require explicit regular-file mode bits when present, and reject non-regular entries.
	if attrs.hasPerm {
		fileType := attrs.perm & 0o170000
		if fileType != 0o100000 {
			return nil, "", 0, false, errors.New("not a regular file")
		}
	}
	if !allowTruncate && attrs.hasSize && attrs.size > maxBytes {
		return nil, "", attrs.size, false, errors.New("file exceeds preview limit")
	}

	handle, err := sc.open(resolvedTarget, sshFXFRead, 0)
	if err != nil {
		if ctx.Err() != nil {
			return nil, "", 0, false, ctx.Err()
		}
		return nil, "", 0, false, fmt.Errorf("open workspace file: %w", err)
	}
	defer sc.closeHandle(handle)

	var out bytes.Buffer
	var offset uint64
	truncated := false
	for {
		if ctx.Err() != nil {
			return nil, "", 0, false, ctx.Err()
		}
		remaining := maxBytes + 1 - int64(out.Len())
		reqLen := uint32(sftpChunkBytes)
		if remaining < int64(reqLen) {
			reqLen = uint32(remaining)
		}
		if reqLen == 0 {
			truncated = true
			break
		}
		chunk, eof, err := sc.readChunk(handle, offset, reqLen)
		if err != nil {
			if ctx.Err() != nil {
				return nil, "", 0, false, ctx.Err()
			}
			return nil, "", 0, false, err
		}
		if len(chunk) > 0 {
			if int64(out.Len()+len(chunk)) > maxBytes {
				if !allowTruncate {
					return nil, "", attrs.size, false, errors.New("file exceeds preview limit")
				}
				keep := int(maxBytes) - out.Len()
				if keep > 0 {
					_, _ = out.Write(chunk[:keep])
				}
				truncated = true
				break
			}
			_, _ = out.Write(chunk)
			offset += uint64(len(chunk))
		}
		if eof {
			break
		}
	}
	fileSize := int64(out.Len())
	if attrs.hasSize && attrs.size >= fileSize {
		fileSize = attrs.size
	}
	return out.Bytes(), fromSFTPPath(resolvedTarget, platform), fileSize, truncated, nil
}
