package relayproto

import (
	"crypto/sha256"
	"crypto/subtle"
	"crypto/x509"
	"encoding/base64"
	"errors"
	"regexp"
	"sort"
	"strings"
)

type PlanTier string

const (
	PlanBasic PlanTier = "basic"
	PlanPlus  PlanTier = "plus"
)

// NormalizePlanTier maps retired "pro" accounts onto Plus so legacy Zero-Trust
// state files upgrade seamlessly without losing multi-host entitlements.
func NormalizePlanTier(tier PlanTier) PlanTier {
	switch strings.ToLower(strings.TrimSpace(string(tier))) {
	case string(PlanPlus), "pro":
		return PlanPlus
	default:
		return PlanBasic
	}
}

type HostKind string

const (
	HostKindRelay HostKind = "relay_host"
)

type TokenScope string

const (
	ScopeClient TokenScope = "client"
	ScopeHost   TokenScope = "host"
	ScopeEdge   TokenScope = "edge"
)

// RelayPOP describes an Edge Relay Point-of-Presence.
type RelayPOP struct {
	ID      string `json:"id"`
	Region  string `json:"region"`
	WSURL   string `json:"ws_url"`
	PingURL string `json:"ping_url"`
	TLSPin  string `json:"tls_pin,omitempty"`
	Healthy bool   `json:"healthy"`
}

type RelaysResponse struct {
	Relays     []RelayPOP `json:"relays"`
	TTLSeconds int        `json:"ttl_seconds"`
}

type HostSummary struct {
	HostID       string         `json:"host_id"`
	Name         string         `json:"name"`
	Kind         HostKind       `json:"kind"`
	HomePOP      string         `json:"home_pop,omitempty"`
	POPRTTs      map[string]int `json:"pop_rtts_ms,omitempty"`
	Online       bool           `json:"online"`
	Capabilities []string       `json:"capabilities,omitempty"`
	SSHUser      string         `json:"ssh_user,omitempty"`
	SSHHostPin   string         `json:"ssh_host_pin,omitempty"`
	StateDir     string         `json:"state_dir,omitempty"`
	LastSeen     string         `json:"last_seen,omitempty"`
}

type HostsResponse struct {
	Hosts []HostSummary `json:"hosts"`
}

type HostUpdate struct {
	Name         string         `json:"name,omitempty"`
	Kind         HostKind       `json:"kind,omitempty"`
	POPRTTs      map[string]int `json:"pop_rtts_ms,omitempty"`
	Capabilities []string       `json:"capabilities,omitempty"`
	SSHUser      string         `json:"ssh_user,omitempty"`
	SSHHostPin   string         `json:"ssh_host_pin,omitempty"`
	StateDir     string         `json:"state_dir,omitempty"`
}

type SubscriptionInfo struct {
	Tier                    PlanTier `json:"tier"`
	Status                  string   `json:"status"`
	MaxConcurrentAgents     int      `json:"max_concurrent_agents"`
	MultiAgentOrchestration bool     `json:"multi_agent_orchestration"`
	ManagedCloudHosts       bool     `json:"managed_cloud_hosts"`
}

func PlanEntitlements(tier PlanTier) SubscriptionInfo {
	switch NormalizePlanTier(tier) {
	case PlanPlus:
		return SubscriptionInfo{
			Tier:                    PlanPlus,
			Status:                  "active",
			MaxConcurrentAgents:     5,
			MultiAgentOrchestration: true,
			ManagedCloudHosts:       false,
		}
	default:
		return SubscriptionInfo{
			Tier:                    PlanBasic,
			Status:                  "active",
			MaxConcurrentAgents:     1,
			MultiAgentOrchestration: true,
			ManagedCloudHosts:       false,
		}
	}
}

type AccountProfile struct {
	OwnerID      string           `json:"owner_id"`
	Email        string           `json:"email"`
	DisplayName  string           `json:"display_name"`
	Plan         PlanTier         `json:"plan"`
	Subscription SubscriptionInfo `json:"subscription"`
	HostsCount   int              `json:"hosts_count"`
	SSHKeysCount int              `json:"ssh_keys_count"`
	CreatedAt    string           `json:"created_at,omitempty"`
}

