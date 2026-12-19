package motion

import "math"

// MoodReading matches the Libraries.dev Mood Recognition model contract.
type MoodReading struct {
	Mood     string  `json:"mood"`     // "" (neutral) | "frustrated" | "confused" | "lost" | "away"
	Reaction float64 `json:"reaction"` // 0..1 -> CSS --mood
	Score    float64 `json:"score"`    // 0..1
	Fast     float64 `json:"fast"`
	FastKind string  `json:"fastKind,omitempty"` // shake|orbit|rage|disabled
}

type ptrSample struct {
	x, y, t float64
}

// MoodEngine runs an on-device behavioral kinematics classifier inside Go WASM.
// Nothing leaves the browser; it detects shake, orbit, rage clicks, and disabled presses.
type MoodEngine struct {
	samples   []ptrSample
	clicks    []ptrSample
	mood      string
	holdUntil float64
	reaction  float64
	score     float64
	fast      float64
	fastKind  string
	lastMoveT float64
}

func NewMoodEngine() *MoodEngine {
	return &MoodEngine{
		samples: make([]ptrSample, 0, 64),
		clicks:  make([]ptrSample, 0, 16),
	}
}

func (m *MoodEngine) FeedPointer(x, y, t float64) {
	m.lastMoveT = t
	m.samples = append(m.samples, ptrSample{x: x, y: y, t: t})
	// Keep last 1.4s of pointer history
	cut := 0
	for cut < len(m.samples) && t-m.samples[cut].t > 1.4 {
		cut++
	}
	if cut > 0 {
		m.samples = m.samples[cut:]
	}
	m.analyzePointer(t)
}

func (m *MoodEngine) FeedClick(x, y, t float64, onDisabled bool) {
	m.lastMoveT = t
	if onDisabled {
		m.trigger("frustrated", 0.85, "disabled", t)
		return
	}
	m.clicks = append(m.clicks, ptrSample{x: x, y: y, t: t})
	cut := 0
	for cut < len(m.clicks) && t-m.clicks[cut].t > 1.2 {
		cut++
	}
	if cut > 0 {
		m.clicks = m.clicks[cut:]
	}
	// Rage click: >= 4 rapid clicks within 40px radius in 1.2s
	if len(m.clicks) >= 4 {
		closeCount := 0
		for _, c := range m.clicks {
			if math.Hypot(c.x-x, c.y-y) < 42 {
				closeCount++
			}
		}
		if closeCount >= 4 {
			m.trigger("frustrated", 0.9, "rage", t)
		}
	}
}

func (m *MoodEngine) analyzePointer(t float64) {
	n := len(m.samples)
	if n < 10 {
		return
	}
	reversals := 0
	pathLen := 0.0
	prevDX := 0.0
	minX, maxX := m.samples[0].x, m.samples[0].x
	minY, maxY := m.samples[0].y, m.samples[0].y

	for i := 1; i < n; i++ {
		dx := m.samples[i].x - m.samples[i-1].x
		dy := m.samples[i].y - m.samples[i-1].y
		seg := math.Hypot(dx, dy)
		pathLen += seg
		if dx*prevDX < -25 {
			reversals++
		}
		if math.Abs(dx) > 4 {
			prevDX = dx
		}
		if m.samples[i].x < minX {
			minX = m.samples[i].x
		}
		if m.samples[i].x > maxX {
			maxX = m.samples[i].x
		}
		if m.samples[i].y < minY {
			minY = m.samples[i].y
		}
		if m.samples[i].y > maxY {
			maxY = m.samples[i].y
		}
	}

	// Shake detection: rapid horizontal reversals with large path
	if reversals >= 5 && pathLen > 380 {
		m.trigger("frustrated", 0.8, "shake", t)
		return
	}
	// Orbit / confused detection: circling inside a medium box without clicking
	boxDiag := math.Hypot(maxX-minX, maxY-minY)
	if boxDiag > 30 && boxDiag < 220 && pathLen > boxDiag*3.8 && len(m.clicks) == 0 {
		m.trigger("confused", 0.65, "orbit", t)
	}
}

func (m *MoodEngine) trigger(mood string, score float64, kind string, t float64) {
	m.mood = mood
	if score > m.score {
		m.score = score
	}
	m.fast = score
	m.fastKind = kind
	m.holdUntil = t + 1.5
}

// Step advances reaction smoothing (rises in ~0.1s, eases back over ~3s once calm).
func (m *MoodEngine) Step(dt, t float64) MoodReading {
	if dt <= 0 {
		dt = 0.016
	}
	if t > m.holdUntil {
		m.score *= math.Exp(-dt / 2.2)
		m.fast *= math.Exp(-dt / 0.8)
		if m.score < 0.15 {
			m.mood = ""
			m.fastKind = ""
		}
	}
	target := clamp01((m.score - 0.30) / 0.35)
	rate := 10.0
	if target < m.reaction {
		rate = 0.85
	}
	m.reaction += (target - m.reaction) * (1 - math.Exp(-rate*dt))
	return MoodReading{
		Mood:     m.mood,
		Reaction: m.reaction,
		Score:    m.score,
		Fast:     m.fast,
		FastKind: m.fastKind,
	}
}
