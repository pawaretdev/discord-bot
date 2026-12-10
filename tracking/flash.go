package tracking

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"regexp"
	"strings"
)

const flashTrackingURL = "https://www.flashexpress.co.th/webApi/tools/tracking"

// Flash sits behind a WAF that resets the connection when the User-Agent looks
// like an HTTP client library, so we present a browser one instead.
const browserUserAgent = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/125.0.0.0 Safari/537.36"

// Flash numbers look like TH0201967GX04B: "TH" + 12 alphanumeric characters.
var flashPattern = regexp.MustCompile(`^TH[0-9A-Z]{12}$`)

// Flash appends the scan location to every message as ",【district】,【province】".
var flashLocationSuffix = regexp.MustCompile(`(?:\s*[,，]\s*【[^】]*】)+\s*$`)

var flashBrackets = regexp.MustCompile(`【\s*([^】]*?)\s*】`)

type flashResponse struct {
	Data *struct {
		List []struct {
			PnoDisplay      string `json:"pno_display"`
			StateText       string `json:"state_text"`
			SrcProvinceName string `json:"src_province_name"`
			DstProvinceName string `json:"dst_province_name"`
			Routes          []struct {
				Message  string `json:"message"`
				RoutedAt string `json:"routed_at"`
			} `json:"routes"`
		} `json:"list"`
	} `json:"data"`
}

type FlashCarrier struct {
	client *http.Client
	url    string
}

func NewFlash(client *http.Client) *FlashCarrier {
	return &FlashCarrier{client: client, url: flashTrackingURL}
}

func (c *FlashCarrier) Code() CarrierCode          { return Flash }
func (c *FlashCarrier) Matches(number string) bool { return flashPattern.MatchString(number) }
func (c *FlashCarrier) IsConfigured() bool         { return true }

func (c *FlashCarrier) Track(ctx context.Context, trackingNumber string) (*Result, error) {
	body, _ := json.Marshal(map[string]string{"search": trackingNumber})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.url, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", browserUserAgent)

	var data flashResponse
	if err := doJSON(c.client, req, &data); err != nil {
		return nil, err
	}
	if data.Data == nil || len(data.Data.List) == 0 {
		return nil, nil
	}
	parcel := data.Data.List[0]

	// Flash returns routes newest-first, which is the order we present them in.
	events := make([]Event, 0, len(parcel.Routes))
	for _, route := range parcel.Routes {
		events = append(events, flashEvent(route.Message, route.RoutedAt))
	}

	number := parcel.PnoDisplay
	if number == "" {
		number = trackingNumber
	}
	return &Result{
		Carrier:        Flash,
		TrackingNumber: number,
		Status:         parcel.StateText,
		Origin:         parcel.SrcProvinceName,
		Destination:    parcel.DstProvinceName,
		Events:         events,
	}, nil
}

// flashEvent turns "พัสดุถึงสาขา【X】,【อำเภอ】,【จังหวัด】" into message "พัสดุถึงสาขา X"
// and location "อำเภอ, จังหวัด".
func flashEvent(message, routedAt string) Event {
	var location string
	if suffix := flashLocationSuffix.FindString(message); suffix != "" {
		message = strings.TrimSpace(strings.TrimSuffix(message, suffix))
		parts := flashBrackets.FindAllStringSubmatch(suffix, -1)
		names := make([]string, 0, len(parts))
		for _, part := range parts {
			names = append(names, part[1])
		}
		location = strings.Join(names, ", ")
	}
	message = strings.Join(strings.Fields(flashBrackets.ReplaceAllString(message, " $1 ")), " ")
	return Event{Message: message, OccurredAt: routedAt, Location: location}
}
