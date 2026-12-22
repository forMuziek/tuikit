package weather

import (
	"math"
	"strings"
)

type LatLon struct{ Lat, Lon float64 }

type Place struct {
	Name string
	LatLon
}

// Coasts are neighbouring shores, islands, Lake Peipsi, and international
// borders in view, drawn faint so Latvia's border stays primary.
var Coasts = [][]LatLon{
	lithuaniaCoast,
	curonianSpit,
	estoniaCoast,
	saaremaaCoast,
	ruhnuPoly,
	abrukaPoly,
	peipsiPoly,
	estoniaRussiaBorder,
	russiaBelarusBorder,
	belarusLithuaniaBorder,
}

// Towns are in prominence order so map label placement favours major cities
// when labels would collide; UI lists that want alphabetical order sort a copy.
var Towns = []Place{
	{"Rīga", LatLon{56.949, 24.106}},
	{"Daugavpils", LatLon{55.875, 26.536}},
	{"Liepāja", LatLon{56.505, 21.011}},
	{"Ventspils", LatLon{57.394, 21.564}},
	{"Rēzekne", LatLon{56.510, 27.333}},
	{"Valmiera", LatLon{57.538, 25.426}},
	{"Jelgava", LatLon{56.651, 23.721}},
	{"Jēkabpils", LatLon{56.499, 25.857}},
	{"Kuldīga", LatLon{56.968, 21.968}},
	{"Talsi", LatLon{57.245, 22.589}},
	{"Madona", LatLon{56.854, 26.217}},
	{"Gulbene", LatLon{57.177, 26.753}},
	{"Cēsis", LatLon{57.312, 25.274}},
	{"Saldus", LatLon{56.664, 22.494}},
	{"Bauska", LatLon{56.408, 24.193}},
	{"Alūksne", LatLon{57.422, 27.047}},
	{"Ludza", LatLon{56.546, 27.719}},
	{"Krāslava", LatLon{55.895, 27.168}},
	{"Valka", LatLon{57.775, 26.019}},
	{"Limbaži", LatLon{57.513, 24.713}},
	{"Tukums", LatLon{56.967, 23.155}},
	{"Aizkraukle", LatLon{56.605, 25.255}},
	{"Kolka", LatLon{57.746, 22.590}},
	{"Ainaži", LatLon{57.864, 24.359}},
}

var (
	balticSeaPoly []LatLon
	latviaLakes   = [][]LatLon{
		{{56.74, 26.83}, {56.81, 26.84}, {56.82, 26.95}, {56.75, 26.94}}, // Lubāns
		{{56.29, 27.38}, {56.35, 27.40}, {56.35, 27.51}, {56.29, 27.49}}, // Rāzna
		{{57.69, 25.19}, {57.78, 25.20}, {57.78, 25.30}, {57.70, 25.29}}, // Burtnieks
		{{57.16, 22.10}, {57.24, 22.11}, {57.24, 22.21}, {57.16, 22.19}}, // Usma
	}
)

// Build the Baltic Sea + Gulf of Riga polygon from the actual coastline slices
// so sea stippling meets every shore without gaps or overlap.
func init() {
	balticSeaPoly = make([]LatLon, 0, len(lithuaniaCoast)+coastEnd+len(estoniaCoast)+6)
	balticSeaPoly = append(balticSeaPoly,
		LatLon{55.00, 19.00},
		LatLon{55.00, lithuaniaCoast[len(lithuaniaCoast)-1].Lon},
	)
	for i := len(lithuaniaCoast) - 1; i >= 0; i-- {
		balticSeaPoly = append(balticSeaPoly, lithuaniaCoast[i])
	}
	balticSeaPoly = append(balticSeaPoly, Border[1:coastEnd+1]...)
	balticSeaPoly = append(balticSeaPoly, estoniaCoast[1:]...)
	balticSeaPoly = append(balticSeaPoly,
		LatLon{58.70, estoniaCoast[len(estoniaCoast)-1].Lon},
		LatLon{58.70, 19.00},
	)
}

func pointInPoly(lat, lon float64, poly []LatLon) bool {
	n := len(poly)
	if n < 3 {
		return false
	}
	inside := false
	j := n - 1
	for i := range n {
		yi, xi := poly[i].Lat, poly[i].Lon
		yj, xj := poly[j].Lat, poly[j].Lon
		if (yi > lat) != (yj > lat) {
			if lon < (xj-xi)*(lat-yi)/(yj-yi)+xi {
				inside = !inside
			}
		}
		j = i
	}
	return inside
}

// IsWater reports whether (lat, lon) lies in the Baltic Sea, the Gulf of Riga,
// Lake Peipsi, or one of Latvia's major inland lakes.
func IsWater(lat, lon float64) bool {
	if pointInPoly(lat, lon, Border) {
		for _, lake := range latviaLakes {
			if pointInPoly(lat, lon, lake) {
				return true
			}
		}
		return false
	}
	if pointInPoly(lat, lon, peipsiPoly) {
		return true
	}
	if pointInPoly(lat, lon, balticSeaPoly) {
		if pointInPoly(lat, lon, saaremaaPoly) ||
			pointInPoly(lat, lon, ruhnuPoly) ||
			pointInPoly(lat, lon, abrukaPoly) {
			return false
		}
		return true
	}
	return false
}

// NearestTown returns the index in Towns closest to p and its distance in km.
func NearestTown(p LatLon) (int, float64) {
	best, dist := 0, math.Inf(1)
	cosLat := math.Cos(p.Lat * math.Pi / 180)
	for i, t := range Towns {
		dy := (t.Lat - p.Lat) * 111.2
		dx := (t.Lon - p.Lon) * 111.2 * cosLat
		if d := math.Hypot(dx, dy); d < dist {
			best, dist = i, d
		}
	}
	return best, dist
}

var foldLatvian = strings.NewReplacer(
	"ā", "a", "č", "c", "ē", "e", "ģ", "g", "ī", "i",
	"ķ", "k", "ļ", "l", "ņ", "n", "š", "s", "ū", "u", "ž", "z",
)

func foldName(s string) string {
	return foldLatvian.Replace(strings.ToLower(strings.TrimSpace(s)))
}

// FindCity matches a town in Towns case- and diacritic-insensitively: exact
// match first, then prefix, then substring.
func FindCity(query string) (Place, bool) {
	q := foldName(query)
	if q == "" {
		return Place{}, false
	}
	for _, t := range Towns {
		if foldName(t.Name) == q {
			return t, true
		}
	}
	for _, t := range Towns {
		if strings.HasPrefix(foldName(t.Name), q) {
			return t, true
		}
	}
	for _, t := range Towns {
		if strings.Contains(foldName(t.Name), q) {
			return t, true
		}
	}
	return Place{}, false
}
