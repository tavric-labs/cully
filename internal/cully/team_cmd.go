package cully

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"strings"
)

const teamUsage = `usage: cully team list
       cully team add NAME "responsibility" [--yes]
       cully team edit NAME [--responsibility TEXT] [--watch a,b] [--memory task|none]
       cully team pause NAME | resume NAME | remove NAME`

func runTeamCommand(args []string, in io.Reader, out io.Writer) error {
	if len(args) == 0 {
		return errors.New(teamUsage)
	}
	sub, rest := args[0], args[1:]
	switch sub {
	case "list":
		all, err := loadTeam()
		if err != nil {
			return err
		}
		for _, t := range all {
			state := "active"
			if t.Paused {
				state = "paused"
			}
			kind := ""
			if t.BuiltIn {
				kind = " (built in)"
			}
			fmt.Fprintf(out, "@%s%s  %s  [%s]  watches %s  memory %s\n", t.Name, kind, t.Role, state, strings.Join(t.Watches, ","), t.Memory)
		}
		return nil
	case "add":
		return teamAdd(rest, in, out)
	case "edit":
		return teamEdit(rest, out)
	case "pause", "resume", "remove":
		if len(rest) != 1 {
			return errors.New(teamUsage)
		}
		name := strings.TrimPrefix(rest[0], "@")
		var err error
		switch sub {
		case "pause":
			err = setTeammatePaused(name, true)
		case "resume":
			err = setTeammatePaused(name, false)
		default:
			err = removeTeammate(name)
		}
		if err != nil {
			return err
		}
		fmt.Fprintf(out, "%s: @%s\n", sub, name)
		return nil
	}
	return errors.New(teamUsage)
}

func printTeammate(out io.Writer, t Teammate) {
	fmt.Fprintf(out, "@%s\n  role:           %s\n  responsibility: %s\n  goal:           %s\n  watches:        %s\n  memory:         %s\n  limits:         %d/hour, %ds cooldown\n",
		t.Name, t.Role, t.Responsibility, t.Goal, strings.Join(t.Watches, ", "), t.Memory, t.HourLimit, t.CooldownSecs)
}

func teamAdd(args []string, in io.Reader, out io.Writer) error {
	yes := false
	var pos []string
	for _, a := range args {
		if a == "--yes" || a == "-y" {
			yes = true
		} else {
			pos = append(pos, a)
		}
	}
	if len(pos) < 2 {
		return errors.New(teamUsage)
	}
	name := strings.TrimPrefix(pos[0], "@")
	t := draftTeammate(name, strings.Join(pos[1:], " "))
	if err := validateTeammate(&t); err != nil {
		return err
	}
	if all, err := loadTeam(); err == nil {
		for _, x := range all {
			if x.Name == name {
				return fmt.Errorf("@%s already exists; use `cully team edit`", name)
			}
		}
	}
	printTeammate(out, t)
	if !yes {
		fmt.Fprint(out, "Add this teammate? [y/N] ")
		line, _ := bufio.NewReader(in).ReadString('\n')
		if a := strings.ToLower(strings.TrimSpace(line)); a != "y" && a != "yes" {
			fmt.Fprintln(out, "not added")
			return nil
		}
	}
	if err := saveTeammate(t); err != nil {
		return err
	}
	fmt.Fprintf(out, "added @%s\n", name)
	return nil
}

func teamEdit(args []string, out io.Writer) error {
	if len(args) == 0 {
		return errors.New(teamUsage)
	}
	name := strings.TrimPrefix(args[0], "@")
	all, err := loadTeam()
	if err != nil {
		return err
	}
	var t *Teammate
	for i := range all {
		if all[i].Name == name {
			t = &all[i]
		}
	}
	if t == nil {
		return fmt.Errorf("no teammate named %q", name)
	}
	changed := false
	rest := args[1:]
	for i := 0; i < len(rest); i++ {
		flag, val, hasVal := strings.Cut(rest[i], "=")
		if !hasVal {
			if i+1 >= len(rest) {
				return fmt.Errorf("%s needs a value", flag)
			}
			i++
			val = rest[i]
		}
		switch flag {
		case "--responsibility":
			d := draftTeammate(name, val)
			t.Responsibility, t.Role, t.Goal = d.Responsibility, d.Role, d.Goal
			if !teamFlagSeen(rest, "--watch") {
				t.Watches = d.Watches
			}
		case "--watch":
			t.Watches = nil
			for _, w := range strings.Split(val, ",") {
				if w = strings.TrimSpace(w); w != "" {
					t.Watches = append(t.Watches, w)
				}
			}
		case "--memory":
			t.Memory = val
		default:
			return fmt.Errorf("unknown flag %s", flag)
		}
		changed = true
	}
	if !changed {
		return errors.New(teamUsage)
	}
	if err := saveTeammate(*t); err != nil {
		return err
	}
	fmt.Fprintf(out, "updated @%s\n", name)
	return nil
}

func teamFlagSeen(args []string, flag string) bool {
	for _, a := range args {
		if a == flag || strings.HasPrefix(a, flag+"=") {
			return true
		}
	}
	return false
}
