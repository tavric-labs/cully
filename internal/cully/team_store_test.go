package cully

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestTeamValidate(t *testing.T) {
	good := func() Teammate { return draftTeammate("pm", "plan the scope") }
	cases := map[string]func(*Teammate){
		"bad name":    func(x *Teammate) { x.Name = "Bad Name" },
		"digit start": func(x *Teammate) { x.Name = "1a" },
		"too long":    func(x *Teammate) { x.Name = strings.Repeat("a", 25) },
		"bad watch":   func(x *Teammate) { x.Watches = []string{"nope"} },
		"no watch":    func(x *Teammate) { x.Watches = nil },
		"bad memory":  func(x *Teammate) { x.Memory = "all" },
		"long resp":   func(x *Teammate) { x.Responsibility = strings.Repeat("x", teamMaxResp+1) },
		"project":     func(x *Teammate) { x.Goal = "write to repo/.cully/x" },
	}
	for name, mut := range cases {
		x := good()
		mut(&x)
		if validateTeammate(&x) == nil {
			t.Errorf("%s: expected error", name)
		}
	}
	x := good()
	x.HourLimit, x.CooldownSecs = 99, -5
	if err := validateTeammate(&x); err != nil || x.HourLimit != teamDefaultLimit*3 || x.CooldownSecs != 1 {
		t.Fatalf("clamp: %v %+v", err, x)
	}
}

func TestTeamStore(t *testing.T) {
	t.Setenv("CULLY_STATE_DIR", t.TempDir())
	all, err := loadTeam()
	if err != nil || len(all) != 2 || !all[0].BuiltIn || all[0].Name != "reviewer" {
		t.Fatalf("starters: %v %+v", err, all)
	}
	if removeTeammate("reviewer") == nil {
		t.Fatal("built-in removal must fail")
	}
	if err := setTeammatePaused("reviewer", true); err != nil {
		t.Fatal(err)
	}
	all, _ = loadTeam()
	if !all[0].Paused || !all[0].BuiltIn || len(all) != 2 {
		t.Fatalf("override: %+v", all[0])
	}
	d := draftTeammate("notes", "release notes and changelog")
	if err := saveTeammate(d); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(teamFile("notes"))
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("perm: %v %v", err, fi)
	}
	if err := removeTeammate("notes"); err != nil {
		t.Fatal(err)
	}
	if removeTeammate("notes") == nil {
		t.Fatal("expected missing error")
	}
	for i := 0; i < teamMaxTeammates; i++ {
		err = saveTeammate(draftTeammate("t"+string(rune('a'+i)), "review"))
	}
	if err == nil {
		t.Fatal("expected full team error")
	}
}

func TestDraftTeammate(t *testing.T) {
	cases := []struct {
		resp    string
		watches []string
	}{
		{"release notes and changelog", []string{"stop", "release"}},
		{"challenge my design", []string{"task", "edit"}},
		{"something unusual", []string{"task", "stop"}},
	}
	for _, c := range cases {
		d := draftTeammate("x", c.resp)
		if strings.Join(d.Watches, ",") != strings.Join(c.watches, ",") || d.Memory != "task" {
			t.Errorf("%q: %+v", c.resp, d)
		}
		if err := validateTeammate(&d); err != nil {
			t.Errorf("%q: %v", c.resp, err)
		}
	}
}

func TestTeamBudget(t *testing.T) {
	t.Setenv("CULLY_STATE_DIR", t.TempDir())
	now := time.Now()
	a := Teammate{Name: "a", HourLimit: 2, CooldownSecs: 60}
	if r := admitTeamRequestFor(a, now); r != "" {
		t.Fatal(r)
	}
	if r := admitTeamRequestFor(a, now.Add(30*time.Second)); !strings.Contains(r, "cooldown") {
		t.Fatalf("cooldown: %q", r)
	}
	if r := admitTeamRequestFor(a, now.Add(2*time.Minute)); r != "" {
		t.Fatal(r)
	}
	if r := admitTeamRequestFor(a, now.Add(4*time.Minute)); !strings.Contains(r, "limit") {
		t.Fatalf("limit: %q", r)
	}
	if r := admitTeamRequestFor(a, now.Add(2*time.Hour)); r != "" {
		t.Fatalf("window: %q", r)
	}
	if r := admitTeamRequest("nobody", now); r == "" {
		t.Fatal("unknown teammate admitted")
	}
	// overall cap
	t.Setenv("CULLY_STATE_DIR", t.TempDir())
	got := ""
	for i := 0; i < teamOverallLimit+1; i++ {
		got = admitTeamRequestFor(Teammate{Name: "n" + string(rune('a'+i)), HourLimit: 1, CooldownSecs: 1}, now)
	}
	if !strings.Contains(got, "team request limit") {
		t.Fatalf("overall: %q", got)
	}
}

func TestTeamCommand(t *testing.T) {
	t.Setenv("CULLY_STATE_DIR", t.TempDir())
	run := func(in string, args ...string) (string, error) {
		var out bytes.Buffer
		err := runTeamCommand(args, strings.NewReader(in), &out)
		return out.String(), err
	}
	if out, err := run("n\n", "add", "pm", "plan the scope"); err != nil || !strings.Contains(out, "not added") {
		t.Fatalf("%q %v", out, err)
	}
	if out, _ := run("", "list"); strings.Contains(out, "@pm") {
		t.Fatal("pm should not exist")
	}
	if _, err := run("y\n", "add", "pm", "plan the scope"); err != nil {
		t.Fatal(err)
	}
	if _, err := run("", "add", "pm", "again", "--yes"); err == nil {
		t.Fatal("duplicate add")
	}
	if _, err := run("", "edit", "pm", "--watch", "task,verify", "--memory", "none"); err != nil {
		t.Fatal(err)
	}
	if _, err := run("", "edit", "pm", "--watch", "bogus"); err == nil {
		t.Fatal("bad watch")
	}
	if _, err := run("", "pause", "pm"); err != nil {
		t.Fatal(err)
	}
	out, _ := run("", "list")
	if !strings.Contains(out, "@pm") || !strings.Contains(out, "paused") || !strings.Contains(out, "memory none") {
		t.Fatalf("list: %s", out)
	}
	if _, err := run("", "resume", "pm"); err != nil {
		t.Fatal(err)
	}
	if _, err := run("", "remove", "pm"); err != nil {
		t.Fatal(err)
	}
	if _, err := run("", "remove", "security"); err == nil {
		t.Fatal("built-in removal")
	}
	if _, err := run(""); err == nil {
		t.Fatal("usage")
	}
}

func TestTeamFileNeverEscapesTheTeamDir(t *testing.T) {
	dir := teamDir()
	for _, name := range []string{"../../etc/passwd", "a/b", "..", "", "Upper", "x\x00y", "ok-name_1"} {
		got := teamFile(name)
		if filepath.Dir(got) != dir || !strings.HasSuffix(got, ".json") {
			t.Fatalf("teamFile(%q) = %q, want a .json directly inside %q", name, got, dir)
		}
	}
	if got := teamFile("ok-name_1"); filepath.Base(got) != "ok-name_1.json" {
		t.Fatalf("a valid handle keeps its file name, got %q", got)
	}
	if err := removeTeammate("../../victim"); err == nil {
		t.Fatal("removing an invalid name must fail")
	}
}
