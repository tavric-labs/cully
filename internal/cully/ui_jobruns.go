package cully

import (
	"encoding/json"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"
)

// The job run pages show what one run of a scheduled job did: when it was triggered and by whom, how it ended,
// the structured result the job reported, and what it printed. Everything comes from the run history in cully.db
// and that run's slice of ~/.cully/jobs/<name>.log. Nothing here starts, changes or removes a job.

const (
	jobRunOutputMax = 64 << 10  // the output of one run that the page returns
	jobRunReadMax   = 512 << 10 // how much of a log is read to find one run
)

// uiJobRunItem is one run in the list of a job's runs.
type uiJobRunItem struct {
	ID      string          `json:"id"`
	Start   time.Time       `json:"start"`
	End     time.Time       `json:"end"`
	Seconds int             `json:"seconds"`
	Status  string          `json:"status"` // ok, failed or timeout
	Exit    int             `json:"exit"`
	Trigger string          `json:"trigger"` // scheduled or manual
	Summary string          `json:"summary"` // one plain sentence
	Result  json.RawMessage `json:"result,omitempty"`
}

// uiJobRunDetail is one run with what it printed.
type uiJobRunDetail struct {
	uiJobRunItem
	Lines     []string `json:"lines"` // what the job printed, without Cully's own marker lines or the result line
	Truncated bool     `json:"truncated,omitempty"`
	LogKept   bool     `json:"logKept"` // false when the log no longer holds this run's output
}

func jobRunID(r jobRunRec) string { return strconv.FormatInt(r.Start.UnixNano(), 10) }

func jobRunItem(r jobRunRec) uiJobRunItem {
	it := uiJobRunItem{ID: jobRunID(r), Start: r.Start, End: r.End, Status: r.Status, Exit: r.Exit, Trigger: "scheduled"}
	if r.Manual {
		it.Trigger = "manual"
	}
	if !r.End.IsZero() && r.End.After(r.Start) {
		it.Seconds = int(r.End.Sub(r.Start).Seconds())
	}
	if r.Result != "" && json.Valid([]byte(r.Result)) {
		it.Result = json.RawMessage(r.Result)
	}
	it.Summary = jobRunSummary(it)
	return it
}

// jobRunSummary says in one sentence how the run was triggered and how it ended.
func jobRunSummary(it uiJobRunItem) string {
	how := "Started by the schedule"
	if it.Trigger == "manual" {
		how = "Started by you"
	}
	took := "in under a minute"
	if it.Seconds >= 90 {
		took = "in " + strconv.Itoa((it.Seconds+30)/60) + " minutes"
	} else if it.Seconds >= 60 {
		took = "in about a minute"
	}
	switch it.Status {
	case "ok":
		return how + "; it finished " + took + "."
	case "timeout":
		return how + "; it was stopped for running too long (" + took + ")."
	}
	if it.Exit == -1 {
		return how + "; it did not finish (the process was lost or could not start)."
	}
	return how + "; it failed with exit code " + strconv.Itoa(it.Exit) + " " + took + "."
}

// jobRunLines is the part of a job's log written by the run that started at start: the lines after its start
// marker up to the next run's start marker, without marker lines or the CULLY_RESULT line, secrets removed.
func jobRunLines(name string, start time.Time) (lines []string, truncated, found bool) {
	marker := "--- " + start.Format(time.RFC3339) + " start "
	for _, path := range []string{jobLogFile(name), jobLogFile(name) + ".1"} {
		text := readJobLogTail(path, jobRunReadMax)
		if text == "" {
			continue
		}
		in := false
		var got []string
		for _, ln := range strings.Split(text, "\n") {
			switch {
			case strings.HasPrefix(ln, marker):
				in, found, got = true, true, got[:0]
			case strings.HasPrefix(ln, "--- ") && strings.Contains(ln, " start "):
				in = false
			case in && !strings.HasPrefix(ln, "--- ") && !strings.HasPrefix(strings.TrimSpace(ln), jobResultPrefix):
				got = append(got, ln)
			}
		}
		if found {
			lines = got
			break
		}
	}
	for len(lines) > 0 && strings.TrimSpace(lines[len(lines)-1]) == "" {
		lines = lines[:len(lines)-1]
	}
	size := 0
	for i := len(lines) - 1; i >= 0; i-- {
		size += len(lines[i]) + 1
		if size > jobRunOutputMax {
			lines, truncated = lines[i+1:], true
			break
		}
	}
	for i, ln := range lines {
		lines[i] = redactSecrets(strings.ToValidUTF8(ln, ""))
	}
	return lines, truncated, found
}

// readJobLogTail returns up to max bytes from the end of a file ("" when it cannot be read).
func readJobLogTail(path string, max int64) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return ""
	}
	from := int64(0)
	if fi.Size() > max {
		from = fi.Size() - max
	}
	buf := make([]byte, fi.Size()-from)
	n, _ := f.ReadAt(buf, from)
	return string(buf[:n])
}

func jobKnown(name string) bool {
	for _, j := range uiJobs() {
		if j.Name == name {
			return true
		}
	}
	return false
}

func (s *uiServer) jobRunsList(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	if !jobKnown(name) {
		uiError(w, http.StatusNotFound, "no such job")
		return
	}
	out := []uiJobRunItem{}
	for _, run := range jobHistory(name) {
		out = append(out, jobRunItem(run))
	}
	uiJSON(w, http.StatusOK, out)
}

func (s *uiServer) jobRunGet(w http.ResponseWriter, r *http.Request) {
	name, id := r.PathValue("name"), r.PathValue("id")
	if !jobKnown(name) {
		uiError(w, http.StatusNotFound, "no such job")
		return
	}
	for _, run := range jobHistory(name) {
		if jobRunID(run) != id {
			continue
		}
		d := uiJobRunDetail{uiJobRunItem: jobRunItem(run)}
		d.Lines, d.Truncated, d.LogKept = jobRunLines(name, run.Start)
		if !d.LogKept && run.Tail != "" { // the log was rotated away: the stored tail is all that is left
			d.Lines = strings.Split(run.Tail, "\n")
		}
		if d.Lines == nil {
			d.Lines = []string{}
		}
		uiJSON(w, http.StatusOK, d)
		return
	}
	uiError(w, http.StatusNotFound, "no such run (only the last 20 are kept)")
}
