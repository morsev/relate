package motion

import "testing"

func TestAllMotionEngines(t *testing.T) {
	// 1. Thinking orbs (all 9 states)
	states := []string{"working", "searching", "solving", "listening", "connecting", "weaving", "composing", "breathing", "shaping"}
	for _, st := range states {
		dots := ComputeThinkingOrb(st, 64, 1.25)
		if len(dots) != 56 {
			t.Fatalf("orb %q expected 56 dots, got %d", st, len(dots))
		}
	}

	// 2. Bot avatars
	pose := ComputeBotPose("clover", "working", "fabric", 1.0, 0)
	if pose.Smile < 0.5 || pose.ColorHex == "" {
		t.Fatalf("unexpected working bot pose: %+v", pose)
	}

	// 3. VoiceGlow + VoiceRing + VoicePosition
	ve := NewVoiceEngine()
	glow, ring := ve.Step(0.1, 0.8, -0.7, 0.8, "listening", "ring", "positive", false)
	if glow.Level <= 0 || len(glow.Lobes) != 7 || ring.Side != "left" {
		t.Fatalf("unexpected voice state: glow=%+v ring=%+v", glow, ring)
	}

	// 4. Magnetic UI spring
	mag := NewMagneticSystem()
	it := mag.Step("btn1", 0.016, 120, 100, 100, 100, true)
	if it.X <= 0 {
		t.Fatalf("expected magnetic pull toward pointer +X, got %+v", it)
	}

	// 5. Distortion wave & Border beam
	wf := EvalDistortionWave(0.25, 0.68)
	if !wf.Active || wf.Aberration <= 0 {
		t.Fatalf("expected active distortion wave, got %+v", wf)
	}
	bf := EvalBorderBeam(1.5)
	if bf.Pulse < 0.3 {
		t.Fatalf("unexpected border beam pulse: %+v", bf)
	}

	// 6. Mood recognition (rage click -> frustrated)
	me := NewMoodEngine()
	for i := 0; i < 5; i++ {
		me.FeedClick(100, 100, float64(i)*0.15, false)
	}
	rd := me.Step(0.2, 0.7)
	if rd.Mood != "frustrated" || rd.FastKind != "rage" || rd.Reaction <= 0 {
		t.Fatalf("expected frustrated/rage mood reading, got %+v", rd)
	}
}
