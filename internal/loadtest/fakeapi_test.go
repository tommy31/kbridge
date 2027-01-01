package loadtest

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

// newTestAPI starts a fake API with cfg and stops it when the test ends.
func newTestAPI(t *testing.T, cfg FakeConfig) *FakeAPI {
	t.Helper()
	f, err := NewFakeAPI(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(f.Close)
	return f
}

// call sends one request to the API and returns its status, body and headers.
func call(t *testing.T, f *FakeAPI, method, path, body string) (int, []byte, http.Header) {
	t.Helper()
	req, err := http.NewRequestWithContext(context.Background(), method, f.URL()+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	resp, err := f.srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode, raw, resp.Header
}

// TestFakeConfigValidate rejects the settings the fake API cannot honour.
func TestFakeConfigValidate(t *testing.T) {
	cases := map[string]struct {
		cfg     FakeConfig
		wantErr bool
	}{
		"zero":            {cfg: FakeConfig{}},
		"all set":         {cfg: FakeConfig{Latency: time.Millisecond, QuotaRPS: 3, ErrorRate: 0.5, Seed: 7}},
		"negative lat":    {cfg: FakeConfig{Latency: -time.Second}, wantErr: true},
		"negative quota":  {cfg: FakeConfig{QuotaRPS: -1}, wantErr: true},
		"error rate one":  {cfg: FakeConfig{ErrorRate: 1}, wantErr: true},
		"negative errors": {cfg: FakeConfig{ErrorRate: -0.1}, wantErr: true},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := NewFakeAPI(tc.cfg)
			if (err != nil) != tc.wantErr {
				t.Fatalf("NewFakeAPI error = %v, want error %v", err, tc.wantErr)
			}
		})
	}
}

// TestCRUDLifecycle walks through the create, read, update, list and delete calls of an item.
func TestCRUDLifecycle(t *testing.T) {
	f := newTestAPI(t, FakeConfig{})
	status, body, _ := call(t, f, http.MethodPost, "/items", `{"name":"a","size":3}`)
	if status != http.StatusCreated {
		t.Fatalf("create status %d: %s", status, body)
	}
	var created wireItem
	if err := json.Unmarshal(body, &created); err != nil || created.ID == "" {
		t.Fatalf("create body %s: %v", body, err)
	}
	path := "/items/" + created.ID
	if status, _, _ := call(t, f, http.MethodGet, path, ""); status != http.StatusOK {
		t.Fatalf("read status %d", status)
	}
	if status, _, _ := call(t, f, http.MethodPatch, path, `{"size":9}`); status != http.StatusOK {
		t.Fatalf("update status %d", status)
	}
	if _, body, _ := call(t, f, http.MethodGet, "/items", ""); !strings.Contains(string(body), `"size":9`) {
		t.Fatalf("list does not show the update: %s", body)
	}
	if status, _, _ := call(t, f, http.MethodDelete, path, ""); status != http.StatusNoContent {
		t.Fatalf("delete status %d", status)
	}
	if status, _, _ := call(t, f, http.MethodGet, path, ""); status != http.StatusNotFound {
		t.Fatalf("read after delete status %d, want 404", status)
	}
	if status, _, _ := call(t, f, http.MethodDelete, path, ""); status != http.StatusNotFound {
		t.Fatalf("second delete status %d, want 404", status)
	}
	if status, _, _ := call(t, f, http.MethodPatch, "/items/missing", `{"size":1}`); status != http.StatusNotFound {
		t.Fatalf("update of a missing item status %d, want 404", status)
	}
}

// TestRefusedRequests answers unknown paths, unsupported methods and bad bodies with their status.
func TestRefusedRequests(t *testing.T) {
	f := newTestAPI(t, FakeConfig{})
	cases := []struct {
		method, path, body string
		want               int
	}{
		{http.MethodGet, "/widgets", "", http.StatusNotFound},
		{http.MethodPut, "/items/x", "", http.StatusMethodNotAllowed},
		{http.MethodPost, "/items", "{not json", http.StatusBadRequest},
		{http.MethodPatch, "/items/x", "{not json", http.StatusBadRequest},
		{http.MethodGet, "/items/a/b", "", http.StatusMethodNotAllowed},
	}
	for _, tc := range cases {
		if status, _, _ := call(t, f, tc.method, tc.path, tc.body); status != tc.want {
			t.Errorf("%s %s: status %d, want %d", tc.method, tc.path, status, tc.want)
		}
	}
}

// TestSeedAndStats checks that seeded objects are live, and that the counters follow the requests.
func TestSeedAndStats(t *testing.T) {
	f := newTestAPI(t, FakeConfig{})
	id := f.Seed("pre-existing", 4)
	if status, _, _ := call(t, f, http.MethodGet, "/items/"+id, ""); status != http.StatusOK {
		t.Fatalf("read of a seeded item status %d", status)
	}
	call(t, f, http.MethodGet, "/items/none", "")
	st := f.Stats()
	if st.Requests != 2 || st.LiveObjects != 1 {
		t.Fatalf("stats requests %d live %d, want 2 and 1", st.Requests, st.LiveObjects)
	}
	if st.ByMethod[http.MethodGet] != 2 || st.ByStatus[http.StatusOK] != 1 || st.ByStatus[http.StatusNotFound] != 1 {
		t.Fatalf("stats by method %v by status %v", st.ByMethod, st.ByStatus)
	}
}

