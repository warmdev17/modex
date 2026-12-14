package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"

	"github.com/warmdev/modex/internal/hoststate"
)

type supervisorEndpoint struct {
	Address      string `json:"address"`
	Token        string `json:"token"`
	Instance     string `json:"instance"`
	Workspace    string `json:"workspace"`
	NativeSocket string `json:"native_socket,omitempty"`
	CLIRelay     bool   `json:"cli_relay,omitempty"`
}

func claimSupervisorState(dir string) (func(), error) {
	release, err := hoststate.Acquire(dir)
	if err != nil {
		return nil, err
	}
	endpoint := filepath.Join(dir, "endpoint.json")
	if _, err := os.Lstat(endpoint); err == nil {
		if err := checkPrivatePath(endpoint, false); err != nil {
			release()
			return nil, err
		}
		if err := os.Remove(endpoint); err != nil {
			release()
			return nil, err
		}
	} else if !os.IsNotExist(err) {
		release()
		return nil, err
	}
	return func() { _ = os.Remove(endpoint); release() }, nil
}

func writeEndpoint(dir string, endpoint supervisorEndpoint) error {
	target := filepath.Join(dir, "endpoint.json")
	if _, err := os.Lstat(target); err == nil || !os.IsNotExist(err) {
		return errors.New("cannot publish supervisor endpoint")
	}
	tmp := filepath.Join(dir, ".endpoint.json.tmp-"+randomID()[:16])
	file, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return errors.New("cannot publish supervisor endpoint")
	}
	err = json.NewEncoder(file).Encode(endpoint)
	closeErr := file.Close()
	if err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if closeErr != nil {
		_ = os.Remove(tmp)
		return closeErr
	}
	if err := os.Rename(tmp, target); err != nil {
		_ = os.Remove(tmp)
		return errors.New("cannot publish supervisor endpoint")
	}
	return nil
}

func readEndpoint(dir string) (supervisorEndpoint, error) {
	var endpoint supervisorEndpoint
	if err := checkPrivatePath(dir, true); err != nil {
		return endpoint, err
	}
	path := filepath.Join(dir, "endpoint.json")
	if _, err := os.Lstat(path); os.IsNotExist(err) {
		return endpoint, errors.New("cannot read supervisor endpoint: " + err.Error())
	}
	return readEndpointFile(path)
}

func readEndpointWaitable(dir string) (supervisorEndpoint, error) {
	var endpoint supervisorEndpoint
	if err := checkPrivatePath(dir, true); err != nil {
		return endpoint, err
	}
	path := filepath.Join(dir, "endpoint.json")
	if _, err := os.Lstat(path); os.IsNotExist(err) {
		return endpoint, os.ErrNotExist
	}
	return readEndpointFile(path)
}

func readEndpointFile(path string) (supervisorEndpoint, error) {
	var endpoint supervisorEndpoint
	if _, err := os.Lstat(path); err != nil {
		if os.IsNotExist(err) {
			return endpoint, fmt.Errorf("cannot read supervisor endpoint: %w", os.ErrNotExist)
		}
		return endpoint, errors.New("cannot read supervisor endpoint")
	}
	if err := checkPrivatePath(path, false); err != nil {
		if _, lerr := os.Lstat(path); os.IsNotExist(lerr) {
			return endpoint, fmt.Errorf("cannot read supervisor endpoint: %w", os.ErrNotExist)
		}
		return endpoint, err
	}
	file, err := os.Open(path)
	if err != nil {
		if os.IsNotExist(err) {
			return endpoint, fmt.Errorf("cannot read supervisor endpoint: %w", os.ErrNotExist)
		}
		return endpoint, errors.New("cannot read supervisor endpoint")
	}
	defer file.Close()
	if json.NewDecoder(io.LimitReader(file, 8192)).Decode(&endpoint) != nil {
		return endpoint, errors.New("invalid supervisor endpoint")
	}
	host, _, err := net.SplitHostPort(endpoint.Address)
	if err != nil || host != "127.0.0.1" || endpoint.Token == "" || endpoint.Instance == "" {
		return endpoint, errors.New("invalid supervisor endpoint")
	}
	return endpoint, nil
}
