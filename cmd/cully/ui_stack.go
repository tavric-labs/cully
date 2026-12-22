package main

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

func runUIStack(args []string) error {
	flags := flag.NewFlagSet("cully ui stack", flag.ContinueOnError)
	file := flags.String("file", "deploy/compose.ui.yaml", "path to the UI Compose file")
	envFile := flags.String("env-file", "", "path to the UI stack environment file")
	project := flags.String("project", "cully-ui", "Compose project name")
	prebuilt := flags.Bool("prebuilt", false, "run prebuilt Cully binaries from the Compose overlay")
	sshAgent := flags.Bool("ssh-agent", false, "forward the configured SSH agent to the task server")
	hostServer := flags.Bool("host-server", false, "serve the browser and tasks as one systemd user service")
	hostUnit := flags.String("host-unit", "cully-ui.service", "systemd user service for native mode")
	flags.Usage = func() {
		fmt.Fprintln(flags.Output(), "usage: cully ui stack [--file FILE] [--env-file FILE] [--project NAME] [--prebuilt] [--ssh-agent] up|status|reload-ui|reload-server|logs|code|stop")
		fmt.Fprintln(flags.Output(), "       cully ui stack --host-server [--host-unit UNIT] up|status|reload-server|reload-ui|logs|code|stop")
		flags.PrintDefaults()
	}
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if flags.NArg() != 1 {
		return errors.New("choose one UI stack action; see cully ui stack --help")
	}
	if *hostServer {
		if err := rejectDockerOnlyFlags(flags); err != nil {
			return err
		}
		return runNativeUIStack(flags.Arg(0), *hostUnit)
	}
	buildFlag := "--build"
	if *prebuilt {
		buildFlag = "--no-build"
	}
	var action []string
	switch flags.Arg(0) {
	case "up":
		action = []string{"up", "-d", buildFlag}
	case "status":
		action = []string{"ps"}
	case "reload-ui":
		action = []string{"up", "-d", "--no-deps", "--force-recreate", buildFlag, "cully-ui"}
	case "reload-server":
		action = []string{"up", "-d", "--no-deps", "--force-recreate", buildFlag, "cully-server"}
	case "logs":
		action = []string{"logs", "--tail", "100"}
	case "code":
		executable := "cully"
		if *prebuilt {
			executable = "/cully-release/cully-server"
		}
		action = []string{"exec", "-T", "cully-server", executable, "ui", "code"}
	case "stop":
		action = []string{"stop"}
	default:
		return fmt.Errorf("unknown UI stack action %q", flags.Arg(0))
	}
	bin := "docker-compose"
	var command []string
	if probe := exec.Command("docker", "compose", "version"); probe.Run() == nil {
		bin, command = "docker", []string{"compose"}
	}
	command = append(command, "--project-name", *project, "--file", *file)
	if *prebuilt {
		command = append(command, "--file", filepath.Join(filepath.Dir(*file), "compose.ui.prebuilt.yaml"))
	}
	if *sshAgent {
		command = append(command, "--file", filepath.Join(filepath.Dir(*file), "compose.ui.ssh-agent.yaml"))
	}
	if *envFile != "" {
		command = append(command, "--env-file", *envFile)
	}
	cmd := exec.Command(bin, append(command, action...)...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("Cully UI stack %s: %w", flags.Arg(0), err)
	}
	return nil
}

// rejectDockerOnlyFlags fails when a flag that only configures the Docker
// stack was set explicitly together with --host-server, where it would be
// silently ignored.
func rejectDockerOnlyFlags(flags *flag.FlagSet) error {
	var set []string
	flags.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "file", "env-file", "project", "prebuilt", "ssh-agent":
			set = append(set, "--"+f.Name)
		}
	})
	if len(set) > 0 {
		return fmt.Errorf("%s apply to Docker stacks and cannot be used with --host-server", strings.Join(set, ", "))
	}
	return nil
}
