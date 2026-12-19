package motion

import "math"

// VoiceGlowState drives the multi-lobe bottom beam (voice-glow).
type VoiceGlowState struct {
	Level      float64   `json:"level"`
	Processing float64   `json:"processing"` // smooth 0..1 blend
	SweepX     float64   `json:"sweepX"`     // 0..1 processing beam center
	Lobes      []float64 `json:"lobes"`      // 7 lobe heights (0..1)
}

// VoiceRingState drives the 3D tilted glassy ribbon rings (voice-ring) + VoicePosition pan/distance.
type VoiceRingState struct {
	State       string    `json:"state"`      // idle|listening|processing|speaking
	Type        string    `json:"type"`       // ring|mono
	Emotion     string    `json:"emotion"`    // calm|positive|negative
	Level       float64   `json:"level"`      // smoothed 0..1
	Pan         float64   `json:"pan"`        // -1 left .. 1 right (VoicePosition model)
	Side        string    `json:"side"`       // left|ahead|right
	Distance    string    `json:"distance"`   // small|large
	RingAngles  []float64 `json:"ringAngles"` // 4 ribbon angles
	RingBend    float64   `json:"ringBend"`
	SpectrumOff float64   `json:"spectrumOff"`
}

// VoiceEngine maintains smooth attack/release audio envelopes and VoicePosition settling.
type VoiceEngine struct {
	level      float64
	procBlend  float64
	pan        float64
	distBelief float64
	t          float64
}

func NewVoiceEngine() *VoiceEngine {
	return &VoiceEngine{distBelief: 0.2}
}

// Step advances VoiceGlow, VoiceRing, and VoicePosition (0.65s settling) by dt seconds.
func (v *VoiceEngine) Step(dt, rawLevel, rawPan, rawDist float64, state, ringType, emotion string, processing bool) (VoiceGlowState, VoiceRingState) {
	if dt <= 0 {
		dt = 0.016
	}
	v.t += dt

	// Gated attack/release envelope (voice-glow)
	target := clamp01(rawLevel)
	if target < 0.03 {
		target = 0
	}
	rate := 16.0
	if target < v.level {
		rate = 6.5
	}
	v.level += (target - v.level) * (1 - math.Exp(-rate*dt))

	procTarget := 0.0
	if processing || state == "processing" {
		procTarget = 1.0
	}
	v.procBlend += (procTarget - v.procBlend) * (1 - math.Exp(-5.5*dt))

	// VoicePosition model: settles on side in ~0.65s
	panClamped := math.Max(-1, math.Min(1, rawPan))
	v.pan += (panClamped - v.pan) * (1 - math.Exp(-dt/0.22))
	v.distBelief += (clamp01(rawDist) - v.distBelief) * (1 - math.Exp(-dt/0.35))

	side := "ahead"
	if v.pan < -0.22 {
		side = "left"
	} else if v.pan > 0.22 {
		side = "right"
	}
	dist := "small"
	if v.distBelief > 0.55 {
		dist = "large"
	}

	// 7 organic lobes for VoiceGlow
	lobes := make([]float64, 7)
	for i := 0; i < 7; i++ {
		fi := float64(i)
		w := 0.5 + 0.5*math.Sin(v.t*(3.2+fi*0.45)+fi*1.1)
		lobes[i] = clamp01(0.08 + v.level*(0.45+0.55*w))
	}

	glow := VoiceGlowState{
		Level:      v.level,
		Processing: v.procBlend,
		SweepX:     0.5 + 0.42*math.Sin(v.t*2.4),
		Lobes:      lobes,
	}

	angles := []float64{
		v.t*0.7 + 0.0,
		v.t*0.95 + 1.57,
		v.t*1.15 + 3.14,
		v.t*0.6 + 4.71,
	}
	if ringType == "" {
		ringType = "ring"
	}
	if emotion == "" {
		emotion = "calm"
	}
	ring := VoiceRingState{
		State:       state,
		Type:        ringType,
		Emotion:     emotion,
		Level:       v.level,
		Pan:         v.pan,
		Side:        side,
		Distance:    dist,
		RingAngles:  angles,
		RingBend:    v.level * 0.85,
		SpectrumOff: math.Mod(v.t*0.35, 1.0),
	}
	return glow, ring
}
