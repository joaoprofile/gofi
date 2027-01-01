package config

import (
	"regexp"
	"testing"
)

// The SDK source used when GitHub does not answer is a release, never a moving
// branch: the one the bundled Go docs describe.
func TestDefaultSDKGoRefPinsARelease(t *testing.T) {
	if !regexp.MustCompile(`^v\d+\.\d+\.\d+$`).MatchString(SDKGoVersion) {
		t.Fatalf("SDKGoVersion = %q, want vX.Y.Z", SDKGoVersion)
	}
	if want := SDKGoRepo + "@gofi/" + SDKGoVersion; DefaultSDKGoRef != want {
		t.Fatalf("DefaultSDKGoRef = %q, want %q", DefaultSDKGoRef, want)
	}
	if got := SDKGoRefFor(SDKGoVersion); got != DefaultSDKGoRef {
		t.Fatalf("SDKGoRefFor(%q) = %q, want %q", SDKGoVersion, got, DefaultSDKGoRef)
	}
}
