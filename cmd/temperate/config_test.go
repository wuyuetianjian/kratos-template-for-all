package main

import "testing"

func TestLoadBootstrapLoadsDefaultConfig(t *testing.T) {
	_, cfg, err := loadBootstrap("../../configs", nil)
	if err != nil {
		t.Fatalf("loadBootstrap() error = %v", err)
	}
	t.Cleanup(func() {
		if err := cfg.Close(); err != nil {
			t.Fatalf("Close() error = %v", err)
		}
	})
}
