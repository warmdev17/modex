package engineipc

import (
	"encoding/json"

	"github.com/warmdev/modex/internal/bridge"
)

const (
	// MaxFrame matches the bridge-to-client response frame ceiling cleanly.
	MaxFrame = bridge.MaxResponseFrame
	// MaxRequestFrame matches the Gateway-to-Engine JSON command ceiling cleanly.
	MaxRequestFrame = 4 * 1024 * 1024
)

// Endpoint describes a running modex-host persistent --engine daemon published
// at stateDir/engine/engine.json.
type Endpoint struct {
	Address      string `json:"address"`
	Token        string `json:"token"`
	EngineID     string `json:"engine_id"`
	PID          int    `json:"pid"`
	Version      string `json:"version"`
	Workspace    string `json:"workspace"`
	Backend      string `json:"backend"`
	SpecHash     string `json:"spec_hash"`
	NativeSocket string `json:"native_socket,omitempty"`
	StartedAt    int64  `json:"started_at"`
}

// Hello authenticates a Gateway connection or control probe to the Engine IPC listener.
type Hello struct {
	Token       string `json:"token"`
	GatewayID   string `json:"gateway_id,omitempty"`
	GatewayPort int    `json:"gateway_port,omitempty"`
	AfterSeq    uint64 `json:"after_seq,omitempty"`
	Shutdown    bool   `json:"shutdown,omitempty"`
	Status      bool   `json:"status,omitempty"`
}

// Ready acknowledges a Gateway attachment or Status/Shutdown control probe.
type Ready struct {
	Ready           bool   `json:"ready,omitempty"`
	Stopping        bool   `json:"stopping,omitempty"`
	Error           string `json:"error,omitempty"`
	EngineID        string `json:"engine_id,omitempty"`
	PID             int    `json:"pid,omitempty"`
	Version         string `json:"version,omitempty"`
	NativeSocket    string `json:"native_socket,omitempty"`
	CurrentSeq      uint64 `json:"current_seq,omitempty"`
	ReplayCursor    uint64 `json:"replay_cursor,omitempty"`
	ReplayTruncated bool   `json:"replay_truncated,omitempty"`
	GatewayAttached bool   `json:"gateway_attached,omitempty"`
}

// Envelope wraps one emitted bridge/runtime line with a monotonic sequence number
// for lossless replay across Gateway swaps.
type Envelope struct {
	Seq   uint64          `json:"seq"`
	Frame json.RawMessage `json:"frame"`
}

// GatewayHandoff records the last Engine sequence and push deduplication state
// observed before a planned Gateway execve replacement.
type GatewayHandoff struct {
	EngineID  string          `json:"engine_id"`
	AfterSeq  uint64          `json:"after_seq"`
	CreatedAt int64           `json:"created_at"`
	PushState json.RawMessage `json:"push_state,omitempty"`
}
