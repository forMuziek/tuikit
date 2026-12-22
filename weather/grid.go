// Package weather fetches, caches, and interpolates an Open-Meteo hourly
// forecast grid over Latvia.
package weather

import (
	"fmt"
	"math"
	"time"
)

type Var int

const (
	Temp      Var = iota // °C at 2 m
	Precip               // mm in the hour before
	Snow                 // cm in the hour before
	WindSpeed            // m/s at 10 m
	WindDir              // degrees the wind comes from
	Gusts                // m/s
	Cloud                // %
	Humidity             // % at 2 m
	Pressure             // hPa surface pressure
	NVars
)

var apiNames = [NVars]string{
	"temperature_2m", "precipitation", "snowfall", "wind_speed_10m",
	"wind_direction_10m", "wind_gusts_10m", "cloud_cover",
	"relative_humidity_2m", "surface_pressure",
}

// 12×21 grid (~25–28 km spacing) covering Latvia plus immediate sea and borders.
const (
	South, North     = 55.5, 58.25
	West, East       = 20.5, 28.5
	LatStep, LonStep = 0.25, 0.4
)

// MaxAge is how long a cached forecast is used before refreshing; Open-Meteo
// updates its models about hourly.
const MaxAge = time.Hour

type Grid struct {
	Lats  []float64 // south to north
	Lons  []float64 // west to east
	Times []time.Time
	// Data[v][hour][row*len(Lons)+col]; NaN where the API gave null.
	Data [NVars][][]float32
	// WMO[hour][row*len(Lons)+col] is the nearest-point weather_code, -1 when missing.
	WMO     [][]int16
	Fetched time.Time

	// Precomputed from-vector components (speed*sin(dir), speed*cos(dir)) built
	// on Fetch/Load so Wind never calls trig per rendered cell.
	windE [][]float32
	windN [][]float32
}

func axis(from, step, to float64) []float64 {
	out := make([]float64, int(math.Round((to-from)/step))+1)
	for i := range out {
		out[i] = math.Round((from+float64(i)*step)*1000) / 1000
	}
	return out
}

func newGrid() *Grid {
	return &Grid{Lats: axis(South, LatStep, North), Lons: axis(West, LonStep, East)}
}

func (g *Grid) Stale() bool { return time.Since(g.Fetched) > MaxAge }

// Hour is the index of the last hour not after t, clamped to the forecast.
func (g *Grid) Hour(t time.Time) int {
	i := 0
	for k, h := range g.Times {
		if !h.After(t) {
			i = k
		}
	}
	return i
}

func (g *Grid) buildWindUV() {
	nh := len(g.Times)
	np := len(g.Lats) * len(g.Lons)
	g.windE = make([][]float32, nh)
	g.windN = make([][]float32, nh)
	for h := range nh {
		e := make([]float32, np)
		n := make([]float32, np)
		ws := g.Data[WindSpeed][h]
		wd := g.Data[WindDir][h]
		for k := range np {
			s, d := float64(ws[k]), float64(wd[k])
			if math.IsNaN(s) || math.IsNaN(d) {
				e[k] = float32(math.NaN())
				n[k] = float32(math.NaN())
				continue
			}
			rad := d * math.Pi / 180
			e[k] = float32(s * math.Sin(rad))
			n[k] = float32(s * math.Cos(rad))
		}
		g.windE[h] = e
		g.windN[h] = n
	}
}

// At bilinearly interpolates v at (lat, lon) for hour, redistributing weight
// away from missing (NaN) corners.
func (g *Grid) At(v Var, hour int, lat, lon float64) float64 {
	if v < 0 || v >= NVars || hour < 0 || hour >= len(g.Times) || hour >= len(g.Data[v]) {
		return math.NaN()
	}
	layer := g.Data[v][hour]
	return g.blend(lat, lon, func(k int) float64 { return float64(layer[k]) })
}

