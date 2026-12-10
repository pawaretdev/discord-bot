package tracking

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"regexp"
	"strconv"
	"sync"
	"time"
)

const (
	thailandPostTokenURL = "https://trackapi.thailandpost.co.th/post/api/v1/authenticate/token"
	thailandPostTrackURL = "https://trackapi.thailandpost.co.th/post/api/v1/track"
)

// EMS/registered mail: 2 letters + 9 digits + "TH", e.g. EY145587896TH.
var thailandPostPattern = regexp.MustCompile(`^[A-Z]{2}[0-9]{9}TH$`)

// Refresh a little early so an in-flight request never races the expiry.
const tokenExpirySafety = time.Hour

// Thai dates arrive in the Buddhist era, which runs 543 years ahead.
const buddhistEraOffsetYears = 543

// Thailand Post status dates look like "09/05/2569 17:36:43+07:00".
var thaiDatePattern = regexp.MustCompile(`^(\d{2}/\d{2}/)(\d{4})( .+)$`)

type thailandPostItem struct {
	Barcode           string `json:"barcode"`
	StatusDescription string `json:"status_description"`
	StatusDate        string `json:"status_date"`
	Location          string `json:"location"`
}

type ThailandPostCarrier struct {
	client   *http.Client
	apiKey   string
	tokenURL string
	trackURL string

	mu             sync.Mutex
	accessToken    string
	tokenExpiresAt time.Time
}

func NewThailandPost(client *http.Client, apiKey string) *ThailandPostCarrier {
	return &ThailandPostCarrier{client: client, apiKey: apiKey, tokenURL: thailandPostTokenURL, trackURL: thailandPostTrackURL}
}

func (c *ThailandPostCarrier) Code() CarrierCode { return ThailandPost }
func (c *ThailandPostCarrier) Matches(number string) bool {
	return thailandPostPattern.MatchString(number)
}
func (c *ThailandPostCarrier) IsConfigured() bool { return c.apiKey != "" }

func (c *ThailandPostCarrier) Track(ctx context.Context, trackingNumber string) (*Result, error) {
	token, err := c.getAccessToken(ctx)
	if err != nil {
		return nil, err
	}

	body, _ := json.Marshal(map[string]any{"status": "all", "language": "TH", "barcode": []string{trackingNumber}})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.trackURL, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Token "+token)

	var data struct {
		Response struct {
			Items map[string][]thailandPostItem `json:"items"`
		} `json:"response"`
	}
	if err := doJSON(c.client, req, &data); err != nil {
		return nil, err
	}

	items := data.Response.Items[trackingNumber]
	if len(items) == 0 {
		return nil, nil
	}

	// Thailand Post returns items oldest-first; newest scan leads our output.
	events := make([]Event, 0, len(items))
	for i := len(items) - 1; i >= 0; i-- {
		item := items[i]
		events = append(events, Event{
			Message:    firstNonEmpty(item.StatusDescription, "-"),
			OccurredAt: thaiTimestamp(item.StatusDate),
			Location:   item.Location,
		})
	}

	latest := items[len(items)-1]
	return &Result{
		Carrier:        ThailandPost,
		TrackingNumber: firstNonEmpty(latest.Barcode, trackingNumber),
		Status:         firstNonEmpty(latest.StatusDescription, "-"),
		Destination:    latest.Location,
		Events:         events,
	}, nil
}

// getAccessToken exchanges the static API key for a token. Thailand Post
// issues these for 30 days, so we hold on to one until it nears expiry.
func (c *ThailandPostCarrier) getAccessToken(ctx context.Context) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.accessToken != "" && time.Now().Before(c.tokenExpiresAt) {
		return c.accessToken, nil
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.tokenURL, bytes.NewReader([]byte("{}")))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Token "+c.apiKey)

	var data struct {
		Token  string `json:"token"`
		Expire string `json:"expire"`
	}
	if err := doJSON(c.client, req, &data); err != nil {
		return "", err
	}
	if data.Token == "" {
		return "", errors.New("thailand post did not return an access token")
	}

	c.accessToken = data.Token
	c.tokenExpiresAt = resolveExpiry(data.Expire)
	log.Print("Obtained a new Thailand Post access token")
	return c.accessToken, nil
}

func resolveExpiry(expire string) time.Time {
	for _, layout := range []string{"2006-01-02 15:04:05-07:00", time.RFC3339} {
		if t, err := time.Parse(layout, expire); err == nil {
			return t.Add(-tokenExpirySafety)
		}
	}
	// Fall back to a conservative day if the API omits a usable expiry.
	return time.Now().Add(24 * time.Hour)
}

// thaiTimestamp converts a Buddhist era date to the Gregorian format the other
// carriers use. The year is shifted before parsing so 29 Feb of a leap year
// survives. Unparseable input is returned as is.
func thaiTimestamp(statusDate string) string {
	if statusDate == "" {
		return "-"
	}
	m := thaiDatePattern.FindStringSubmatch(statusDate)
	if m == nil {
		return statusDate
	}
	year, _ := strconv.Atoi(m[2])
	t, err := time.Parse("02/01/2006 15:04:05-07:00", m[1]+strconv.Itoa(year-buddhistEraOffsetYears)+m[3])
	if err != nil {
		return statusDate
	}
	return t.Format(time.DateTime)
}
