package motion

import "math"

// OrbDot is a single projected 2D dot for ThinkingOrb.
type OrbDot struct {
	X     float64 `json:"x"`
	Y     float64 `json:"y"`
	R     float64 `json:"r"`
	Alpha float64 `json:"a"`
}

// ComputeThinkingOrb projects a 3D dotted sphere for all 9 Libraries.dev states:
// working, searching, solving, listening, connecting, weaving, composing, breathing, shaping.
func ComputeThinkingOrb(state string, size int, t float64) []OrbDot {
	count := 56
	baseR := 1.45
	if size <= 24 {
		count = 24
		baseR = 1.05
	}
	radius := float64(size) * 0.37
	cx, cy := float64(size)*0.5, float64(size)*0.5
	dots := make([]OrbDot, count)

	golden := math.Pi * (3.0 - math.Sqrt(5.0))
	for i := 0; i < count; i++ {
		fi := float64(i)
		fn := float64(count)
		u := (fi + 0.5) / fn
		y := 1.0 - 2.0*u
		ringR := math.Sqrt(math.Max(0, 1.0-y*y))
		theta := golden * fi

		var x3, y3, z3 float64
		boost := 1.0

		switch state {
		case "searching":
			// Scan meridian sweeps a dotted globe
			ang := theta + t*0.9
			x3 = math.Cos(ang) * ringR
			y3 = y
			z3 = math.Sin(ang) * ringR
			meridian := math.Mod(t*2.4, 2*math.Pi)
			diff := math.Abs(math.Atan2(math.Sin(ang-meridian), math.Cos(ang-meridian)))
			if diff < 0.45 {
				boost = 1.65 - diff
			}

		case "solving":
			// Bands scramble in quarter turns, then click back
			band := math.Floor((y + 1.0) * 2.5)
			phase := math.Mod(t*1.1+band*0.25, 2.0)
			step := 0.0
			if phase < 0.6 {
				p := phase / 0.6
				step = (math.Pi / 2) * (p * p * (3 - 2*p))
			} else if phase < 1.2 {
				step = math.Pi / 2
			} else if phase < 1.8 {
				p := (phase - 1.2) / 0.6
				step = (math.Pi / 2) * (1 - p*p*(3-2*p))
			}
			ang := theta + step*(1-2*math.Mod(band, 2))
			x3 = math.Cos(ang) * ringR
			y3 = y
			z3 = math.Sin(ang) * ringR

		case "listening":
			// Waveform rolls through latitude rings
			wave := 0.22 * math.Sin(y*6.0-t*5.0)
			r := ringR * (1.0 + wave)
			ang := theta + t*0.6
			x3 = math.Cos(ang) * r
			y3 = y
			z3 = math.Sin(ang) * r
			boost = 1.0 + math.Abs(wave)*2.0

		case "connecting":
			// Constellation wires itself, packets pulse along orbits
			ang := theta + t*0.5
			x3 = math.Cos(ang) * ringR
			y3 = y
			z3 = math.Sin(ang) * ringR
			pulse := math.Sin(fi*0.7 - t*4.2)
			if pulse > 0.7 {
				boost = 1.7
			}

		case "weaving":
			// Three strands plait around the sphere
			strand := float64(i % 3)
			p := fi / fn
			ang := p*4*math.Pi + t*1.8 + strand*(2*math.Pi/3)
			lat := math.Sin(p*2*math.Pi+strand*2.094+t*1.2) * 0.72
			rr := math.Sqrt(math.Max(0.05, 1-lat*lat))
			x3 = math.Cos(ang) * rr
			y3 = lat
			z3 = math.Sin(ang) * rr

		case "composing":
			// Undulating multi-band sash
			ang := (fi/fn)*2*math.Pi + t*1.4
			band := float64(i%4) - 1.5
			y3 = 0.25*band + 0.22*math.Sin(ang*2-t*3.0)
			rr := 0.85
			x3 = math.Cos(ang) * rr
			z3 = math.Sin(ang) * rr

		case "breathing":
			// Face-on ring slowly morphing
			ang := (fi / fn) * 2 * math.Pi
			breath := 0.78 + 0.16*math.Sin(t*1.8) + 0.06*math.Sin(ang*3+t*2.2)
			x3 = math.Cos(ang) * breath
			y3 = math.Sin(ang) * breath
			z3 = 0.2 * math.Cos(ang*2+t)

		case "shaping":
			// Dotted outline morphs circle -> triangle -> square
			ang := (fi / fn) * 2 * math.Pi
			cycle := math.Mod(t*0.55, 3.0)
			rCircle := 0.88
			rTri := polyRadius(ang, 3)
			rSq := polyRadius(ang, 4)
			var r float64
			switch {
			case cycle < 1:
				r = lerp(rCircle, rTri, smoothstep(cycle))
			case cycle < 2:
				r = lerp(rTri, rSq, smoothstep(cycle-1))
			default:
				r = lerp(rSq, rCircle, smoothstep(cycle-2))
			}
			x3 = math.Cos(ang+t*0.4) * r
			y3 = math.Sin(ang+t*0.4) * r
			z3 = 0.15

		default: // "working": particles on tilted orbits
			orbit := float64(i % 4)
			ang := (fi/fn)*2*math.Pi + t*(1.5+orbit*0.35)
			tilt := (orbit - 1.5) * 0.42
			px := math.Cos(ang) * 0.9
			py := math.Sin(ang) * 0.9 * math.Cos(tilt)
			pz := math.Sin(ang) * 0.9 * math.Sin(tilt)
			x3, y3, z3 = px, py, pz
		}

		// Gentle 3D tilt & perspective projection
		depth := (z3 + 1.5) / 2.5
		if depth < 0.15 {
			depth = 0.15
		}
		if depth > 1.0 {
			depth = 1.0
		}
		dots[i] = OrbDot{
			X:     cx + x3*radius,
			Y:     cy + y3*radius,
			R:     baseR * (0.55 + 0.65*depth) * math.Min(1.4, boost),
			Alpha: clamp01((0.22 + 0.78*depth) * boost),
		}
	}
	return dots
}

func polyRadius(theta float64, sides int) float64 {
	n := float64(sides)
	sector := 2 * math.Pi / n
	a := math.Mod(theta+2*math.Pi, sector) - sector/2
	return 0.72 / math.Max(0.45, math.Cos(a))
}

func smoothstep(t float64) float64 {
	t = clamp01(t)
	return t * t * (3 - 2*t)
}

func lerp(a, b, t float64) float64 { return a + (b-a)*t }

func clamp01(x float64) float64 {
	if x < 0 {
		return 0
	}
	if x > 1 {
		return 1
	}
	return x
}
