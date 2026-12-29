package main

import (
	"bytes"
	"context"
	"net"
	"testing"
	"time"
)

func TestNativeMessagingFramingRoundTrip(t *testing.T) {
	payload := []byte(`{"type":"hello","version":"0.1.0"}`)
	var wire bytes.Buffer
	if err := writeNativeMessage(&wire, payload); err != nil {
		t.Fatalf("writeNativeMessage: %v", err)
	}
	got, err := readNativeMessage(&wire)
	if err != nil {
		t.Fatalf("readNativeMessage: %v", err)
	}
	if !bytes.Equal(got, payload) {
		t.Fatalf("mismatch: got %q want %q", got, payload)
	}
}

func TestBridgeNativeMessagingDuplex(t *testing.T) {
	c1, c2 := net.Pipe()
	defer c1.Close()
	defer c2.Close()

	var stdin bytes.Buffer
	req := []byte(`{"type":"tabs_snapshot","tabs":[]}`)
	if err := writeNativeMessage(&stdin, req); err != nil {
		t.Fatal(err)
	}
	var stdout bytes.Buffer

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	done := make(chan error, 1)
	go func() {
		done <- bridgeNativeMessaging(ctx, &stdin, &stdout, c1)
	}()

	buf := make([]byte, 256)
	n, err := c2.Read(buf)
	if err != nil {
		t.Fatalf("peer read: %v", err)
	}
	if string(buf[:n]) != string(req)+"\n" {
		t.Fatalf("expected newline-delimited req, got %q", string(buf[:n]))
	}
	reply := []byte(`{"type":"pong"}`)
	if _, err := c2.Write(append(reply, '\n')); err != nil {
		t.Fatalf("peer write: %v", err)
	}
	_ = c2.Close()
	<-done

	if stdout.Len() > 0 {
		outMsg, err := readNativeMessage(&stdout)
		if err != nil || !bytes.Equal(outMsg, reply) {
			t.Fatalf("unexpected stdout frame: %q err=%v", outMsg, err)
		}
	}
}
