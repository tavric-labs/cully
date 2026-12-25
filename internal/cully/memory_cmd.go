package cully

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/mcp-runtime/cully/internal/app"
)

const memoryUsage = `usage: cully memory backfill [--run] [--yes] [--cap TOKENS] [--mcp-url URL] [--list N]

  Capture memory from sessions that were analysed before automatic capture existed.
  Without --run it is a dry run: it counts the sessions, estimates the tokens and lists what would be created,
  updated or left unchanged, and writes nothing. --run writes, newest sessions first, until memory is complete
  or every Claude account is out of budget (add --cap TOKENS to set a limit), skipping what is already captured; run
  it again to continue. It honours the capture pause and
  the folders left out in Setup, and never analyses a session itself. Ctrl+C stops it cleanly.`

// RunMemory is `cully memory`, for work on Cully's memory from the terminal.
func RunMemory(w io.Writer, in io.Reader, args []string) error {
	if len(args) == 0 || args[0] != "backfill" {
		return runLocalMemory(w, in, args)
	}
	var run, yes bool
	capTokens, list := uiBackfillDefaultCap, 20
	var rest []string
	for i := 1; i < len(args); i++ {
		switch a := args[i]; {
		case a == "-h" || a == "--help":
			fmt.Fprintln(w, memoryUsage)
			return nil
		case a == "--run":
			run = true
		case a == "--yes" || a == "-y":
			yes = true
		case a == "--cap" || a == "--list":
			if i+1 >= len(args) {
				return fmt.Errorf("%s needs a number\n%s", a, memoryUsage)
			}
			n, err := strconv.Atoi(args[i+1])
			if err != nil || n < 0 {
				return fmt.Errorf("%s needs a whole number, got %q", a, args[i+1])
			}
			if a == "--cap" {
				capTokens = n
			} else {
				list = n
			}
			i++
		default:
			rest = append(rest, a)
		}
	}
	o, err := parseUIFlags(rest)
	if err != nil {
		return errors.New(memoryUsage + ": " + err.Error())
	}
	if plan := savedPlan(); plan.URL != "" && setupMode() == "mcp" && plan.URL == uiLocalDB().metaGet(metaSetupURL) && (o.MCPURL == "" || o.MCPURL == plan.URL) {
		if plan.Copy != "" {
			return errors.New("restart the UI to finish the pending state copy before backfill")
		}
		closeFn, err := activateState(&o.MCPURL)
		if err != nil {
			return err
		}
		defer closeFn()
	}
	if o.MCPURL != "" {
		if err := setupMCPURLOK(o.MCPURL); err != nil {
			return fmt.Errorf("--mcp-url: %w", err)
		}
	} else if call, closeMemory, ok := runningLocalMemory(); ok {
		// A running UI owns memory.db: go through its MCP server rather than opening the file a second time.
		fmt.Fprintln(w, "Using the running Cully UI's memory service.")
		defer closeMemory()
		setEmbeddedMemory(call)
		defer setEmbeddedMemory(nil)
	} else {
		_, call, closeMemory, err := app.LocalHandler("backfill", MemoryDBPath(), uiMemoryOwner())
		if err != nil {
			return fmt.Errorf("open the local memory service: %w", err)
		}
		defer closeMemory()
		setEmbeddedMemory(call)
		defer setEmbeddedMemory(nil)
	}
	m := newUIManager(uiConfig{HideSessionsIn: o.HideSessionsIn})
	m.cfg.ScoutStream = m.streamScout
	plan := m.backfillPlan(capTokens)
	printBackfillPlan(w, plan, list)
	if !run {
		fmt.Fprintln(w, "\nThis was a dry run; nothing was written. Add --run to capture.")
		return nil
	}
	if plan.Paused {
		return errors.New("capture is paused; resume it in Setup, Your mode, Memory capture, then run again")
	}
	if plan.InCap == 0 {
		fmt.Fprintln(w, "\nNothing to write.")
		return nil
	}
	if !yes {
		fmt.Fprintf(w, "\nWrite %d records now (about %s estimated tokens)? [y/N] ", plan.InCap, uiBackfillK(plan.TokensCap))
		line, _ := bufio.NewReader(in).ReadString('\n')
		if a := strings.ToLower(strings.TrimSpace(line)); a != "y" && a != "yes" {
			fmt.Fprintln(w, "Cancelled; nothing was written.")
			return nil
		}
	}
	if err := m.backfillStart(capTokens); err != nil {
		return err
	}
	sigs := make(chan os.Signal, 1)
	signal.Notify(sigs, os.Interrupt, syscall.SIGTERM)
	finished := make(chan struct{})
	defer close(finished)
	defer signal.Stop(sigs)
	go func() {
		select {
		case <-sigs:
			fmt.Fprintln(w, "\nStopping after the record in progress...")
			m.backfillStop()
		case <-finished:
		}
	}()
	rt := m.backfillRT()
	tick := time.NewTicker(500 * time.Millisecond)
	defer tick.Stop()
	lastDone := -1
	for rt.snapshot().Status == uiBfRunning {
		<-tick.C
		if st := rt.snapshot(); st.Done != lastDone && st.Total > 0 {
			lastDone = st.Done
			fmt.Fprintf(w, "\r%d of %d records, about %s tokens", st.Done, st.Total, uiBackfillK(st.Tokens))
		}
	}
	m.backfillWait()
	st := rt.snapshot()
	fmt.Fprintf(w, "\n%s\nCreated %d, updated %d, unchanged %d, left out %d; about %s tokens.\n", st.Message, st.Created, st.Updated, st.Unchanged, st.Skipped, uiBackfillK(st.Tokens))
	if st.Status == uiBfFailed {
		return errors.New("backfill stopped: " + st.Message)
	}
	return nil
}

func printBackfillPlan(w io.Writer, p uiBackfillPlan, list int) {
	fmt.Fprintf(w, "Analysed sessions found: %d\n", p.Sessions)
	fmt.Fprintf(w, "  would create:  %d\n  would update:  %d\n  unchanged:     %d\n  left out:      %d\n", p.Create, p.Update, p.Unchanged, p.Skipped)
	fmt.Fprintf(w, "Estimated tokens: about %s for everything; about %s for the %d that fit the %s cap", uiBackfillK(p.Tokens), uiBackfillK(p.TokensCap), p.InCap, uiBackfillK(p.Cap))
	if p.Left > 0 {
		fmt.Fprintf(w, " (%d would wait for another run)", p.Left)
	}
	fmt.Fprintln(w, ".")
	if p.Note != "" {
		fmt.Fprintln(w, p.Note)
	}
	shown := 0
	for _, it := range p.Items {
		if shown >= list {
			break
		}
		if it.Action == uiBfUnchanged {
			continue
		}
		if shown == 0 {
			fmt.Fprintln(w, "\nNewest first:")
		}
		extra := ""
		if it.Reason != "" {
			extra = " (" + it.Reason + ")"
		}
		fmt.Fprintf(w, "  %-9s %s  %s%s\n", it.Action, it.Updated.Format("2006-01-02"), it.Title, extra)
		shown++
	}
}
