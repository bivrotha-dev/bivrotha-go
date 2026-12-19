package bivrotha

import (
	"context"
	"net/url"
	"strconv"
	"time"
)

// Job is a long-running management operation (import, export, bulk request ...): GET /jobs/{id}.
type Job struct {
	ID         string         `json:"id"`
	Kind       string         `json:"kind"`   // <area>.<verb>, for example events.import
	Status     string         `json:"status"` // queued, running, succeeded, failed or cancelled
	Progress   map[string]any `json:"progress"`
	Result     map[string]any `json:"result"`
	Error      *string        `json:"error"`
	CreatedAt  string         `json:"createdAt"`
	StartedAt  *string        `json:"startedAt"`
	FinishedAt *string        `json:"finishedAt"`
}

// JobsQuery filters Jobs().List; pass NextCursor back as Cursor.
type JobsQuery struct {
	Kind, Status, Cursor string
	Limit                int
}

// JobPage is one page of jobs, newest first.
type JobPage struct {
	Items      []Job   `json:"items"`
	Total      int     `json:"total"`
	NextCursor *string `json:"nextCursor"`
}

// JobsAPI is the management jobs resource, from Client.Jobs.
type JobsAPI struct{ c *Client }

// Jobs returns the management jobs API: every long-running operation reports its status here.
func (c *Client) Jobs() *JobsAPI { return &JobsAPI{c} }

// List calls GET /jobs.
func (j *JobsAPI) List(ctx context.Context, q JobsQuery) (JobPage, error) {
	v := url.Values{"kind": {q.Kind}, "status": {q.Status}, "cursor": {q.Cursor}}
	if q.Limit > 0 {
		v.Set("limit", strconv.Itoa(q.Limit))
	}
	var out JobPage
	return out, j.c.send(ctx, "GET", j.c.mgmt("/jobs", v), nil, "", &out)
}

// Get calls GET /jobs/{id}.
func (j *JobsAPI) Get(ctx context.Context, id string) (Job, error) {
	var out Job
	return out, j.c.send(ctx, "GET", j.c.mgmt("/jobs/"+url.PathEscape(id), nil), nil, "", &out)
}

// Cancel calls POST /jobs/{id}/cancel; a job that has already ended is a 409 conflict *Error.
func (j *JobsAPI) Cancel(ctx context.Context, id string) (Job, error) {
	var out Job
	return out, j.c.send(ctx, "POST", j.c.mgmt("/jobs/"+url.PathEscape(id)+"/cancel", nil), nil, uuid(), &out)
}

// Wait polls until the job has ended and returns it (succeeded, failed or cancelled: check Status).
// After timeout (0 means 5 minutes) it returns a *Error with Code "job_wait_timeout"; the job keeps
// running. interval 0 means 2 seconds.
func (j *JobsAPI) Wait(ctx context.Context, id string, timeout, interval time.Duration) (Job, error) {
	if timeout <= 0 {
		timeout = 5 * time.Minute
	}
	if interval <= 0 {
		interval = 2 * time.Second
	}
	until := time.Now().Add(timeout)
	for {
		job, err := j.Get(ctx, id)
		if err != nil || (job.Status != "queued" && job.Status != "running") {
			return job, err
		}
		left := time.Until(until)
		if left <= 0 {
			return job, &Error{Code: "job_wait_timeout", Message: "job " + id + " is still " + job.Status}
		}
		j.c.o.Sleep(min(interval, left))
	}
}
