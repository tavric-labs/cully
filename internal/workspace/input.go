package workspace

import (
	"fmt"
	"net/url"
	"strings"

	"github.com/google/uuid"
)

type Input struct {
	Action       string     `json:"action" jsonschema:"the operation to run; see the tool description"`
	TeamID       string     `json:"team_id,omitempty" jsonschema:"team ID"`
	ProjectID    string     `json:"project_id,omitempty" jsonschema:"project ID"`
	TaskID       string     `json:"task_id,omitempty" jsonschema:"task ID"`
	LearningID   string     `json:"learning_id,omitempty" jsonschema:"lesson ID"`
	Version      int        `json:"version,omitempty" jsonschema:"current version of the task or lesson being changed"`
	Name         string     `json:"name,omitempty" jsonschema:"name of the new object"`
	Principal    string     `json:"principal,omitempty" jsonschema:"member principal"`
	Role         string     `json:"role,omitempty" jsonschema:"role to grant"`
	Repository   string     `json:"repository,omitempty" jsonschema:"repository the project covers"`
	Criteria     []string   `json:"criteria,omitempty" jsonschema:"acceptance criteria"`
	Dependencies []string   `json:"dependencies,omitempty" jsonschema:"task IDs this task depends on"`
	State        string     `json:"state,omitempty" jsonschema:"target task state"`
	Agent        string     `json:"agent,omitempty" jsonschema:"agent working the task"`
	SessionRef   string     `json:"session_ref,omitempty" jsonschema:"opaque session reference, as supplied by the Cully hook"`
	Branch       string     `json:"branch,omitempty" jsonschema:"Git branch"`
	Checkpoint   string     `json:"checkpoint,omitempty" jsonschema:"portable checkpoint text"`
	NextStep     string     `json:"next_step,omitempty" jsonschema:"next step for whoever resumes"`
	Revision     string     `json:"revision,omitempty" jsonschema:"Git revision"`
	Artifact     string     `json:"artifact,omitempty" jsonschema:"artifact reference"`
	Evidence     []Evidence `json:"evidence,omitempty" jsonschema:"reported evidence per criterion; never an attestation"`
	Lesson       string     `json:"lesson,omitempty" jsonschema:"lesson text"`
	AppliesWhen  string     `json:"applies_when,omitempty" jsonschema:"when the lesson applies"`
	Limitations  string     `json:"limitations,omitempty" jsonschema:"known limits of the lesson"`
	Steps        []string   `json:"steps,omitempty" jsonschema:"playbook steps"`
	Query        string     `json:"query,omitempty" jsonschema:"text to filter by"`
}

// KnownAction reports whether action names a workspace operation.
func KnownAction(action string) bool {
	_, ok := operations[action]
	return ok
}

func (v Input) Write() bool {
	op, ok := operations[v.Action]
	return ok && op.write
}
func (v Input) Validate() error {
	op, ok := operations[v.Action]
	if !ok {
		return fmt.Errorf("%w: unknown action", ErrInvalid)
	}
	if v.Action == "whoami" {
		return nil
	}

	for _, s := range []string{v.TeamID, v.ProjectID, v.TaskID, v.LearningID} {
		if s != "" {
			if _, err := uuid.Parse(s); err != nil {
				return fmt.Errorf("%w: IDs must be UUIDs", ErrInvalid)
			}
		}
	}
	if op.scope != globalScope && v.TeamID == "" {
		return fmt.Errorf("%w: team_id required", ErrInvalid)
	}
	if v.Version < 0 {
		return ErrInvalid
	}
	if len(v.Criteria) > 20 || len(v.Dependencies) > 20 || len(v.Evidence) > 40 || len(v.Steps) > 20 {
		return ErrInvalid
	}
	texts := []string{v.Name, v.Principal, v.Role, v.Repository, v.State, v.Agent, v.SessionRef, v.Branch, v.Checkpoint, v.NextStep, v.Revision, v.Artifact, v.Lesson, v.AppliesWhen, v.Limitations, v.Query}
	texts = append(texts, v.Criteria...)
	texts = append(texts, v.Steps...)
	for _, e := range v.Evidence {
		texts = append(texts, e.Check, e.Status, e.Revision, e.Source)
	}
	for _, s := range texts {
		if len(s) > 8000 || strings.ContainsRune(s, '\x00') {
			return ErrInvalid
		}
	}
	if len(v.Principal) > 512 {
		return ErrInvalid
	}
	for _, link := range []string{v.Repository, v.Artifact} {
		if link == "" {
			continue
		}
		u, err := url.Parse(link)
		if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
			return fmt.Errorf("%w: links require HTTPS without credentials, query or fragment", ErrInvalid)
		}
	}
	return nil
}
