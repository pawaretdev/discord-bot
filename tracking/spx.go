package tracking

import (
	"context"
	"net/http"
	"net/url"
	"regexp"
	"time"
)

const spxTrackingURL = "https://spx.co.th/api/v2/fleet_order/tracking/search"

// SPX numbers are prefixed SPXTH, followed by 10-16 alphanumeric characters.
var spxPattern = regexp.MustCompile(`^SPXTH[0-9A-Z]{10,16}$`)

type spxRecord struct {
	Message       string `json:"message"`
	Description   string `json:"description"`
	ActualTime    int64  `json:"actual_time"`
	CurrentStatus string `json:"current_status"`
	Status        string `json:"status"`
}

type spxResponse struct {
	Data *struct {
		SlsTrackingNumber string      `json:"sls_tracking_number"`
		CurrentStatus     string      `json:"current_status"`
		Records           []spxRecord `json:"records"`
	} `json:"data"`
}

type SPXCarrier struct {
	client *http.Client
	url    string
}

func NewSPX(client *http.Client) *SPXCarrier {
	return &SPXCarrier{client: client, url: spxTrackingURL}
}

func (c *SPXCarrier) Code() CarrierCode          { return SPX }
func (c *SPXCarrier) Matches(number string) bool { return spxPattern.MatchString(number) }
func (c *SPXCarrier) IsConfigured() bool         { return true }

func (c *SPXCarrier) Track(ctx context.Context, trackingNumber string) (*Result, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet,
		c.url+"?"+url.Values{"sls_tracking_number": {trackingNumber}}.Encode(), nil)
	if err != nil {
		return nil, err
	}

	var data spxResponse
	if err := doJSON(c.client, req, &data); err != nil {
		return nil, err
	}
	// SPX answers 200 with an empty `data` object for numbers it does not know.
	if data.Data == nil || len(data.Data.Records) == 0 {
		return nil, nil
	}
	records := data.Data.Records

	// SPX orders records oldest-first; flip them so the latest scan leads.
	events := make([]Event, 0, len(records))
	for i := len(records) - 1; i >= 0; i-- {
		r := records[i]
		events = append(events, Event{
			Message:    firstNonEmpty(r.Message, r.Description, r.Status, "-"),
			OccurredAt: spxTimestamp(r.ActualTime),
		})
	}

	return &Result{
		Carrier:        SPX,
		TrackingNumber: firstNonEmpty(data.Data.SlsTrackingNumber, trackingNumber),
		Status:         firstNonEmpty(data.Data.CurrentStatus, records[len(records)-1].CurrentStatus, "-"),
		Events:         events,
	}, nil
}

var thaiTime = time.FixedZone("ICT", 7*60*60)

// spxTimestamp formats SPX unix seconds in Thai time, like the other carriers report.
func spxTimestamp(actualTime int64) string {
	if actualTime == 0 {
		return "-"
	}
	return time.Unix(actualTime, 0).In(thaiTime).Format(time.DateTime)
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}
