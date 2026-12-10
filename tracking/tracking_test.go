package tracking

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
)

// ==================== Service ====================

type fakeCarrier struct {
	code       CarrierCode
	matches    bool
	configured bool
	result     *Result
	err        error
	calls      int32
}

func (f *fakeCarrier) Code() CarrierCode   { return f.code }
func (f *fakeCarrier) Matches(string) bool { return f.matches }
func (f *fakeCarrier) IsConfigured() bool  { return f.configured }
func (f *fakeCarrier) Track(context.Context, string) (*Result, error) {
	atomic.AddInt32(&f.calls, 1)
	return f.result, f.err
}

var flashResult = &Result{Carrier: Flash, TrackingNumber: "TH0201967GX04B", Status: "ระหว่างการขนส่ง"}

func newFakes() (*fakeCarrier, *fakeCarrier, *fakeCarrier, *Service) {
	flash := &fakeCarrier{code: Flash, configured: true}
	spx := &fakeCarrier{code: SPX, configured: true}
	tp := &fakeCarrier{code: ThailandPost, configured: true}
	return flash, spx, tp, NewService(flash, spx, tp)
}

func TestNormalize(t *testing.T) {
	if got := Normalize(" th0201967-gx04b\r\u00a0"); got != "TH0201967GX04B" {
		t.Fatalf("got %q", got)
	}
}

func TestTrackReturnsMatchingCarrierResult(t *testing.T) {
	flash, _, _, svc := newFakes()
	flash.matches, flash.result = true, flashResult

	if got := svc.Track(context.Background(), "TH0201967GX04B", "").Result; got != flashResult {
		t.Fatalf("got %+v", got)
	}
}

func TestTrackFallsBackToNonMatchingCarriers(t *testing.T) {
	_, spx, _, svc := newFakes()
	spx.result = flashResult

	lookup := svc.Track(context.Background(), "WEIRD123", "")
	if lookup.Result != flashResult || len(lookup.Attempted) != 3 {
		t.Fatalf("got %+v", lookup)
	}
}

func TestTrackOnlyQueriesForcedCarrier(t *testing.T) {
	flash, _, tp, svc := newFakes()

	lookup := svc.Track(context.Background(), "TH0201967GX04B", SPX)
	if flash.calls != 0 || tp.calls != 0 || !reflect.DeepEqual(lookup.Attempted, []CarrierCode{SPX}) {
		t.Fatalf("got %+v", lookup)
	}
}

func TestTrackSkipsUnconfiguredCarriers(t *testing.T) {
	_, _, tp, svc := newFakes()
	tp.matches, tp.configured = true, false

	lookup := svc.Track(context.Background(), "EY145587896TH", "")
	if tp.calls != 0 || !reflect.DeepEqual(lookup.Unconfigured, []CarrierCode{ThailandPost}) {
		t.Fatalf("got %+v", lookup)
	}
}

func TestTrackSurvivesCarrierError(t *testing.T) {
	flash, spx, _, svc := newFakes()
	flash.matches, flash.err = true, errors.New("flash is down")
	spx.result = flashResult

	if got := svc.Track(context.Background(), "TH0201967GX04B", "").Result; got != flashResult {
		t.Fatalf("got %+v", got)
	}
}

// ==================== Patterns ====================

func TestPatterns(t *testing.T) {
	cases := []struct {
		carrier Carrier
		accept  []string
		reject  []string
	}{
		{NewFlash(nil), []string{"TH0201967GX04B"}, []string{"EY145587896TH", "SPXTH046857123456", "TH123"}},
		{NewSPX(nil), []string{"SPXTH046857123456"}, []string{"TH0201967GX04B", "SPXTH123"}},
		{NewThailandPost(nil, "k"), []string{"EY145587896TH", "ED123456789TH"}, []string{"TH0201967GX04B", "SPXTH046857123456", "EY14558789TH"}},
	}
	for _, c := range cases {
		for _, v := range c.accept {
			if !c.carrier.Matches(v) {
				t.Errorf("%s should accept %s", c.carrier.Code(), v)
			}
		}
		for _, v := range c.reject {
			if c.carrier.Matches(v) {
				t.Errorf("%s should reject %s", c.carrier.Code(), v)
			}
		}
	}
}

// ==================== Carriers over HTTP ====================

func serve(t *testing.T, handler http.HandlerFunc) *httptest.Server {
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	return srv
}

func TestFlashMapsParcel(t *testing.T) {
	srv := serve(t, func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.Header.Get("User-Agent"), "Mozilla/") {
			t.Errorf("missing browser User-Agent")
		}
		w.Write([]byte(`{"code":1,"data":{"list":[{"pno_display":"TH0201967GX04B","state_text":"ระหว่างการขนส่ง",
			"src_province_name":"เชียงราย","dst_province_name":"สมุทรปราการ",
			"routes":[{"message":"in transit","routed_at":"2026-09-21 20:29:36"}]}]}}`))
	})
	c := NewFlash(srv.Client())
	c.url = srv.URL

	got, err := c.Track(context.Background(), "TH0201967GX04B")
	want := &Result{
		Carrier: Flash, TrackingNumber: "TH0201967GX04B", Status: "ระหว่างการขนส่ง",
		Origin: "เชียงราย", Destination: "สมุทรปราการ",
		Events: []Event{{Message: "in transit", OccurredAt: "2026-09-21 20:29:36"}},
	}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v, %v", got, err)
	}
}