// Wind returns the scalar-blended speed (m/s) and the direction it blows
// towards (degrees clockwise from north). Where surrounding vectors cancel
// across a front (resultant < speed/2), to is NaN while speed stays.
func (g *Grid) Wind(hour int, lat, lon float64) (speed, to float64) {
	if hour < 0 || hour >= len(g.Times) || hour >= len(g.Data[WindSpeed]) || hour >= len(g.Data[WindDir]) {
		return math.NaN(), math.NaN()
	}
	if len(g.windE) != len(g.Times) || len(g.windN) != len(g.Times) {
		g.buildWindUV()
	}
	ws := g.Data[WindSpeed][hour]
	speed = g.blend(lat, lon, func(k int) float64 { return float64(ws[k]) })
	if math.IsNaN(speed) || speed == 0 {
		return speed, math.NaN()
	}
	we, wn := g.windE[hour], g.windN[hour]
	east := g.blend(lat, lon, func(k int) float64 { return float64(we[k]) })
	north := g.blend(lat, lon, func(k int) float64 { return float64(wn[k]) })
	if math.IsNaN(east) || math.IsNaN(north) || math.Hypot(east, north) < speed/2 {
		return speed, math.NaN()
	}
	from := math.Atan2(east, north) * 180 / math.Pi
	return speed, math.Mod(from+180+360, 360)
}

// WeatherCode returns the WMO weather code from the nearest grid point, or -1
// when missing. Codes are categorical and must not be interpolated.
func (g *Grid) WeatherCode(hour int, lat, lon float64) int {
	nl, nn := len(g.Lats), len(g.Lons)
	if nl < 2 || nn < 2 || hour < 0 || hour >= len(g.Times) || hour >= len(g.WMO) {
		return -1
	}
	fi := max(0, min(float64(nl-1), (lat-g.Lats[0])/(g.Lats[1]-g.Lats[0])))
	fj := max(0, min(float64(nn-1), (lon-g.Lons[0])/(g.Lons[1]-g.Lons[0])))
	r := max(0, min(nl-1, int(math.Round(fi))))
	c := max(0, min(nn-1, int(math.Round(fj))))
	k := r*nn + c
	if k >= len(g.WMO[hour]) {
		return -1
	}
	return int(g.WMO[hour][k])
}

func (g *Grid) blend(lat, lon float64, f func(k int) float64) float64 {
	nl, nn := len(g.Lats), len(g.Lons)
	if nl < 2 || nn < 2 {
		return math.NaN()
	}
	fi := max(0, min(float64(nl-1), (lat-g.Lats[0])/(g.Lats[1]-g.Lats[0])))
	fj := max(0, min(float64(nn-1), (lon-g.Lons[0])/(g.Lons[1]-g.Lons[0])))
	i0, j0 := min(int(fi), nl-2), min(int(fj), nn-2)
	var sum, weight float64
	for i := i0; i <= i0+1; i++ {
		for j := j0; j <= j0+1; j++ {
			w := (1 - math.Abs(fi-float64(i))) * (1 - math.Abs(fj-float64(j)))
			v := f(i*nn + j)
			if w <= 0 || math.IsNaN(v) {
				continue
			}
			sum += w * v
			weight += w
		}
	}
	if weight == 0 {
		return math.NaN()
	}
	return sum / weight
}

// SnowShare reports whether snow (cm) accounts for at least half of
// precipitation (mm of water): Open-Meteo converts 7 cm of snow to 10 mm water.
func SnowShare(cm, mm float64) bool {
	return !math.IsNaN(cm) && !math.IsNaN(mm) && cm > 0 && cm*10/7 >= mm/2
}

// WMOText translates an Open-Meteo WMO weather interpretation code.
func WMOText(code int) string {
	switch code {
	case -1:
		return "–"
	case 0:
		return "Clear sky"
	case 1:
		return "Mainly clear"
	case 2:
		return "Partly cloudy"
	case 3:
		return "Overcast"
	case 45:
		return "Fog"
	case 48:
		return "Rime fog"
	case 51:
		return "Light drizzle"
	case 53:
		return "Drizzle"
	case 55:
		return "Dense drizzle"
	case 56, 57:
		return "Freezing drizzle"
	case 61:
		return "Light rain"
	case 63:
		return "Moderate rain"
	case 65:
		return "Heavy rain"
	case 66, 67:
		return "Freezing rain"
	case 71:
		return "Light snow"
	case 73:
		return "Moderate snow"
	case 75:
		return "Heavy snow"
	case 77:
		return "Snow grains"
	case 80:
		return "Light showers"
	case 81:
		return "Rain showers"
	case 82:
		return "Heavy showers"
	case 85:
		return "Light snow showers"
	case 86:
		return "Snow showers"
	case 95:
		return "Thunderstorm"
	case 96, 99:
		return "Thunderstorm + hail"
	default:
		return fmt.Sprintf("WMO %d", code)
	}
}
