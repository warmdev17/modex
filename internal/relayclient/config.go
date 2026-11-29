package relayclient

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/warmdev/modex/internal/relayproto"
)

type Config struct {
	ControlURL    string `json:"control_url"`
	TLSPin        string `json:"tls_pin,omitempty"`
	HostID        string `json:"host_id"`
	HostToken     string `json:"host_token"`
	HostName      string `json:"host_name,omitempty"`
	TargetAddr    string `json:"target_addr,omitempty"`
	SSHUser       string `json:"ssh_user,omitempty"`
	SSHHostPin    string `json:"ssh_host_pin,omitempty"`
	StateDir      string `json:"state_dir,omitempty"`
	NoSyncSSHKeys bool   `json:"no_sync_ssh_keys,omitempty"`
}

func ValidateLoopbackTarget(addr string) error {
	host, port, err := net.SplitHostPort(strings.TrimSpace(addr))
	if err != nil || port == "" {
		return errors.New("target_addr must be host:port")
	}
	ip := net.ParseIP(host)
	if ip == nil || !ip.IsLoopback() {
		return errors.New("target_addr must be a loopback IP (127.0.0.1 or ::1)")
	}
	return nil
}

func (c *Config) Validate() error {
	c.ControlURL = strings.TrimRight(strings.TrimSpace(c.ControlURL), "/")
	c.TLSPin = strings.TrimSpace(c.TLSPin)
	c.HostID = strings.TrimSpace(c.HostID)
	c.HostToken = strings.TrimSpace(c.HostToken)
	c.HostName = strings.TrimSpace(c.HostName)
	c.TargetAddr = strings.TrimSpace(c.TargetAddr)
	if c.TargetAddr == "" {
		c.TargetAddr = "127.0.0.1:22"
	}
	u, err := url.Parse(c.ControlURL)
	if err != nil || u.Host == "" {
		return errors.New("control_url must be a valid URL")
	}
	switch u.Scheme {
	case "https":
	case "http":
		// Allow plain HTTP only for loopback test servers.
		h := u.Hostname()
		if ip := net.ParseIP(h); ip == nil || !ip.IsLoopback() {
			return errors.New("control_url must use https://")
		}
	default:
		return errors.New("control_url must use https://")
	}
	if c.TLSPin != "" && !relayproto.ValidTLSPin(c.TLSPin) {
		return errors.New("tls_pin must be SHA256:<43-char base64>")
	}
	if c.HostID == "" {
		return errors.New("host_id is required")
	}
	if c.HostToken == "" {
		return errors.New("host_token is required")
	}
	return ValidateLoopbackTarget(c.TargetAddr)
}

func LoadConfig(path string) (Config, error) {
	if !filepath.IsAbs(path) {
		return Config{}, errors.New("relay config path must be absolute")
	}
	info, err := os.Stat(path)
	if err != nil {
		return Config{}, err
	}
	if !info.Mode().IsRegular() {
		return Config{}, errors.New("relay config must be a regular file")
	}
	if runtime.GOOS != "windows" && info.Mode().Perm()&0o077 != 0 {
		return Config{}, fmt.Errorf("relay config %s must have private permissions (0600)", path)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return Config{}, err
	}
	var cfg Config
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return Config{}, fmt.Errorf("parse relay config: %w", err)
	}
	if err := cfg.Validate(); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

// SaveConfig atomically writes a private (0600) relay.json configuration file.
func SaveConfig(path string, cfg Config) error {
	if !filepath.IsAbs(path) {
		return errors.New("relay config path must be absolute")
	}
	if err := cfg.Validate(); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	if _, err := f.Write(append(raw, '\n')); err != nil {
		f.Close()
		os.Remove(tmp)
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		os.Remove(tmp)
		return err
	}
	if err := f.Close(); err != nil {
		os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, path)
}
