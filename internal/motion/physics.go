package motion

import "math"

// MagneticItem stores spring state for a single data-magnetic UI element.
type MagneticItem struct {
	ID string  `json:"id"`
	X  float64 `json:"x"`
	Y  float64 `json:"y"`
	vx float64
	vy float64
}

// MagneticSystem runs Hooke spring attraction for Magnetic UI (magnetkit physics).
type MagneticSystem struct {
	items     map[string]*MagneticItem
	stiffness float64
	damping   float64
	reach     float64
	force     float64
}

func NewMagneticSystem() *MagneticSystem {
	return &MagneticSystem{
		items:     make(map[string]*MagneticItem),
		stiffness: 190.0,
		damping:   18.0,
		reach:     120.0,
		force:     0.22,
	}
}

// Step updates one magnetic element relative to pointer (px, py) and element center (cx, cy).
func (m *MagneticSystem) Step(id string, dt, px, py, cx, cy float64, enabled bool) MagneticItem {
	it, ok := m.items[id]
	if !ok {
		it = &MagneticItem{ID: id}
		m.items[id] = it
	}
	if dt <= 0 || dt > 0.05 {
		dt = 0.016
	}
	tx, ty := 0.0, 0.0
	if enabled {
		dx := px - cx
		dy := py - cy
		dist := math.Hypot(dx, dy)
		if dist < m.reach && dist > 0.1 {
			falloff := 1.0 - dist/m.reach
			tx = dx * m.force * falloff
			ty = dy * m.force * falloff
		}
	}
	ax := (tx-it.X)*m.stiffness - it.vx*m.damping
	ay := (ty-it.Y)*m.stiffness - it.vy*m.damping
	it.vx += ax * dt
	it.vy += ay * dt
	it.X += it.vx * dt
	it.Y += it.vy * dt
	if math.Abs(it.X) < 0.02 && math.Abs(it.vx) < 0.02 {
		it.X, it.vx = 0, 0
	}
	if math.Abs(it.Y) < 0.02 && math.Abs(it.vy) < 0.02 {
		it.Y, it.vy = 0, 0
	}
	return *it
}

// WaveFrame describes the instantaneous state of a DistortionWave transition.
type WaveFrame struct {
	Active     bool    `json:"active"`
	Progress   float64 `json:"progress"`   // 0..1
	Swell      float64 `json:"swell"`      // distortion amplitude
	Aberration float64 `json:"aberration"` // chromatic aberration px
	BlurPx     float64 `json:"blurPx"`
	EdgeGlow   float64 `json:"edgeGlow"`
}

// EvalDistortionWave evaluates a smooth DistortionWave front (pull -> swell + chromatic aberration -> edge hairline).
func EvalDistortionWave(elapsedS, durationS float64) WaveFrame {
	if durationS <= 0 {
		durationS = 0.68
	}
	if elapsedS < 0 || elapsedS >= durationS {
		return WaveFrame{Active: false, Progress: 1}
	}
	u := elapsedS / durationS
	// Cubic ease-out travel
	p := 1.0 - math.Pow(1.0-u, 3)
	// Bell-shaped swell peaking at u ~ 0.35
	swell := math.Sin(math.Pow(u, 0.8) * math.Pi)
	return WaveFrame{
		Active:     true,
		Progress:   p,
		Swell:      swell,
		Aberration: swell * 7.5,
		BlurPx:     swell * 4.5,
		EdgeGlow:   clamp01(math.Sin(u*math.Pi) * 1.15),
	}
}

// BorderBeamFrame describes the parametric angle & pulse intensity for BorderBeam.
type BorderBeamFrame struct {
	AngleDeg float64 `json:"angleDeg"`
	LineX    float64 `json:"lineX"` // 0..1 along bottom edge
	Pulse    float64 `json:"pulse"` // 0.35..1 breathing
}

// EvalBorderBeam computes smooth BorderBeam kinematics at time t.
func EvalBorderBeam(t float64) BorderBeamFrame {
	return BorderBeamFrame{
		AngleDeg: math.Mod(t*95.0, 360.0),
		LineX:    0.5 + 0.5*math.Sin(t*2.1),
		Pulse:    0.45 + 0.55*(0.5+0.5*math.Sin(t*2.6)),
	}
}
