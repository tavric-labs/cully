package cully

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func agentJobFile(t *testing.T, home, folder, extra string) {
	t.Helper()
	writeJobsFile(t, home, `{"jobs":[{"name":"audit","agent":{"prompt":"Review the repo and report.","folder":"`+folder+`"`+extra+`},"schedule":"every 15m"}]}`, 0o600)
}

func TestAgentJobValidation(t *testing.T) {
	home := jobsHome(t)
	project := filepath.Join(home, "proj")
	if err := os.MkdirAll(project, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(home, ".cully", "x"), 0o700); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(t.TempDir(), "tohome")
	if err := os.Symlink(home, link); err != nil {
		t.Fatal(err)
	}
	ok := scheduledJob{Name: "a", Schedule: "hourly", Agent: &jobAgent{Prompt: "do it", Folder: project}}
	if n, err := ok.normalized(); err != nil || n.Agent.Folder == "" {
		t.Fatalf("valid agent job refused: %v", err)
	}
	for name, mut := range map[string]func(*scheduledJob){
		"both":         func(j *scheduledJob) { j.Command = []string{"git", "status"} },
		"self heal":    func(j *scheduledJob) { j.SelfHeal = true },
		"no prompt":    func(j *scheduledJob) { j.Agent.Prompt = " " },
		"long prompt":  func(j *scheduledJob) { j.Agent.Prompt = strings.Repeat("x", jobAgentPromptMax+1) },
		"bad harness":  func(j *scheduledJob) { j.Agent.Harness = "gpt" },
		"turns":        func(j *scheduledJob) { j.Agent.MaxTurns = 500 },
		"relative":     func(j *scheduledJob) { j.Agent.Folder = "proj" },
		"missing":      func(j *scheduledJob) { j.Agent.Folder = filepath.Join(home, "nope") },
		"home":         func(j *scheduledJob) { j.Agent.Folder = home },
		"root":         func(j *scheduledJob) { j.Agent.Folder = "/" },
		"cully state":  func(j *scheduledJob) { j.Agent.Folder = filepath.Join(home, ".cully", "x") },
		"symlink?home": func(j *scheduledJob) { j.Agent.Folder = link },
	} {
		j := ok
		a := *ok.Agent
		j.Agent = &a
		mut(&j)
		if _, err := j.normalized(); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	// The scheduler runs an agent job as `cully jobs agent-run NAME`, never as a shell line.
	if argv := ok.argv(); len(argv) != 4 || argv[1] != "jobs" || argv[2] != "agent-run" || argv[3] != "a" {
		t.Fatalf("argv = %v", argv)
	}
	// It loads from jobs.json, and an unknown agent field is still refused.
	agentJobFile(t, home, project, "")
	if jobs, err := loadJobs(jobsConfigFile()); err != nil || len(jobs) != 1 || jobs[0].Agent == nil {
		t.Fatalf("load: %v %+v", err, jobs)
	}
	agentJobFile(t, home, project, `,"tools":"all"`)
	if _, err := loadJobs(jobsConfigFile()); err == nil {
		t.Fatal("an unknown agent field was accepted")
	}
}

func TestAgentJobReadOnlyHarnessFlags(t *testing.T) {
	_, args, cleanup, err := advisorInvocation("claude", t.TempDir(), advisorRunOptions{NoMemory: true, ReadRepo: true})
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()
	joined := strings.Join(args, " ")
	for _, want := range []string{"--tools Read,Glob,Grep", "--allowedTools Read,Glob,Grep", "--max-turns 30", "--permission-mode dontAsk", "--strict-mcp-config"} {
		if !strings.Contains(joined, want) {
			t.Errorf("claude args lack %q: %s", want, joined)
		}
	}
	for _, banned := range []string{"Bash", "Edit", "Write", "WebFetch", "WebSearch", "mcp__cully", "ToolSearch"} {
		if strings.Contains(joined, banned) {
			t.Errorf("claude read-only args hold %q: %s", banned, joined)
		}
	}
	_, codex, cl2, err := advisorInvocation("codex", t.TempDir(), advisorRunOptions{NoMemory: true, ReadRepo: true})
	if err != nil {
		t.Fatal(err)
	}
	defer cl2()
	if !strings.Contains(strings.Join(codex, " "), "read-only") {
		t.Errorf("codex is not read-only: %v", codex)
	}
}

func agentJobSetup(t *testing.T) (home, project string) {
	t.Helper()
	home = jobsHome(t)
	project = filepath.Join(home, "proj")
	if err := os.MkdirAll(project, 0o755); err != nil {
		t.Fatal(err)
	}
	agentJobFile(t, home, project, `,"harness":"claude"`)
	old, oldIn := jobAgentRunner, jobAgentInstalled
	jobAgentInstalled = func(string) bool { return true }
	t.Cleanup(func() { jobAgentRunner, jobAgentInstalled = old, oldIn })
	return home, project
}

func TestRunAgentJobWritesASealedBundle(t *testing.T) {
	_, project := agentJobSetup(t)
	var sawManifest bool
	jobAgentRunner = func(ctx context.Context, agent, cwd string, opts advisorRunOptions, prompt string) (string, error) {
		runs, _ := os.ReadDir(jobRunsDir("audit"))
		if len(runs) == 1 {
			_, err := os.Stat(filepath.Join(jobRunsDir("audit"), runs[0].Name(), "manifest.json"))
			sawManifest = err == nil
		}
		if agent != "claude" || cwd != project || !opts.ReadRepo || !opts.NoMemory || opts.Timeout <= 0 {
			t.Errorf("run = %s %s %+v", agent, cwd, opts)
		}
		if !strings.Contains(prompt, "READ-ONLY") || !strings.Contains(prompt, "Review the repo") {
			t.Errorf("prompt = %q", prompt)
		}
		return "Found two things.\npassword=hunter2hunter2\nCULLY_RESULT {\"summary\":\"two\",\"findings\":2}\n", nil
	}
	var out strings.Builder
	if err := RunAgentJob(&out, "audit"); err != nil {
		t.Fatal(err)
	}
	if !sawManifest {
		t.Fatal("the manifest was not written before the model ran")
	}
	if strings.Contains(out.String(), "hunter2") {
		t.Fatalf("a secret reached the job output: %s", out.String())
	}
	runs, _ := os.ReadDir(jobRunsDir("audit"))
	if len(runs) != 1 {
		t.Fatalf("runs = %d", len(runs))
	}
	dir := filepath.Join(jobRunsDir("audit"), runs[0].Name())
	if fi, _ := os.Stat(dir); fi.Mode().Perm() != 0o700 {
		t.Errorf("run folder mode = %v", fi.Mode().Perm())
	}
	for _, f := range []string{"manifest.json", "output.txt", "result.json"} {
		if fi, err := os.Stat(filepath.Join(dir, f)); err != nil || fi.Mode().Perm() != 0o400 {
			t.Errorf("%s: %v %v", f, err, fi)
		}
	}
	var res jobAgentResult
	b, _ := os.ReadFile(filepath.Join(dir, "result.json"))
	var got map[string]any
	if json.Unmarshal(b, &res) != nil || res.Status != "ok" || json.Unmarshal(res.Result, &got) != nil || got["findings"] != float64(2) || got["summary"] != "two" {
		t.Fatalf("result = %s", b)
	}
	if o, _ := os.ReadFile(filepath.Join(dir, "output.txt")); strings.Contains(string(o), "hunter2") {
		t.Fatal("output.txt holds a secret")
	}
	last := out.String()[strings.LastIndex(out.String(), jobResultPrefix):]
	if !strings.Contains(last, `"run_id"`) || !strings.Contains(last, `"status":"ok"`) || !strings.Contains(last, `"findings":2`) {
		t.Fatalf("result line = %q", last)
	}
}

func TestRunAgentJobFailureTimeoutAndPause(t *testing.T) {
	agentJobSetup(t)
	jobAgentRunner = func(context.Context, string, string, advisorRunOptions, string) (string, error) {
		return "", errors.New("exit status 1")
	}
	var out strings.Builder
	if err := RunAgentJob(&out, "audit"); err == nil || !strings.Contains(out.String(), `"note":"the agent reported no structured result"`) {
		t.Fatalf("a failed run must fail and still report: %v %q", err, out.String())
	}
	runs, _ := os.ReadDir(jobRunsDir("audit"))
	b, _ := os.ReadFile(filepath.Join(jobRunsDir("audit"), runs[0].Name(), "result.json"))
	if !strings.Contains(string(b), `"status": "failed"`) {
		t.Fatalf("result = %s", b)
	}
	jobAgentRunner = func(context.Context, string, string, advisorRunOptions, string) (string, error) {
		return "", context.DeadlineExceeded
	}
	if err := RunAgentJob(&strings.Builder{}, "audit"); err == nil {
		t.Fatal("a deadline error must fail the run")
	}
	uiDB().metaSet("paused", "1")
	if err := RunAgentJob(&strings.Builder{}, "audit"); err == nil || !strings.Contains(err.Error(), "paused") {
		t.Fatalf("paused: %v", err)
	}
	uiDB().metaSet("paused", "0")
	jobAgentInstalled = func(string) bool { return false }
	if err := RunAgentJob(&strings.Builder{}, "audit"); err == nil || !strings.Contains(err.Error(), "never falls back") {
		t.Fatalf("missing harness: %v", err)
	}
}

func TestAgentRunBundlesArePruned(t *testing.T) {
	jobsHome(t)
	for i := 0; i < jobAgentKeepRuns+5; i++ {
		d := filepath.Join(jobRunsDir("j"), time.Date(2026, 1, 1, 0, 0, i, 0, time.UTC).Format("20060102T150405Z")+"-1")
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	pruneJobRuns("j")
	entries, _ := os.ReadDir(jobRunsDir("j"))
	if len(entries) != jobAgentKeepRuns || strings.HasPrefix(entries[0].Name(), "20260101T000000Z") {
		t.Fatalf("kept %d, first %s", len(entries), entries[0].Name())
	}
}

func TestUIDoesNotRewriteAnAgentJob(t *testing.T) {
	home, project := agentJobSetup(t)
	_ = project
	before, _ := os.ReadFile(jobsConfigFile())
	err := uiSaveJob(scheduledJob{Name: "audit", Command: []string{"git", "-C", home, "fetch"}, After: "10:00"}, true)
	if err == nil || !strings.Contains(err.Error(), "agent job") {
		t.Fatalf("an update turned an agent job into a command: %v", err)
	}
	if after, _ := os.ReadFile(jobsConfigFile()); string(after) != string(before) {
		t.Fatal("jobs.json changed")
	}
	if v := uiJobs(); len(v) != 1 || v[0].Program != "agent task, read-only" {
		t.Fatalf("view = %+v", v)
	}
}

func TestJobsValidateAndShow(t *testing.T) {
	home := jobsHome(t)
	dir := t.TempDir()
	jobAgentInstalled = func(h string) bool { return h == "claude" }
	t.Cleanup(func() { jobAgentInstalled = uiJudgeInstalled })
	writeJobsFile(t, home, `{"jobs":[{"name":"scan","after":"22:30","agent":{"prompt":"list TODOs","folder":"`+dir+`","harness":"codex"}},{"name":"cmd","command":["/bin/true"],"after":"22:30"}]}`, 0o600)
	var out bytes.Buffer
	if err := RunJobs(&out, []string{"validate"}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), `warning  scan: harness "codex" is not installed`) || !strings.Contains(out.String(), "ok       cmd") {
		t.Fatalf("validate = %q", out.String())
	}
	out.Reset()
	if err := RunJobs(&out, []string{"show", "scan"}); err != nil || !strings.Contains(out.String(), "agent task, read-only") || !strings.Contains(out.String(), "harness:   codex (job)") {
		t.Fatalf("show = %q %v", out.String(), err)
	}
	if err := RunJobs(&out, []string{"show", "nope"}); err == nil {
		t.Fatal("unknown job should fail")
	}
	writeJobsFile(t, home, `{"jobs":[{"name":"bad","after":"22:30"}]}`, 0o600)
	out.Reset()
	if err := RunJobs(&out, []string{"validate"}); err == nil || !strings.Contains(out.String(), "invalid:") {
		t.Fatalf("an invalid file must fail validate: %q %v", out.String(), err)
	}
}
