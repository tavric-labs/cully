package workspace

import (
	"errors"
	"math/rand"
	"testing"
)

func TestRandomizedProjectAccess(t *testing.T) {
	t.Parallel()
	team, p, task, now := fixture(t)
	random := rand.New(rand.NewSource(169))
	roles := []string{"member", "viewer", "remove"}
	expectedRole := "member"
	for step := 0; step < 150; step++ {
		if random.Intn(2) == 0 {
			role := roles[random.Intn(len(roles))]
			apply(t, team, p, "lead", Input{Action: "project_member", Principal: "dev", Role: role}, now)
			expectedRole = role
		}
		// Reading and writing obey project grants after every membership change.
		_, _, readErr := team.Apply("dev", Input{Action: "task_get", TeamID: team.ID, ProjectID: p.ID, TaskID: task.ID}, now)
		if (expectedRole == "remove") != errors.Is(readErr, ErrForbidden) {
			t.Fatalf("step %d role=%s read=%v", step, expectedRole, readErr)
		}
		_, _, writeErr := team.Apply("dev", Input{Action: "task_create", TeamID: team.ID, ProjectID: p.ID, Name: "Model task", Criteria: []string{"Verified"}}, now)
		if (expectedRole != "member") != errors.Is(writeErr, ErrForbidden) {
			t.Fatalf("step %d role=%s write=%v", step, expectedRole, writeErr)
		}
		if readErr != nil && !errors.Is(readErr, ErrForbidden) {
			t.Fatal(readErr)
		}
		if writeErr != nil && !errors.Is(writeErr, ErrForbidden) {
			t.Fatal(writeErr)
		}
	}
}
