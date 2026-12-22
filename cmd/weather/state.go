package main

import (
	"encoding/json"
	"os"
	"path/filepath"

	"tui/weather"
)

// view is what the map opens on next time: the layer, the selected point and
// every display preference, kept beside the forecast cache. Each zero value
// is the first-run default, so an older file still reads.
type view struct {
	Layer    int     `json:"layer"`
	Town     string  `json:"town,omitempty"`
	Lat      float64 `json:"lat"`
	Lon      float64 `json:"lon"`
	Arrows   bool    `json:"arrows,omitempty"`
	Labels   int     `json:"labels,omitempty"`
	Kmh      bool    `json:"kmh,omitempty"`
	HideSide bool    `json:"hideSide,omitempty"`
}

func viewPath(cachePath string) string {
	if cachePath == "" {
		return ""
	}
	return filepath.Join(filepath.Dir(cachePath), "view.json")
}

// restore puts the last view back; anything missing or out of range leaves
// the first-run view, temperature at Rīga.
func (m *model) restore() {
	m.layer, m.town = tempLayer, 0
	m.sel, m.selName = weather.Towns[0].LatLon, weather.Towns[0].Name
	path := viewPath(m.cachePath)
	if path == "" {
		return
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return
	}
	var v view
	if json.Unmarshal(b, &v) != nil {
		return
	}
	if v.Layer >= 0 && v.Layer < int(layers) {
		m.layer = layer(v.Layer)
	}
	if v.Labels >= 0 && v.Labels <= 2 {
		m.labels = v.Labels
	}
	m.arrows, m.kmh, m.hideSide = v.Arrows, v.Kmh, v.HideSide
	for i, t := range weather.Towns {
		if t.Name == v.Town {
			m.town, m.sel, m.selName = i, t.LatLon, t.Name
			return
		}
	}
	// A point that is no town.
	if v.Lat >= weather.South && v.Lat <= weather.North && v.Lon >= weather.West && v.Lon <= weather.East {
		m.town, m.sel, m.selName = -1, weather.LatLon{Lat: v.Lat, Lon: v.Lon}, v.Town
	}
}

// save writes the view; failing to is not worth telling about on the way out.
func (m *model) save() {
	path := viewPath(m.cachePath)
	if path == "" {
		return
	}
	b, err := json.Marshal(view{
		Layer: int(m.layer), Town: m.selName, Lat: m.sel.Lat, Lon: m.sel.Lon,
		Arrows: m.arrows, Labels: m.labels, Kmh: m.kmh, HideSide: m.hideSide,
	})
	if err != nil {
		return
	}
	if os.MkdirAll(filepath.Dir(path), 0o755) == nil {
		_ = os.WriteFile(path, b, 0o644)
	}
}
