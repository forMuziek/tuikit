package weather

import (
	"math"
	"path/filepath"
	"testing"
	"time"
)

func makeTestGrid() *Grid {
	g := newGrid()
	t0 := time.Date(2026, 11, 21, 12, 0, 0, 0, time.Local)
	g.Times = []time.Time{t0, t0.Add(time.Hour), t0.Add(2 * time.Hour)}
	g.Fetched = t0
	n := len(g.Lats) * len(g.Lons)
	for v := range NVars {
		g.Data[v] = make([][]float32, len(g.Times))
		for h := range g.Times {
			g.Data[v][h] = make([]float32, n)
		}
	}
	g.WMO = make([][]int16, len(g.Times))
	for h := range g.Times {
		g.WMO[h] = make([]int16, n)
		for k := range n {
			g.WMO[h][k] = 3
		}
	}
	return g
}

func TestAtAndNaNRedistribution(t *testing.T) {
	g := makeTestGrid()
	nn := len(g.Lons)
	// Set four corners of cell (0, 0) -> (1, 1); make one corner NaN.
	g.Data[Temp][0][0*nn+0] = 10
	g.Data[Temp][0][0*nn+1] = 20
	g.Data[Temp][0][1*nn+0] = 30
	g.Data[Temp][0][1*nn+1] = float32(math.NaN())

	midLat := (g.Lats[0] + g.Lats[1]) / 2
	midLon := (g.Lons[0] + g.Lons[1]) / 2
	got := g.At(Temp, 0, midLat, midLon)
	if math.Abs(got-20) > 1e-5 {
		t.Fatalf("At with one NaN corner = %v, want 20", got)
	}
}

func TestWindWrapAndFrontCancellation(t *testing.T) {
	g := makeTestGrid()
	nn := len(g.Lons)

	// 350° and 10° (from north) should average to blowing south (180°).
	g.Data[WindSpeed][0][0*nn+0] = 10
	g.Data[WindDir][0][0*nn+0] = 350
	g.Data[WindSpeed][0][0*nn+1] = 10
	g.Data[WindDir][0][0*nn+1] = 10
	g.Data[WindSpeed][0][1*nn+0] = 10
	g.Data[WindDir][0][1*nn+0] = 350
	g.Data[WindSpeed][0][1*nn+1] = 10
	g.Data[WindDir][0][1*nn+1] = 10

	midLat := (g.Lats[0] + g.Lats[1]) / 2
	midLon := (g.Lons[0] + g.Lons[1]) / 2
	spd, to := g.Wind(0, midLat, midLon)
	if math.Abs(spd-10) > 1e-4 || math.Abs(to-180) > 1e-2 {
		t.Fatalf("Wind(350/10) = (%v, %v), want (10, 180)", spd, to)
	}

	// Opposing winds (0° and 180°) across a front: speed stays 10, direction is NaN.
	g.Data[WindSpeed][1][0*nn+0] = 10
	g.Data[WindDir][1][0*nn+0] = 0
	g.Data[WindSpeed][1][0*nn+1] = 10
	g.Data[WindDir][1][0*nn+1] = 180
	g.Data[WindSpeed][1][1*nn+0] = 10
	g.Data[WindDir][1][1*nn+0] = 0
	g.Data[WindSpeed][1][1*nn+1] = 10
	g.Data[WindDir][1][1*nn+1] = 180
	g.buildWindUV()

	spd, to = g.Wind(1, midLat, midLon)
	if math.Abs(spd-10) > 1e-4 || !math.IsNaN(to) {
		t.Fatalf("Wind(opposing) = (%v, %v), want (10, NaN)", spd, to)
	}
}

func TestWeatherCodeNearestNeighbor(t *testing.T) {
	g := makeTestGrid()
	nn := len(g.Lons)
	g.WMO[0][0*nn+0] = 0
	g.WMO[0][0*nn+1] = 95

	// Slightly east of midpoint picks (0, 1) rather than interpolating 0 and 95.
	lon := g.Lons[0] + (g.Lons[1]-g.Lons[0])*0.6
	if got := g.WeatherCode(0, g.Lats[0], lon); got != 95 {
		t.Fatalf("WeatherCode = %d, want 95", got)
	}
	if got := g.WeatherCode(99, g.Lats[0], lon); got != -1 {
		t.Fatalf("WeatherCode out-of-range = %d, want -1", got)
	}
}

