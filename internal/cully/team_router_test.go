package cully

import (
	"context"
	"reflect"
	"testing"
)

func teamTestRoster() []Teammate {
	return []Teammate{
		{Name: "pm", Watches: []string{"task", "stop"}},
		{Name: "sec", Watches: []string{"edit"}},
		{Name: "qa", Paused: true, Watches: []string{"edit"}},
		{Name: "ops"},
	}
}

func TestTeamParseMentions(t *testing.T) {
	names, cleaned := parseMentions("hey @SEC and @pm, is @nobody ok? @sec", teamTestRoster())
	if !reflect.DeepEqual(names, []string{"sec", "pm"}) {
		t.Fatal(names)
	}
	if cleaned != "hey and , is @nobody ok?" {
		t.Fatalf("%q", cleaned)
	}
}

func fakeRunner(replies map[string]string) teamRunner {
	return func(_ context.Context, t Teammate, _, _ string) TeamReply {
		return parseTeamReply(replies[t.Name])
	}
}

func TestTeamRouteAllUnpaused(t *testing.T) {
	d := routeTeam(context.Background(), teamTestRoster(), "thoughts?", "", fakeRunner(map[string]string{
		"pm": "ship it", "sec": "check authz now", "ops": "OUT_OF_SCOPE|sec\nnot me",
	}))
	if len(d.Replies) != 3 || d.Replies[0].Teammate != "pm" || d.Replies[2].Teammate != "ops" {
		t.Fatalf("%+v", d.Replies)
	}
	if !d.Replies[2].Declined || d.Replies[2].Owner != "sec" {
		t.Fatalf("%+v", d.Replies[2])
	}
}

func TestTeamRouteMentionPausedAndOrder(t *testing.T) {
	d := routeTeam(context.Background(), teamTestRoster(), "@ops @qa @pm go", "", fakeRunner(map[string]string{"pm": "a", "ops": "b"}))
	if len(d.Replies) != 3 || d.Replies[0].Teammate != "pm" || d.Replies[1].Teammate != "qa" || d.Replies[1].Skipped != "paused" {
		t.Fatalf("%+v", d.Replies)
	}
}

func TestTeamRouteDedupeAndConflict(t *testing.T) {
	d := routeTeam(context.Background(), teamTestRoster(), "db?", "", fakeRunner(map[string]string{
		"pm":  "STANCE|Database|use sqlite\nWe should use sqlite for storage here.",
		"sec": "STANCE|database|use postgres\nWe should use sqlite for storage here!",
		"ops": "STANCE|database|use sqlite\nPostgres adds operational burden for a single node tool entirely.",
	}))
	if d.Replies[1].Skipped != "duplicate of pm" {
		t.Fatalf("%+v", d.Replies[1])
	}
	if len(d.Disagreements) != 0 { // the dissenting reply was a duplicate and is dropped
		t.Fatalf("%+v", d.Disagreements)
	}
	if d.Replies[0].Text != "We should use sqlite for storage here." {
		t.Fatalf("%q", d.Replies[0].Text)
	}
}

func TestTeamRouteConflictDetected(t *testing.T) {
	d := routeTeam(context.Background(), teamTestRoster(), "db?", "", fakeRunner(map[string]string{
		"pm":  "STANCE|Database|use sqlite\nSqlite is simplest.",
		"sec": "STANCE|database|use postgres\nPostgres has better access control features overall.",
	}))
	if len(d.Disagreements) != 1 || !reflect.DeepEqual(d.Disagreements[0].Names, []string{"pm", "sec"}) {
		t.Fatalf("%+v", d.Disagreements)
	}
}

func TestTeamTriggered(t *testing.T) {
	last := map[string]string{}
	got := teamTriggered(teamTestRoster(), "edit", "files=3", last)
	if !reflect.DeepEqual(got, []string{"sec"}) {
		t.Fatal(got)
	}
	if got = teamTriggered(teamTestRoster(), "edit", "files=3", last); len(got) != 0 {
		t.Fatal(got)
	}
	if got = teamTriggered(teamTestRoster(), "edit", "files=4", last); len(got) != 1 {
		t.Fatal(got)
	}
	if got = teamTriggered(teamTestRoster(), "release", "x", last); len(got) != 0 {
		t.Fatal(got)
	}
}
