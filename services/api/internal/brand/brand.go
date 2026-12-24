// Package brand exposes brand strings to the Go API.
//
// The source of truth is packages/brand/brand.json at the repo root. A copy
// lives here so the API can be built on its own (e.g. Railway with root
// directory services/api). scripts/gen.ps1 refreshes the copy, and
// TestBrandInSync fails if the two files drift.
package brand

import (
	_ "embed"
	"encoding/json"
	"regexp"
)

//go:embed brand.json
var raw []byte

type Brand struct {
	Name              string `json:"name"`
	ShortName         string `json:"shortName"`
	BookingCodePrefix string `json:"bookingCodePrefix"`
	SupportEmail      string `json:"supportEmail"`
	WebsiteURL        string `json:"websiteUrl"`
}

var current = mustParse(raw)

var prefixRe = regexp.MustCompile(`^[A-Z]{2,5}$`)

func mustParse(b []byte) Brand {
	var br Brand
	if err := json.Unmarshal(b, &br); err != nil {
		panic("brand.json: " + err.Error())
	}
	if br.BookingCodePrefix == "" {
		br.BookingCodePrefix = "BKS"
	}
	if !prefixRe.MatchString(br.BookingCodePrefix) {
		panic("brand.json: bookingCodePrefix must be 2-5 uppercase letters")
	}
	return br
}

// Get returns the brand configuration.
func Get() Brand { return current }
