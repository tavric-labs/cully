package cully

import "io"

// RunTeam runs `cully team ...` for the CLI entry point.
func RunTeam(in io.Reader, out io.Writer, args []string) error {
	return runTeamCommand(args, in, out)
}

func init() {
	teamVoiceLookup = func(name string) (Teammate, bool) {
		team, err := loadTeam()
		if err != nil {
			return Teammate{}, false
		}
		for _, t := range team {
			if t.Name == name {
				return t, true
			}
		}
		return Teammate{}, false
	}
}
