package bivrotha

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func jobsClient(t *testing.T, h http.HandlerFunc) *Client {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	c, err := New(Options{APIKey: "k", TokenURL: srv.URL + "/api/oauth/token", Org: "o1",
		Sleep: func(time.Duration) {}})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestJobsListGetCancelRoutes(t *testing.T) {
	var got []string
	c := jobsClient(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		got = append(got, r.Method+" "+r.URL.EscapedPath()+"?"+r.URL.RawQuery)
		_, _ = w.Write([]byte(`{"items":[{"id":"j1","kind":"events.import","status":"running"}],"total":1,"nextCursor":null,"id":"j1","status":"cancelled"}`))
	})
	ctx := context.Background()
	page, err := c.Jobs().List(ctx, JobsQuery{Kind: "events.import", Status: "running", Limit: 10})
	if err != nil || page.Total != 1 || page.Items[0].ID != "j1" || page.NextCursor != nil {
		t.Fatalf("%+v %v", page, err)
	}
	if _, err := c.Jobs().Get(ctx, "j/1"); err != nil {
		t.Fatal(err)
	}
	if j, err := c.Jobs().Cancel(ctx, "j1"); err != nil || j.Status != "cancelled" {
		t.Fatalf("%+v %v", j, err)
	}
	want := []string{
		"GET /api/v1/jobs?orgId=o1&kind=events.import&limit=10&status=running",
		"GET /api/v1/jobs/j%2F1?orgId=o1",
		"POST /api/v1/jobs/j1/cancel?orgId=o1",
	}
	for i, w := range want {
		if got[i] != w {
			t.Fatalf("call %d = %q, want %q", i, got[i], w)
		}
	}
}

func TestJobsWaitPollsUntilEnded(t *testing.T) {
	answers := []string{
		`{"id":"j1","status":"queued"}`,
		`{"id":"j1","status":"running"}`,
		`{"id":"j1","status":"succeeded","result":{"rows":3}}`,
	}
	n := 0
	c := jobsClient(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(answers[n]))
		n++
	})
	j, err := c.Jobs().Wait(context.Background(), "j1", time.Minute, time.Millisecond)
	if err != nil || j.Status != "succeeded" || j.Result["rows"] != float64(3) || n != 3 {
		t.Fatalf("%+v %v n=%d", j, err, n)
	}
}

func TestJobsWaitTimesOut(t *testing.T) {
	c := jobsClient(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"id":"j1","status":"running"}`))
	})
	_, err := c.Jobs().Wait(context.Background(), "j1", 5*time.Millisecond, time.Millisecond)
	e, ok := err.(*Error)
	if !ok || e.Code != "job_wait_timeout" || e.Status != 0 {
		t.Fatalf("%v", err)
	}
}
