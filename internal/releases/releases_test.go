package releases

import "testing"

func TestNormalizeChannel(t *testing.T) {
	tests := []struct {
		input   string
		want    string
		wantErr bool
	}{
		{input: "", want: DefaultChannel},
		{input: "   ", want: DefaultChannel},
		{input: "stable", want: "stable"},
		{input: "PTB", want: "ptb"},
		{input: " Canary ", want: "canary"},
		{input: "development", want: "development"},
		{input: "nightly", wantErr: true},
	}

	for _, tc := range tests {
		got, err := NormalizeChannel(tc.input)
		if tc.wantErr {
			if err == nil {
				t.Errorf("NormalizeChannel(%q) expected error, got %q", tc.input, got)
			}
			continue
		}
		if err != nil {
			t.Errorf("NormalizeChannel(%q) unexpected error: %v", tc.input, err)
			continue
		}
		if got != tc.want {
			t.Errorf("NormalizeChannel(%q) = %q, want %q", tc.input, got, tc.want)
		}
	}
}

func TestChannelTargets(t *testing.T) {
	targets := ChannelTargets("canary")
	if len(targets) != 6 {
		t.Fatalf("ChannelTargets(canary) returned %d targets, want 6", len(targets))
	}
	for _, target := range targets {
		if target.Channel != "canary" {
			t.Errorf("expected channel canary, got %q", target.Channel)
		}
	}

	all := AllChannelTargets()
	if len(all) != 24 {
		t.Fatalf("AllChannelTargets() returned %d targets, want 24", len(all))
	}
}
