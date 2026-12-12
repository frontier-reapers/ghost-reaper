package main

import "testing"

func TestValidateLoopbackHost(t *testing.T) {
	allowed := []string{
		"127.0.0.1",
		"127.0.0.2",
		"::1",
		"[::1]",
		"localhost",
		"LOCALHOST",
	}
	for _, host := range allowed {
		if err := validateLoopbackHost(host); err != nil {
			t.Errorf("expected loopback host %q to be allowed, got: %v", host, err)
		}
	}

	rejected := []string{
		"",
		"0.0.0.0",
		"::",
		"192.168.1.50",
		"10.0.0.1",
		"evil.example.com",
		"127.0.0.1.evil.com",
	}
	for _, host := range rejected {
		if err := validateLoopbackHost(host); err == nil {
			t.Errorf("expected non-loopback host %q to be rejected", host)
		}
	}
}
