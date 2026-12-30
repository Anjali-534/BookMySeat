package flight

import (
	_ "embed"
	"encoding/csv"
	"sort"
	"strconv"
	"strings"
)

// airports.csv: Indian airports with an IATA code and scheduled service, from
// OurAirports (public domain, https://ourairports.com/data/, December 2026).
// City names and old names (aliases) are tidied by hand.
//
//go:embed airports.csv
var airportsCSV string

type Airport struct {
	Code    string `json:"code"` // IATA
	City    string `json:"city"`
	State   string `json:"state"`
	Name    string `json:"name"`
	Popular bool   `json:"popular"`

	lat, lon float64
	aliases  []string
}

var (
	airports   = loadAirports(airportsCSV)
	airportIdx = func() map[string]Airport {
		m := make(map[string]Airport, len(airports))
		for _, a := range airports {
			m[a.Code] = a
		}
		return m
	}()
)

func loadAirports(s string) []Airport {
	rows, err := csv.NewReader(strings.NewReader(s)).ReadAll()
	if err != nil {
		panic("flight: airports.csv: " + err.Error())
	}
	out := make([]Airport, 0, len(rows))
	for _, r := range rows[1:] {
		lat, e1 := strconv.ParseFloat(r[4], 64)
		lon, e2 := strconv.ParseFloat(r[5], 64)
		if e1 != nil || e2 != nil {
			panic("flight: airports.csv: bad position for " + r[0])
		}
		a := Airport{Code: r[0], City: r[1], State: r[2], Name: r[3], Popular: r[6] == "1", lat: lat, lon: lon}
		if r[7] != "" {
			a.aliases = strings.Split(r[7], ";")
		}
		out = append(out, a)
	}
	return out
}

// AirportByCode looks an airport up by its IATA code.
func AirportByCode(code string) (Airport, bool) {
	a, ok := airportIdx[strings.ToUpper(strings.TrimSpace(code))]
	return a, ok
}

// FindAirports is the autocomplete: by code, city (old names too), airport
// name or state. An empty query returns the popular ones.
func FindAirports(query string, limit int) []Airport {
	q := strings.ToLower(strings.Join(strings.Fields(query), " "))
	type hit struct {
		a     Airport
		score int
	}
	var hits []hit
	for _, a := range airports {
		s := score(a, q)
		if s > 0 {
			hits = append(hits, hit{a, s})
		}
	}
	sort.SliceStable(hits, func(i, j int) bool {
		if hits[i].score != hits[j].score {
			return hits[i].score > hits[j].score
		}
		if hits[i].a.Popular != hits[j].a.Popular {
			return hits[i].a.Popular
		}
		return hits[i].a.City < hits[j].a.City
	})
	out := make([]Airport, 0, min(limit, len(hits)))
	for _, h := range hits {
		if len(out) == limit {
			break
		}
		out = append(out, h.a)
	}
	return out
}

func score(a Airport, q string) int {
	if q == "" {
		if a.Popular {
			return 1
		}
		return 0
	}
	city := strings.ToLower(a.City)
	names := append([]string{city}, a.aliases...)
	best := 0
	if strings.ToLower(a.Code) == q {
		best = 100
	}
	for i, n := range names {
		switch {
		case n == q:
			best = max(best, 90-min(i, 1))
		case strings.HasPrefix(n, q):
			best = max(best, 80-min(i, 1))
		case len(q) >= 3 && strings.Contains(n, " "+q):
			best = max(best, 60)
		}
	}
	if best == 0 && len(q) >= 3 {
		switch {
		case strings.HasPrefix(strings.ToLower(a.State), q):
			best = 30
		case strings.Contains(strings.ToLower(a.Name), q):
			best = 20
		}
	}
	return best
}
