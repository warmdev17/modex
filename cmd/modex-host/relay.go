package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"

	"github.com/warmdev/modex/internal/relayclient"
	"github.com/warmdev/modex/internal/relayproto"
)

// defaultCloudURL may be injected at build time via:
// -ldflags "-X main.defaultCloudURL=https://..."
var defaultCloudURL = "https://relay.modex.io.vn"

func runRelayConnector(configPath string) error {
	cfg, err := relayclient.LoadConfig(configPath)
	if err != nil {
		return err
	}
	client, err := relayclient.New(cfg)
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	err = client.Run(ctx)
	if errors.Is(err, context.Canceled) {
		return nil
	}
	return err
}

func runCloudLogin(cloudURL, hostName, stateDir, relayConfigPath string, noBrowser, noSyncKeys bool) error {
	url := strings.TrimSpace(cloudURL)
	if url == "" {
		url = strings.TrimSpace(os.Getenv("MODEX_CLOUD_URL"))
	}
	if url == "" {
		url = strings.TrimSpace(defaultCloudURL)
	}
	if url == "" {
		return errors.New("specify --cloud-url https://... (or set MODEX_CLOUD_URL)")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	if strings.TrimSpace(stateDir) == "" {
		stateDir = filepath.Join(home, ".local", "state", "modex-phone")
	}
	if strings.TrimSpace(relayConfigPath) == "" {
		relayConfigPath = filepath.Join(stateDir, "relay.json")
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	res, err := relayclient.LoginAndConfigure(ctx, relayclient.LoginOptions{
		ControlURL:    url,
		HostName:      hostName,
		StateDir:      stateDir,
		RelayConfig:   relayConfigPath,
		NoBrowser:     noBrowser,
		NoSyncSSHKeys: noSyncKeys,
		OnPrompt: func(started relayproto.DeviceStartResponse) {
			fmt.Println("")
			fmt.Println("Modex Cloud login")
			fmt.Println("  Open this link in your browser to sign in and approve this computer:")
			fmt.Printf("  %s\n", started.VerificationURL)
			fmt.Printf("  Verification code: %s\n\n", started.UserCode)
			fmt.Println("Waiting for browser approval...")
		},
	})
	if err != nil {
		return err
	}

	fmt.Println("")
	fmt.Println("Connected to Modex Cloud!")
	if res.Account != nil {
		fmt.Printf("  Account:   %s\n", res.Account.Email)
	}
	fmt.Printf("  Computer:  %s (%s)\n", res.Config.HostName, res.Config.HostID)
	if res.Config.SSHUser != "" {
		fmt.Printf("  SSH user:  %s\n", res.Config.SSHUser)
	}
	if res.Config.SSHHostPin != "" {
		fmt.Printf("  Host pin:  %s\n", res.Config.SSHHostPin)
	}
	fmt.Printf("  Config:    %s\n", relayConfigPath)
	for _, w := range res.Warnings {
		fmt.Printf("\nWarning: %s\n", w)
	}
	fmt.Println("")
	if runtime.GOOS == "windows" {
		fmt.Println("Start or restart the Cloud Relay connector with:")
		fmt.Printf("  modex-host.exe --relay --relay-config %q\n", relayConfigPath)
		return nil
	}
	fmt.Println("If modex-relay.service is installed, restart it now:")
	fmt.Println("  systemctl --user restart modex-relay.service")
	return nil
}
