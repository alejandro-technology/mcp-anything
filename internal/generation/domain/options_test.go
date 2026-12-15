package domain

import (
	"testing"

	shared "github.com/alejandro-technology/mcp-anything/internal/shared/domain"
)

func TestTransportMode(t *testing.T) {
	tests := []struct {
		mode         TransportMode
		valid, stdio bool
		http         bool
	}{
		{TransportStdio, true, true, false},
		{TransportHTTP, true, false, true},
		{TransportBoth, true, true, true},
		{TransportMode(""), false, false, false},
		{TransportMode("sse"), false, false, false},
	}
	for _, tt := range tests {
		if tt.mode.Valid() != tt.valid {
			t.Errorf("%q.Valid() = %v", tt.mode, tt.mode.Valid())
		}
		if tt.mode.IncludesStdio() != tt.stdio {
			t.Errorf("%q.IncludesStdio() = %v", tt.mode, tt.mode.IncludesStdio())
		}
		if tt.mode.IncludesHTTP() != tt.http {
			t.Errorf("%q.IncludesHTTP() = %v", tt.mode, tt.mode.IncludesHTTP())
		}
	}
}

func TestGenerateOptionsValidate(t *testing.T) {
	if err := (GenerateOptions{OutDir: "out", Transport: TransportBoth}).Validate(); err != nil {
		t.Fatalf("valid options rejected: %v", err)
	}
	if err := (GenerateOptions{OutDir: "  ", Transport: TransportBoth}).Validate(); shared.KindOf(err) != shared.KindInvalidInput {
		t.Errorf("blank OutDir: kind = %q", shared.KindOf(err))
	}
	if err := (GenerateOptions{OutDir: "out", Transport: "nope"}).Validate(); shared.KindOf(err) != shared.KindInvalidInput {
		t.Errorf("unknown transport: kind = %q", shared.KindOf(err))
	}
}
