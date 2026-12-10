package patcher

import (
	"os"
	"testing"
	"time"
)

func TestSignExtend(t *testing.T) {
	if got := signExtend(0xFF, 8); got != -1 {
		t.Fatalf("signExtend(0xFF, 8) = %d, want -1", got)
	}
	if got := signExtend(0x7F, 8); got != 127 {
		t.Fatalf("signExtend(0x7F, 8) = %d, want 127", got)
	}
	if got := signExtend(0x1FFFFF, 21); got != -1 {
		t.Fatalf("signExtend(0x1FFFFF, 21) = %d, want -1", got)
	}
}

func TestPatchRealBinaryParity(t *testing.T) {
	binPath := os.Getenv("DPM_TEST_BINARY")
	if binPath == "" {
		t.Skip("DPM_TEST_BINARY not set")
	}
	data, err := os.ReadFile(binPath)
	if err != nil {
		t.Fatalf("read binary: %v", err)
	}

	startHost := time.Now()
	offsets, patchLen, err := PatchPhoenixHost(data)
	if err != nil {
		t.Fatalf("PatchPhoenixHost: %v", err)
	}
	hostDur := time.Since(startHost)
	hostSHA := sha256Hex(data)
	t.Logf("PatchPhoenixHost: %d offsets (len=%d) in %v, sha256=%s", len(offsets), patchLen, hostDur, hostSHA)

	if want := os.Getenv("DPM_EXPECT_HOST_SHA256"); want != "" && hostSHA != want {
		t.Fatalf("host sha256 mismatch: got %s, want %s", hostSHA, want)
	}

	startExp := time.Now()
	changed, err := PatchExperimentSettings(data)
	if err != nil {
		t.Fatalf("PatchExperimentSettings: %v", err)
	}
	expDur := time.Since(startExp)
	fullSHA := sha256Hex(data)
	t.Logf("PatchExperimentSettings: changed=%v in %v, sha256=%s", changed, expDur, fullSHA)

	if want := os.Getenv("DPM_EXPECT_FULL_SHA256"); want != "" && fullSHA != want {
		t.Fatalf("full sha256 mismatch: got %s, want %s", fullSHA, want)
	}
}
