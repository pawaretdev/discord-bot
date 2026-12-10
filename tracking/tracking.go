// Package tracking looks up parcel status across Thai carriers.
package tracking

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"strings"
	"sync"
	"unicode"
)

type CarrierCode string

const (
	Flash        CarrierCode = "flash"
	SPX          CarrierCode = "spx"
	ThailandPost CarrierCode = "thailand-post"
)

// Codes lists every carrier in display order.
var Codes = []CarrierCode{Flash, SPX, ThailandPost}

var Labels = map[CarrierCode]string{
	Flash:        "Flash Express",
	SPX:          "SPX Express (Shopee)",
	ThailandPost: "Thailand Post",
}

type Event struct {
	// Human readable description of what happened.
	Message string
	// "YYYY-MM-DD HH:MM:SS" in Thai time, or the carrier's raw value if unparseable.
	OccurredAt string
	// Where the scan happened, when the carrier reports it.
	Location string
}

type Result struct {
	Carrier        CarrierCode
	TrackingNumber string
	// Current status text, in the carrier's own wording.
	Status      string
	Origin      string
	Destination string
	Events      []Event
}

// Carrier returns a nil Result when it has no record of the parcel, so the
// service can keep asking other candidates instead of failing the lookup.
type Carrier interface {
	Code() CarrierCode
	// Matches reports whether the number looks like one this carrier issues.
	Matches(trackingNumber string) bool
	// IsConfigured is false when the carrier lacks credentials and must be skipped.
	IsConfigured() bool
	Track(ctx context.Context, trackingNumber string) (*Result, error)
}

type Lookup struct {
	Result *Result
	// Carriers we actually asked, for a useful "not found" message.
	Attempted []CarrierCode
	// Carriers skipped because they lack credentials.
	Unconfigured []CarrierCode
}

type Service struct {
	carriers []Carrier
}

func NewService(carriers ...Carrier) *Service {
	return &Service{carriers: carriers}
}

// Normalize strips spaces and dashes so pasted numbers match carrier patterns.
func Normalize(trackingNumber string) string {
	return strings.ToUpper(strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) || r == '-' {
			return -1
		}
		return r
	}, trackingNumber))
}

// Track asks every candidate carrier at once and returns the first one, in
// likelihood order, that knows the parcel. An empty forced code means auto-detect.
func (s *Service) Track(ctx context.Context, rawTrackingNumber string, forced CarrierCode) Lookup {
	trackingNumber := Normalize(rawTrackingNumber)

	var candidates []Carrier
	if forced != "" {
		for _, c := range s.carriers {
			if c.Code() == forced {
				candidates = append(candidates, c)
			}
		}
	} else {
		candidates = s.pickCandidates(trackingNumber)
	}

	lookup := Lookup{Attempted: []CarrierCode{}, Unconfigured: []CarrierCode{}}
	var usable []Carrier
	for _, c := range candidates {
		if c.IsConfigured() {
			usable = append(usable, c)
			lookup.Attempted = append(lookup.Attempted, c.Code())
		} else {
			lookup.Unconfigured = append(lookup.Unconfigured, c.Code())
		}
	}

	results := make([]*Result, len(usable))
	var wg sync.WaitGroup
	for i, c := range usable {
		wg.Add(1)
		go func(i int, c Carrier) {
			defer wg.Done()
			result, err := c.Track(ctx, trackingNumber)
			if err != nil {
				log.Printf("WARN %s lookup failed for %s: %v", c.Code(), trackingNumber, err)
				return
			}
			results[i] = result
		}(i, c)
	}
	wg.Wait()

	for _, result := range results {
		if result != nil {
			lookup.Result = result
			break
		}
	}
	return lookup
}

// pickCandidates puts format matches first; everything else is a fallback sweep.
func (s *Service) pickCandidates(trackingNumber string) []Carrier {
	var matched, rest []Carrier
	for _, c := range s.carriers {
		if c.Matches(trackingNumber) {
			matched = append(matched, c)
		} else {
			rest = append(rest, c)
		}
	}
	return append(matched, rest...)
}

// doJSON sends the request and decodes a 2xx JSON body into out.
func doJSON(client *http.Client, req *http.Request, out any) error {
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return fmt.Errorf("%s %s: status %d: %s", req.Method, req.URL.Host, resp.StatusCode, body)
	}
	return json.NewDecoder(resp.Body).Decode(out)
}
