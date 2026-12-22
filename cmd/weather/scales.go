package main

import (
	"math"

	"tui/weather"
	"tui/widget"
)

type layer int

const (
	precipLayer layer = iota
	tempLayer
	windLayer
	gustsLayer
	cloudLayer
	layers
)

type layerInfo struct {
	name, unit string
	v          weather.Var
	scale      widget.Scale
	// fromZero: the hour strip's bars start at 0.
	fromZero bool
}

// Radar-like scales in 256-colour slots: rain greens to reds, snow in
// lavenders so the two read apart, temperature cold purple to hot red with
// the turn at 0 °C, wind and cloud in rising strength.
var (
	rainScale = widget.Scale{{0.1, 117}, {0.3, 75}, {0.6, 33}, {1, 34}, {2, 40}, {4, 226}, {7, 214}, {10, 202}, {20, 196}, {40, 201}}
	snowScale = widget.Scale{{0.1, 189}, {0.3, 183}, {0.6, 147}, {1, 141}, {2, 135}, {4, 129}, {7, 93}}
	// Gusts share the wind's scale, so a colour means the same speed on both.
	windSteps = widget.Scale{
		{1, 195}, {3, 159}, {5, 123}, {7, 86}, {9, 190}, {11, 220}, {14, 214}, {17, 202}, {21, 196}, {25, 163}, {33, 129},
	}

	info = [layers]layerInfo{
		precipLayer: {"Precipitation", "mm/h", weather.Precip, rainScale, true},
		tempLayer: {"Temperature", "°C", weather.Temp, widget.Scale{
			{-99, 53}, {-20, 55}, {-15, 57}, {-10, 21}, {-7, 27}, {-4, 33}, {-2, 39}, {0, 45}, {2, 121},
			{4, 120}, {6, 155}, {8, 191}, {10, 228}, {13, 221}, {16, 215}, {19, 209}, {22, 203}, {25, 197}, {30, 161},
		}, false},
		windLayer: {"Wind", "m/s", weather.WindSpeed, windSteps, true},
		cloudLayer: {"Cloud cover", "%", weather.Cloud, widget.Scale{
			{10, 236}, {25, 238}, {40, 241}, {55, 244}, {70, 247}, {85, 250}, {95, 253},
		}, true},
		gustsLayer: {"Gusts", "m/s", weather.Gusts, windSteps, true},
	}
)

func isWind(l layer) bool { return l == windLayer || l == gustsLayer }

// factorFor is what a layer's values are multiplied by to be shown: the data
// is in m/s, the user may want km/h.
func factorFor(l layer, kmh bool) float64 {
	if kmh && isWind(l) {
		return 3.6
	}
	return 1
}

func unitFor(l layer, kmh bool) string {
	if kmh && isWind(l) {
		return "km/h"
	}
	return info[l].unit
}

// scaleFor is a layer's scale in the units it is shown in. Converted steps are
// rounded, so the legend reads 4, 11, 18 rather than 3.6, 10.8, 18.
func scaleFor(l layer, kmh bool) widget.Scale {
	s, f := info[l].scale, factorFor(l, kmh)
	if f == 1 {
		return s
	}
	out := make(widget.Scale, len(s))
	for i, st := range s {
		out[i] = widget.Step{From: math.Round(st.From * f), Slot: st.Slot}
	}
	return out
}

// precipSlot colours rain and snow apart by which makes most of the water.
func precipSlot(mm, cm float64) int {
	if math.IsNaN(mm) || mm < rainScale[0].From {
		return -1
	}
	if weather.SnowShare(cm, mm) {
		return snowScale.Slot(mm)
	}
	return rainScale.Slot(mm)
}

var compass = []string{"N", "NE", "E", "SE", "S", "SW", "W", "NW"}

func compassPoint(deg float64) string {
	return compass[int(math.Mod(deg+22.5+720, 360)/45)%8]
}
