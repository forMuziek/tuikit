package weather

import (
	"encoding/gob"
	"errors"
	"os"
	"path/filepath"
	"slices"
)

// CachePath returns %LocalAppData%\tui\weather\forecast.gob on Windows and
// ~/.cache/tui/weather/forecast.gob on Unix. Gob handles float32 NaN natively.
func CachePath() (string, error) {
	dir, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "tui", "weather", "forecast.gob"), nil
}

func Load(path string) (*Grid, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var g Grid
	if err := gob.NewDecoder(f).Decode(&g); err != nil {
		return nil, err
	}
	want := newGrid()
	if !slices.Equal(g.Lats, want.Lats) || !slices.Equal(g.Lons, want.Lons) || len(g.Times) == 0 {
		return nil, errors.New("cached forecast is for another grid")
	}
	n := len(g.Lats) * len(g.Lons)
	for v := range NVars {
		if len(g.Data[v]) != len(g.Times) {
			return nil, errors.New("cached forecast is incomplete")
		}
		for _, layer := range g.Data[v] {
			if len(layer) != n {
				return nil, errors.New("cached forecast is incomplete")
			}
		}
	}
	if len(g.WMO) != len(g.Times) {
		return nil, errors.New("cached forecast is incomplete")
	}
	for _, layer := range g.WMO {
		if len(layer) != n {
			return nil, errors.New("cached forecast is incomplete")
		}
	}
	for i := range g.Times {
		g.Times[i] = g.Times[i].Local()
	}
	g.Fetched = g.Fetched.Local()
	g.buildWindUV()
	return &g, nil
}

// Save writes a temporary file and renames it over path so an interrupted write
// leaves the previous cache intact.
func Save(path string, g *Grid) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp := path + ".tmp"
	f, err := os.Create(tmp)
	if err != nil {
		return err
	}
	if err := gob.NewEncoder(f).Encode(g); err != nil {
		f.Close()
		os.Remove(tmp)
		return err
	}
	if err := f.Close(); err != nil {
		os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, path)
}