// TestQuotaAnswersTooManyRequests refuses the requests above the quota of the second, with a Retry-After.
func TestQuotaAnswersTooManyRequests(t *testing.T) {
	f := newTestAPI(t, FakeConfig{QuotaRPS: 2})
	var throttled int
	for range 10 {
		status, _, header := call(t, f, http.MethodGet, "/items", "")
		if status != http.StatusTooManyRequests {
			continue
		}
		throttled++
		if header.Get("Retry-After") != "1" {
			t.Fatalf("Retry-After %q, want 1", header.Get("Retry-After"))
		}
	}
	if throttled == 0 {
		t.Fatal("no request was throttled with a quota of 2 per second")
	}
	if got := f.Stats().ByStatus[http.StatusTooManyRequests]; got != int64(throttled) {
		t.Fatalf("stats count %d throttled requests, the client saw %d", got, throttled)
	}
}

// TestErrorRateInjectsUnavailable answers some admitted requests with 503 at a high seeded rate.
func TestErrorRateInjectsUnavailable(t *testing.T) {
	f := newTestAPI(t, FakeConfig{ErrorRate: 0.9, Seed: 42})
	var unavailable int
	for range 50 {
		if status, _, _ := call(t, f, http.MethodGet, "/items", ""); status == http.StatusServiceUnavailable {
			unavailable++
		}
	}
	if unavailable < 30 {
		t.Fatalf("%d of 50 requests were 503 at a rate of 0.9", unavailable)
	}
}

// TestLatencyDelaysAnswers makes each admitted request wait for the configured latency.
func TestLatencyDelaysAnswers(t *testing.T) {
	const latency = 40 * time.Millisecond
	f := newTestAPI(t, FakeConfig{Latency: latency})
	start := time.Now()
	call(t, f, http.MethodGet, "/items", "")
	if elapsed := time.Since(start); elapsed < latency {
		t.Fatalf("request took %s, want at least %s", elapsed, latency)
	}
}

// TestCancelledClientIsCounted records a request whose client gave up during the latency as 499.
func TestCancelledClientIsCounted(t *testing.T) {
	f := newTestAPI(t, FakeConfig{Latency: 2 * time.Second})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, f.URL()+"/items", nil)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		resp, err := f.srv.Client().Do(req)
		if resp != nil {
			_ = resp.Body.Close()
		}
		done <- err
	}()
	// The cancel waits until the server has admitted the request, so it lands during the latency and not in the dial.
	admitDeadline := time.Now().Add(5 * time.Second)
	for f.Stats().Requests == 0 {
		if time.Now().After(admitDeadline) {
			t.Fatal("the request never reached the fake API")
		}
		time.Sleep(time.Millisecond)
	}
	cancel()
	if err := <-done; err == nil {
		t.Fatal("the client did not give up before the latency")
	}
	deadline := time.Now().Add(5 * time.Second)
	for f.Stats().ByStatus[499] == 0 {
		if time.Now().After(deadline) {
			t.Fatal("the cancelled request was never recorded as 499")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// TestReadMarksItemAsRead records the time of each read, which the read statistics use.
func TestReadMarksItemAsRead(t *testing.T) {
	f := newTestAPI(t, FakeConfig{})
	id := f.Seed("a", 1)
	before := time.Now()
	call(t, f, http.MethodGet, "/items/"+id, "")
	st := f.ReadStats(before, time.Now(), time.Minute)
	if st.ReadSince != 1 || st.Stale != 0 {
		t.Fatalf("read stats %+v, want one read and none stale", st)
	}
}

// TestWindowCountsBuckets sums the requests of the seconds of a window and divides by its length.
func TestWindowCountsBuckets(t *testing.T) {
	f := newTestAPI(t, FakeConfig{})
	f.series = []int64{1, 5, 3}
	got := f.Window(f.start, f.start.Add(2*time.Second))
	want := Rates{Seconds: 2, Requests: 9, PeakPerSecond: 5, MeanPerSecond: 4.5}
	if got != want {
		t.Fatalf("window %+v, want %+v", got, want)
	}
	if empty := f.Window(f.start.Add(time.Second), f.start); empty.Seconds != 0 || empty.MeanPerSecond != 0 {
		t.Fatalf("a window that ends before it starts is %+v", empty)
	}
	if past := f.Window(f.start.Add(10*time.Second), f.start.Add(20*time.Second)); past.Requests != 0 {
		t.Fatalf("buckets past the series counted %d requests", past.Requests)
	}
}

// TestReadStatsSeparatesReadAndStale counts the items read since a time, and those not read within the bound.
func TestReadStatsSeparatesReadAndStale(t *testing.T) {
	f := newTestAPI(t, FakeConfig{})
	now := time.Now()
	f.mu.Lock()
	f.items["fresh"] = &item{id: "fresh", lastRead: now}
	f.items["old"] = &item{id: "old", lastRead: now.Add(-time.Minute)}
	f.items["never"] = &item{id: "never"}
	f.mu.Unlock()
	got := f.ReadStats(now.Add(-time.Second), now, 10*time.Second)
	if got.ReadSince != 1 || got.Stale != 2 {
		t.Fatalf("read stats %+v, want 1 read since and 2 stale", got)
	}
}
