package cully

import (
	"fmt"
	"io"
	"strings"
	"time"
)

// validateJobs checks ~/.cully/jobs.json the way the daemon loads it and reports, per job, what
// would stop a run: a bad definition fails the whole file (the daemon refuses it), and an agent
// job whose harness or token file is not usable is flagged.
func validateJobs(w io.Writer) error {
	path := jobsConfigFile()
	jobs, err := loadJobs(path)
	if err != nil {
		fmt.Fprintf(w, "invalid: %v\n", err)
		return fmt.Errorf("%s is not valid; the daemon will not start any job until it is fixed", path)
	}
	if len(jobs) == 0 {
		fmt.Fprintf(w, "no jobs in %s\n", path)
		return nil
	}
	problems := 0
	for _, j := range jobs {
		notes := jobWarnings(j)
		if len(notes) == 0 {
			fmt.Fprintf(w, "ok       %s\n", j.Name)
			continue
		}
		problems++
		for _, n := range notes {
			fmt.Fprintf(w, "warning  %s: %s\n", j.Name, n)
		}
	}
	fmt.Fprintf(w, "%d job(s) valid", len(jobs))
	if problems > 0 {
		fmt.Fprintf(w, ", %d with warnings", problems)
	}
	fmt.Fprintln(w)
	return nil
}

// jobWarnings lists problems a valid definition can still have at run time.
func jobWarnings(j scheduledJob) []string {
	var out []string
	if j.Agent == nil {
		return out
	}
	harness, _ := resolveJobHarness(*j.Agent)
	switch {
	case harness == "":
		out = append(out, "no harness is configured or installed, so the run will fail")
	case !jobAgentInstalled(harness):
		out = append(out, fmt.Sprintf("harness %q is not installed or not signed in; the run will fail rather than use another", harness))
	}
	return out
}

// showJob prints one job as the daemon resolves it: what it runs, how, and its last run.
func showJob(w io.Writer, jobs []scheduledJob, name string) error {
	var j *scheduledJob
	for i := range jobs {
		if jobs[i].Name == name {
			j = &jobs[i]
		}
	}
	if j == nil {
		return fmt.Errorf("no job named %q in %s", name, jobsConfigFile())
	}
	fmt.Fprintf(w, "name:      %s\n", j.Name)
	if j.Agent != nil {
		harness, from := resolveJobHarness(*j.Agent)
		if harness == "" {
			harness = "none available"
		}
		fmt.Fprintf(w, "kind:      agent task, read-only\n")
		fmt.Fprintf(w, "harness:   %s (%s)\n", harness, from)
		fmt.Fprintf(w, "folder:    %s\n", j.Agent.Folder)
		fmt.Fprintf(w, "max turns: %d\n", j.Agent.MaxTurns)
		if j.Agent.TokenFile != "" {
			fmt.Fprintf(w, "token:     %s\n", j.Agent.TokenFile)
		}
		fmt.Fprintf(w, "prompt:    %s\n", strings.ReplaceAll(strings.TrimSpace(j.Agent.Prompt), "\n", " "))
	} else {
		fmt.Fprintf(w, "kind:      command\n")
		fmt.Fprintf(w, "command:   %s\n", strings.Join(j.Command, " "))
	}
	when := j.Schedule
	if when == "" {
		when = jobDaily
	}
	fmt.Fprintf(w, "schedule:  %s after %s, timeout %s, up to %d attempt(s), retry after %dm\n", when, j.After, j.timeout().Round(time.Minute), j.MaxAttempts, j.RetryMinutes)
	fmt.Fprintf(w, "self-heal: %v\n", j.SelfHeal)
	for _, n := range jobWarnings(*j) {
		fmt.Fprintf(w, "warning:   %s\n", n)
	}
	if st := readJobStates()[name]; st != nil {
		if st.Running {
			fmt.Fprintf(w, "now:       running since %s (run %s), deadline %s\n", st.LastStart.Format(time.RFC3339), st.RunID, st.Deadline.Format(time.RFC3339))
		}
		if !st.LastEnd.IsZero() {
			fmt.Fprintf(w, "last run:  %s exit %d\n", st.LastEnd.Format(time.RFC3339), st.LastExit)
		}
	}
	if h := jobHistory(name); len(h) > 0 {
		fmt.Fprintf(w, "last id:   %s\n", h[0].RunID)
	}
	return nil
}