func TestFlashReturnsNilWhenUnknown(t *testing.T) {
	srv := serve(t, func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"code":1,"data":{"error_search":["TH9999999XX99Z"],"list":[]}}`))
	})
	c := NewFlash(srv.Client())
	c.url = srv.URL

	if got, err := c.Track(context.Background(), "TH9999999XX99Z"); got != nil || err != nil {
		t.Fatalf("got %+v, %v", got, err)
	}
}

func TestSPXReversesRecordsInThaiTime(t *testing.T) {
	srv := serve(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("sls_tracking_number") != "SPXTH046857123456" {
			t.Errorf("bad query %s", r.URL.RawQuery)
		}
		w.Write([]byte(`{"retcode":0,"data":{"sls_tracking_number":"SPXTH046857123456","current_status":"Delivered",
			"records":[{"message":"picked up","actual_time":1758470400},{"description":"delivered","actual_time":1758474000}]}}`))
	})
	c := NewSPX(srv.Client())
	c.url = srv.URL

	got, err := c.Track(context.Background(), "SPXTH046857123456")
	want := []Event{
		{Message: "delivered", OccurredAt: "2025-09-22 00:00:00"},
		{Message: "picked up", OccurredAt: "2025-09-21 23:00:00"},
	}
	if err != nil || got.Status != "Delivered" || !reflect.DeepEqual(got.Events, want) {
		t.Fatalf("got %+v, %v", got, err)
	}
}

func TestNon2xxIsAnError(t *testing.T) {
	srv := serve(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	})
	c := NewSPX(srv.Client())
	c.url = srv.URL

	if got, err := c.Track(context.Background(), "SPXTH046857123456"); err == nil {
		t.Fatalf("expected an error, got %+v", got)
	}
}

func newThailandPostServer(t *testing.T, items string) (*ThailandPostCarrier, *int32) {
	var tokenCalls int32
	srv := serve(t, func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/token") {
			atomic.AddInt32(&tokenCalls, 1)
			if r.Header.Get("Authorization") != "Token api-key" {
				t.Errorf("bad token auth header %q", r.Header.Get("Authorization"))
			}
			w.Write([]byte(`{"token":"jwt-token","expire":"2099-10-22 01:39:09+07:00"}`))
			return
		}
		if r.Header.Get("Authorization") != "Token jwt-token" {
			t.Errorf("bad track auth header %q", r.Header.Get("Authorization"))
		}
		w.Write([]byte(`{"response":{"items":` + items + `}}`))
	})
	c := NewThailandPost(srv.Client(), "api-key")
	c.tokenURL, c.trackURL = srv.URL+"/token", srv.URL+"/track"
	return c, &tokenCalls
}

func TestThailandPostConvertsBuddhistDatesNewestFirst(t *testing.T) {
	c, _ := newThailandPostServer(t, `{"ED123456789TH":[
		{"barcode":"ED123456789TH","status_description":"อยู่ระหว่างการนำจ่าย","status_date":"09/05/2569 17:36:43+07:00","location":"เลย"},
		{"barcode":"ED123456789TH","status_description":"นำจ่ายสำเร็จ","status_date":"09/09/2569 16:07:58+07:00","location":"เทพารักษ์"}]}`)

	got, err := c.Track(context.Background(), "ED123456789TH")
	want := &Result{
		Carrier: ThailandPost, TrackingNumber: "ED123456789TH", Status: "นำจ่ายสำเร็จ", Destination: "เทพารักษ์",
		Events: []Event{
			{Message: "นำจ่ายสำเร็จ", OccurredAt: "2026-09-09 16:07:58", Location: "เทพารักษ์"},
			{Message: "อยู่ระหว่างการนำจ่าย", OccurredAt: "2026-05-09 17:36:43", Location: "เลย"},
		},
	}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v, %v", got, err)
	}
}

func TestThailandPostReusesCachedToken(t *testing.T) {
	c, tokenCalls := newThailandPostServer(t, `{"ED123456789TH":[]}`)

	c.Track(context.Background(), "ED123456789TH")
	got, err := c.Track(context.Background(), "ED123456789TH")
	if *tokenCalls != 1 || got != nil || err != nil {
		t.Fatalf("token calls %d, got %+v, %v", *tokenCalls, got, err)
	}
}

func TestThaiTimestamp(t *testing.T) {
	cases := map[string]string{
		"29/02/2567 08:00:00+07:00": "2024-02-29 08:00:00", // leap day in a non-leap Buddhist year number
		"not a date":                "not a date",
		"":                          "-",
	}
	for in, want := range cases {
		if got := thaiTimestamp(in); got != want {
			t.Errorf("thaiTimestamp(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestFlashEventSplitsLocationAndDropsBrackets(t *testing.T) {
	cases := []struct{ in, message, location string }{
		{
			"ส่งต่อพัสดุจากสาขา【 BKK】 ไปยังสาขา【 SRN_SP-สำโรงเหนือ】,【บางพลี】,【สมุทรปราการ】",
			"ส่งต่อพัสดุจากสาขา BKK ไปยังสาขา SRN_SP-สำโรงเหนือ", "บางพลี, สมุทรปราการ",
		},
		{
			"นำส่งสำเร็จ เซ็นรับโดย【แผนกต้อนรับ(แผนกต้อนรับ)】 ขอบคุณที่ใช้บริการ Flash Express,【เมืองสมุทรปราการ】,【สมุทรปราการ】",
			"นำส่งสำเร็จ เซ็นรับโดย แผนกต้อนรับ(แผนกต้อนรับ) ขอบคุณที่ใช้บริการ Flash Express", "เมืองสมุทรปราการ, สมุทรปราการ",
		},
		{"in transit", "in transit", ""},
	}
	for _, c := range cases {
		got := flashEvent(c.in, "2026-09-23 06:09:59")
		if got.Message != c.message || got.Location != c.location {
			t.Errorf("flashEvent(%q) = %q / %q", c.in, got.Message, got.Location)
		}
	}
}
