package backend

import (
	"testing"
)

func TestSignScriptLoads(t *testing.T) {
	sig, err := GetSign("0123456789abcdef0123456789abcdef")
	if err != nil {
		t.Fatalf("GetSign failed: %v", err)
	}
	t.Logf("sign = %q (len %d)", sig, len(sig))
	if sig == "" {
		t.Fatal("empty signature")
	}
}

func TestACSignatureShape(t *testing.T) {
	sig := ACSignature("www.douyin.com", "nonce", "Mozilla/5.0", 1700000000)
	if len(sig) != 20 {
		t.Fatalf("len = %d, want 20 (%q)", len(sig), sig)
	}
}
