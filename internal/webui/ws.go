package webui

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/warmdev/modex/internal/bridge"
)

const (
	wsReadLimit         = 32 * 1024 * 1024
	wsAuthTimeout       = 5 * time.Second
	wsOutboundQueueCap  = 256
	wsEphemeralHighWater = 192
	wsMaxConcurrentRPC  = 32
)

type wsClient struct {
	server    *Server
	conn      *websocket.Conn
	sendCh    chan []byte
	ctx       context.Context
	cancel    context.CancelFunc
	closeOnce sync.Once
	rpcSem    chan struct{}
}

func (c *wsClient) closeNow() {
	c.closeOnce.Do(func() {
		c.cancel()
		_ = c.conn.CloseNow()
	})
}

func (c *wsClient) enqueue(payload []byte, ephemeral bool) bool {
	if ephemeral {
		if len(c.sendCh) >= wsEphemeralHighWater {
			return true
		}
		select {
		case c.sendCh <- payload:
		default:
		}
		return true
	}
	select {
	case c.sendCh <- payload:
		return true
	default:
		// Slow client: saturated non-ephemeral queue; disconnect to protect Hub event fan-out.
		c.closeNow()
		return false
	}
}

func (s *Server) registerWSClientWithAuth(c *wsClient) {
	s.hubMu.RLock()
	info := s.infoSnapshotLocked()
	authOK := mustMarshalJSON(map[string]any{
		"type":           "auth_ok",
		"connected":      info["hub_connected"],
		"hub_error":      info["hub_error"],
		"ready":          info["ready"],
		"workspace":      info["workspace"],
		"hostname":       info["hostname"],
		"version":        info["version"],
		"host_id":              info["host_id"],
		"host_name":            info["host_name"],
		"host_transport":       info["host_transport"],
		"local_host_available": info["local_host_available"],
		"local_host_starting":  info["local_host_starting"],
		"local_host_error":     info["local_host_error"],
	})
	s.wsMu.Lock()
	c.sendCh <- authOK
	s.wsClients[c] = struct{}{}
	s.wsMu.Unlock()
	s.hubMu.RUnlock()
}

func (s *Server) unregisterWSClient(c *wsClient) {
	s.wsMu.Lock()
	delete(s.wsClients, c)
	s.wsMu.Unlock()
}

func (s *Server) broadcastWS(payload []byte, ephemeral bool) {
	s.wsMu.Lock()
	defer s.wsMu.Unlock()
	for c := range s.wsClients {
		c.enqueue(payload, ephemeral)
	}
}

func (s *Server) originPatternsForAccept() []string {
	patterns := make([]string, 0, len(s.allowedOrigins))
	for origin := range s.allowedOrigins {
		if u, err := url.Parse(origin); err == nil && u.Scheme != "" && u.Host != "" {
			if u.Scheme == "http" || u.Scheme == "https" {
				patterns = append(patterns, origin)
			} else {
				patterns = append(patterns, u.Scheme+"://"+u.Host)
			}
		}
	}
	return patterns
}