type SSHKeySummary struct {
	ID          string `json:"id"`
	Label       string `json:"label"`
	PublicKey   string `json:"public_key"`
	Fingerprint string `json:"fingerprint"`
	CreatedAt   string `json:"created_at,omitempty"`
}

type AuthorizedKeysPayload struct {
	Keys []SSHKeySummary `json:"keys"`
}

type AuthProvidersResponse struct {
	Password         bool `json:"password"`
	Google           bool `json:"google"`
	GitHub           bool `json:"github"`
	RegistrationOpen bool `json:"registration_open"`
}

type DeviceStartRequest struct {
	HostName   string `json:"host_name"`
	SSHUser    string `json:"ssh_user"`
	SSHHostPin string `json:"ssh_host_pin"`
	StateDir   string `json:"state_dir,omitempty"`
}

type DeviceStartResponse struct {
	DeviceCode      string `json:"device_code"`
	UserCode        string `json:"user_code"`
	VerificationURL string `json:"verification_url"`
	ExpiresIn       int    `json:"expires_in"`
	Interval        int    `json:"interval"`
}

type DevicePollResponse struct {
	Status    string          `json:"status"` // "pending" | "approved" | "denied" | "expired"
	HostID    string          `json:"host_id,omitempty"`
	HostToken string          `json:"host_token,omitempty"`
	HostName  string          `json:"host_name,omitempty"`
	Account   *AccountProfile `json:"account,omitempty"`
}

type DialPOPCommand struct {
	POPURL string `json:"pop_url"`
	TLSPin string `json:"tls_pin,omitempty"`
	Ticket string `json:"ticket"`
}

var pinPattern = regexp.MustCompile(`^SHA256:[A-Za-z0-9+/]{43}$`)

func ValidTLSPin(pin string) bool {
	return pinPattern.MatchString(strings.TrimSpace(pin))
}

// CertFingerprint returns the SHA-256 fingerprint formatted identically to Modex SSH pins.
func CertFingerprint(rawCert []byte) string {
	sum := sha256.Sum256(rawCert)
	return "SHA256:" + base64.RawStdEncoding.EncodeToString(sum[:])
}

// VerifyPinnedCert returns a tls.Config.VerifyPeerCertificate callback that checks
// the leaf certificate's SHA-256 digest against pin in constant time.
func VerifyPinnedCert(pin string) func(rawCerts [][]byte, _ [][]*x509.Certificate) error {
	expected := strings.TrimSpace(pin)
	return func(rawCerts [][]byte, _ [][]*x509.Certificate) error {
		if len(rawCerts) == 0 {
			return errors.New("server presented no TLS certificate")
		}
		actual := CertFingerprint(rawCerts[0])
		if subtle.ConstantTimeCompare([]byte(actual), []byte(expected)) != 1 {
			return errors.New("relay TLS certificate fingerprint mismatch")
		}
		return nil
	}
}

// SelectBestPOP chooses the lowest-latency healthy POP by minimizing
// clientRTT + hostRTT, keeping a 10 ms preference for homePOP so single-hop
// zero-handshake multiplexing wins ties.
func SelectBestPOP(clientRTTs, hostRTTs map[string]int, homePOP string, pops []RelayPOP) (RelayPOP, bool) {
	healthy := make([]RelayPOP, 0, len(pops))
	for _, p := range pops {
		if p.Healthy && p.ID != "" && p.WSURL != "" {
			healthy = append(healthy, p)
		}
	}
	if len(healthy) == 0 {
		return RelayPOP{}, false
	}
	if len(healthy) == 1 {
		return healthy[0], true
	}
	const missingPenalty = 10_000
	const homeBonus = 10
	score := func(p RelayPOP) int {
		c, okC := clientRTTs[p.ID]
		if !okC || c < 0 {
			c = missingPenalty
		}
		h, okH := hostRTTs[p.ID]
		if !okH || h < 0 {
			if len(hostRTTs) == 0 {
				h = 0
			} else {
				h = 500
			}
		}
		total := c + h
		if p.ID == homePOP && total >= homeBonus {
			total -= homeBonus
		}
		return total
	}
	sort.SliceStable(healthy, func(i, j int) bool {
		si, sj := score(healthy[i]), score(healthy[j])
		if si != sj {
			return si < sj
		}
		return healthy[i].ID < healthy[j].ID
	})
	return healthy[0], true
}