func TestHourAndSnowShare(t *testing.T) {
	g := makeTestGrid()
	if got := g.Hour(g.Times[0].Add(-time.Minute)); got != 0 {
		t.Fatalf("Hour before start = %d, want 0", got)
	}
	if got := g.Hour(g.Times[1].Add(30 * time.Minute)); got != 1 {
		t.Fatalf("Hour mid = %d, want 1", got)
	}
	if got := g.Hour(g.Times[2].Add(time.Hour)); got != 2 {
		t.Fatalf("Hour after end = %d, want 2", got)
	}
	if !SnowShare(0.7, 1.0) {
		t.Fatal("SnowShare(0.7, 1.0) = false, want true")
	}
	if SnowShare(0, 0) {
		t.Fatal("SnowShare(0, 0) = true, want false")
	}
	if got := WMOText(61); got != "Light rain" {
		t.Fatalf("WMOText(61) = %q, want Light rain", got)
	}
}

func TestGeoBorderWaterAndFindCity(t *testing.T) {
	if len(Border) < 100 {
		t.Fatalf("Border too short: %d", len(Border))
	}
	if Border[0] != Border[len(Border)-1] {
		t.Fatalf("Border not closed: %v != %v", Border[0], Border[len(Border)-1])
	}
	if Towns[0].Name != "Rīga" {
		t.Fatalf("Towns[0] = %q, want Rīga", Towns[0].Name)
	}
	if !pointInPoly(Towns[0].Lat, Towns[0].Lon, Border) {
		t.Fatal("Rīga should lie inside Border")
	}
	if IsWater(Towns[0].Lat, Towns[0].Lon) {
		t.Fatal("Rīga should not be water")
	}
	if !IsWater(57.40, 23.60) {
		t.Fatal("Gulf of Riga should be water")
	}
	if !IsWater(56.80, 20.70) {
		t.Fatal("Baltic Sea should be water")
	}
	if IsWater(58.25, 22.45) {
		t.Fatal("Saaremaa should not be water")
	}
	if !IsWater(56.78, 26.88) {
		t.Fatal("Lake Lubāns should be water")
	}
	if !IsWater(58.00, 27.95) {
		t.Fatal("Lake Peipsi should be water")
	}

	p, ok := FindCity("liepaja")
	if !ok || p.Name != "Liepāja" {
		t.Fatalf("FindCity(liepaja) = (%v, %v), want Liepāja", p, ok)
	}
	if _, ok := FindCity("nowhere"); ok {
		t.Fatal("FindCity(nowhere) matched unexpectedly")
	}
	i, km := NearestTown(LatLon{56.95, 24.11})
	if i != 0 || km > 2 {
		t.Fatalf("NearestTown(Rīga) = (%d, %v), want (0, <2)", i, km)
	}
}

func TestCacheRoundTrip(t *testing.T) {
	g := makeTestGrid()
	g.Data[Temp][0][0] = float32(math.NaN())
	g.Data[Temp][0][1] = 12.5
	g.Data[WindSpeed][0][1] = 8
	g.Data[WindDir][0][1] = 270
	g.WMO[0][1] = 63

	path := filepath.Join(t.TempDir(), "weather", "forecast.gob")
	if err := Save(path, g); err != nil {
		t.Fatalf("Save: %v", err)
	}
	got, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if !math.IsNaN(float64(got.Data[Temp][0][0])) {
		t.Fatalf("loaded NaN became %v", got.Data[Temp][0][0])
	}
	if got.Data[Temp][0][1] != 12.5 || got.WMO[0][1] != 63 {
		t.Fatalf("loaded values mismatch: temp=%v wmo=%d", got.Data[Temp][0][1], got.WMO[0][1])
	}
	if len(got.windE) != len(got.Times) {
		t.Fatal("Load did not rebuild wind vectors")
	}
}