func (s *Server) handleWS(w http.ResponseWriter, r *http.Request) {
	if origin := strings.TrimSpace(r.Header.Get("Origin")); origin != "" {
		if _, ok := s.isOriginAllowed(origin); !ok {
			http.Error(w, "forbidden origin", http.StatusForbidden)
			return
		}
	}
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{
		OriginPatterns: s.originPatternsForAccept(),
	})
	if err != nil {
		return
	}
	conn.SetReadLimit(wsReadLimit)

	// Require authenticated first message within 5s.
	authCtx, cancelAuth := context.WithTimeout(s.ctx, wsAuthTimeout)
	typ, data, err := conn.Read(authCtx)
	cancelAuth()
	if err != nil || typ != websocket.MessageText {
		_ = conn.Close(websocket.StatusPolicyViolation, "authentication timeout")
		return
	}
	var authMsg struct {
		Type  string `json:"type"`
		Token string `json:"token"`
	}
	if json.Unmarshal(data, &authMsg) != nil || authMsg.Type != "auth" || !s.tokenMatches(strings.TrimSpace(authMsg.Token)) {
		_ = conn.Close(websocket.StatusPolicyViolation, "invalid authentication")
		return
	}

	ctx, cancel := context.WithCancel(s.ctx)
	client := &wsClient{
		server: s,
		conn:   conn,
		sendCh: make(chan []byte, wsOutboundQueueCap),
		ctx:    ctx,
		cancel: cancel,
		rpcSem: make(chan struct{}, wsMaxConcurrentRPC),
	}

	s.registerWSClientWithAuth(client)
	defer func() {
		s.unregisterWSClient(client)
		client.closeNow()
	}()

	var writerWG sync.WaitGroup
	writerWG.Add(1)
	go func() {
		defer writerWG.Done()
		writeFrame := func(payload []byte) error {
			wCtx, wCancel := context.WithTimeout(ctx, 10*time.Second)
			defer wCancel()
			return conn.Write(wCtx, websocket.MessageText, payload)
		}
		for {
			select {
			case <-ctx.Done():
				return
			case msg := <-client.sendCh:
				if err := writeFrame(msg); err != nil {
					client.closeNow()
					return
				}
			}
		}
	}()

	var rpcWG sync.WaitGroup
	for {
		msgType, raw, readErr := conn.Read(ctx)
		if readErr != nil {
			break
		}
		if msgType != websocket.MessageText {
			continue
		}
		var req struct {
			Type   string          `json:"type"`
			ID     int             `json:"id"`
			Method string          `json:"method"`
			Params json.RawMessage `json:"params"`
		}
		if json.Unmarshal(raw, &req) != nil {
			continue
		}
		switch req.Type {
		case "ping":
			client.enqueue(mustMarshalJSON(map[string]string{"type": "pong"}), false)
		case "rpc":
			if req.ID < 1 {
				client.enqueue(mustMarshalJSON(map[string]any{
					"type":  "rpc_err",
					"id":    req.ID,
					"error": "rpc id must be positive",
				}), false)
				continue
			}
			method := strings.TrimSpace(req.Method)
			if err := validateWebUIRPCMethod(method, req.ID); err != nil {
				client.enqueue(mustMarshalJSON(map[string]any{
					"type":  "rpc_err",
					"id":    req.ID,
					"error": err.Error(),
				}), false)
				continue
			}
			select {
			case client.rpcSem <- struct{}{}:
				rpcWG.Add(1)
				go func(id int, m string, params json.RawMessage) {
					defer rpcWG.Done()
					defer func() { <-client.rpcSem }()
					client.handleRPC(id, m, params)
				}(req.ID, method, append(json.RawMessage(nil), req.Params...))
			default:
				client.enqueue(mustMarshalJSON(map[string]any{
					"type":  "rpc_err",
					"id":    req.ID,
					"error": "too many concurrent RPC requests",
				}), false)
			}
		}
	}

	client.cancel()
	rpcWG.Wait()
	_ = conn.Close(websocket.StatusNormalClosure, "closed")
	writerWG.Wait()
}

func validateWebUIRPCMethod(method string, id int) error {
	switch method {
	case "supervisor/drain", "client/attached":
		return errors.New("internal supervisor method is not permitted over web UI")
	}
	frame, _ := json.Marshal(bridge.Command{ID: id, Method: method})
	_, err := bridge.DecodeCommand(frame)
	return err
}

func (c *wsClient) handleRPC(id int, method string, params json.RawMessage) {
	hc, hubErr := c.server.currentHub()
	if hc == nil {
		msg := "modex-host is disconnected"
		if hubErr != "" {
			msg = hubErr
		}
		c.enqueue(mustMarshalJSON(map[string]any{
			"type":  "rpc_err",
			"id":    id,
			"error": msg,
		}), false)
		return
	}
	var decodedParams any
	if len(params) > 0 && string(params) != "null" {
		if err := json.Unmarshal(params, &decodedParams); err != nil {
			c.enqueue(mustMarshalJSON(map[string]any{
				"type":  "rpc_err",
				"id":    id,
				"error": "invalid rpc params JSON",
			}), false)
			return
		}
	}
	res, err := hc.Call(c.ctx, method, decodedParams)
	if err != nil {
		c.enqueue(mustMarshalJSON(map[string]any{
			"type":  "rpc_err",
			"id":    id,
			"error": err.Error(),
		}), false)
		return
	}
	c.enqueue(mustMarshalJSON(map[string]any{
		"type":   "rpc_res",
		"id":     id,
		"result": rawOrNull(res),
	}), false)
}
