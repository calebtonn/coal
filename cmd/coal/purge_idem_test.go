package main

import (
	"testing"

	"github.com/calebtonn/coal/internal/manifest"
)

// Purging a hash that is already blind, or a version that already carries
// a skipped note, changes nothing and keeps the registration-time note.
func TestMarkPurgedIsIdempotent(t *testing.T) {
	m := &manifest.Manifest{Artifacts: []manifest.Artifact{{
		Hash: "sha256:blind", Skipped: "possible secret: Stripe key",
		Versions: []manifest.ArtifactVersion{
			{Hash: "sha256:blind", Skipped: "possible secret: Stripe key"},
			{Hash: "sha256:plain"},
		},
	}}}
	if markPurged(m, "sha256:blind", "sha256:blind2") {
		t.Error("re-blinded an already skipped version")
	}
	if got := m.Artifacts[0].Versions[0]; got.Hash != "sha256:blind" || got.Skipped != "possible secret: Stripe key" {
		t.Errorf("version changed: %+v", got)
	}
	if len(purgeRefs([]*manifest.Manifest{m}, "sha256:blind")) != 0 {
		t.Error("an already skipped version is listed for purge")
	}
	if !markPurged(m, "sha256:plain", "sha256:blind3") || m.Artifacts[0].Versions[1].Skipped != purgedReason {
		t.Errorf("plain version not purged: %+v", m.Artifacts[0].Versions[1])
	}
	if markPurged(m, "sha256:blind3", "sha256:blind4") {
		t.Error("purged a purged version again")
	}
}
