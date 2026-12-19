package motion

import "math"

// BotPose holds the animated rig state of a Libraries.dev BotAvatar.
type BotPose struct {
	Type     string  `json:"type"`     // clover|flower|star|ghost|mech|circle|hexagon|square
	State    string  `json:"state"`    // default|working
	Shading  string  `json:"shading"`  // fabric|plastic
	ColorHex string  `json:"colorHex"` // tuned body color per type
	HopY     float64 `json:"hopY"`     // vertical hop offset (-1..0)
	ScaleX   float64 `json:"scaleX"`   // squash & stretch
	ScaleY   float64 `json:"scaleY"`
	SpinRad  float64 `json:"spinRad"` // spin angle
	LookX    float64 `json:"lookX"`   // eye gaze (-1..1)
	LookY    float64 `json:"lookY"`
	Blink    float64 `json:"blink"` // 0=open, 1=closed
	Smile    float64 `json:"smile"` // 0..1
}

var botColors = map[string]string{
	"clover":  "#6B9AC4",
	"flower":  "#D49A6A",
	"star":    "#D9B464",
	"ghost":   "#B4B8C5",
	"mech":    "#7C9AA6",
	"circle":  "#8AA68E",
	"hexagon": "#A68AC4",
	"square":  "#C48A8A",
}

// ComputeBotPose evaluates the living idle/working rig for BotAvatar at time t.
func ComputeBotPose(botType, state, shading string, t, phaseOffset float64) BotPose {
	if botType == "" {
		botType = "clover"
	}
	if shading == "" {
		shading = "fabric"
	}
	col, ok := botColors[botType]
	if !ok {
		col = "#6B9AC4"
	}
	lt := t + phaseOffset

	// Natural blink every ~3.8s
	blinkPhase := math.Mod(lt, 3.8)
	blink := 0.0
	if blinkPhase < 0.14 {
		blink = math.Sin((blinkPhase / 0.14) * math.Pi)
	}

	pose := BotPose{
		Type:     botType,
		State:    state,
		Shading:  shading,
		ColorHex: col,
		ScaleX:   1,
		ScaleY:   1,
		Blink:    blink,
	}

	if state == "working" {
		// Working: energetic hop, spin every third hop, smiling
		hopPeriod := 0.62
		hopIdx := math.Floor(lt / hopPeriod)
		u := math.Mod(lt, hopPeriod) / hopPeriod
		arc := math.Sin(u * math.Pi)
		pose.HopY = -arc * 0.24
		pose.ScaleX = 1.0 - 0.08*arc + 0.06*(1-arc)
		pose.ScaleY = 1.0 + 0.10*arc - 0.06*(1-arc)
		if int(hopIdx)%3 == 2 {
			pose.SpinRad = u * 2 * math.Pi
		}
		pose.LookX = math.Sin(lt*3.2) * 0.45
		pose.LookY = -0.15 - 0.1*arc
		pose.Smile = 0.85 + 0.15*math.Sin(lt*5.0)
	} else {
		// Idle: looks corner to corner, gentle breathing, occasional joyful jump+turn
		pose.LookX = math.Sin(lt*0.85) * 0.65
		pose.LookY = math.Sin(lt*0.52) * 0.35
		breath := math.Sin(lt * 2.1)
		pose.ScaleX = 1.0 + 0.025*breath
		pose.ScaleY = 1.0 - 0.025*breath
		pose.Smile = 0.35

		jumpCycle := math.Mod(lt, 7.5)
		if jumpCycle < 0.65 {
			u := jumpCycle / 0.65
			arc := math.Sin(u * math.Pi)
			pose.HopY = -arc * 0.20
			pose.SpinRad = u * 2 * math.Pi
			pose.Smile = 0.9
		}
	}
	return pose
}
