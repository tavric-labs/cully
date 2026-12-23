package cully

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"github.com/mcp-runtime/cully/internal/app"
	"github.com/mcp-runtime/cully/internal/embed"
	"github.com/mcp-runtime/cully/internal/transport/authlimit"
	"io"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"
)

const uiUsage = "usage: cully ui [--addr HOST:PORT] [--repo DIR]... [--agent claude|codex|cursor]... [--mode auto|subscription|api|login] [--token-file FILE] [--memory auto|local|mcp] [--mcp-url URL] [--relay URL [--relay-name NAME] [--relay-token-file FILE]] [--max-agents N] [--tls-cert FILE --tls-key FILE] [--quiet]\n       cully ui url\n       cully ui status\n       cully ui code\n       cully ui webhook [--rotate]\n       cully ui sync"

type uiOptions struct {
	Addr           string
	Repos          []string
	Tokens         string
	Mode           string
	Memory         string
	MaxAgents      int
	TLSCert        string
	TLSKey         string
	Quiet          bool
	MCPURL         string // a hosted Cully MCP to use instead of the embedded local service
	Relay          string // a relay to take app commands from (https URL)
	RelayTokenFile string // file holding the relay's host secret
	RelayName      string // the name this machine uses on the relay

	NoConflictAlerts bool
	Agents           []string // agents you launch Cully with; the UI focuses on these
	HideSessionsIn   []string // folders whose sessions are never listed
}

type uiAgentFlag []string

func (a *uiAgentFlag) String() string     { return strings.Join(*a, ",") }
func (a *uiAgentFlag) Set(v string) error { *a = append(*a, v); return nil }

type uiRepoFlag []string

func (r *uiRepoFlag) String() string     { return strings.Join(*r, ",") }
func (r *uiRepoFlag) Set(v string) error { *r = append(*r, v); return nil }

func parseUIFlags(args []string) (uiOptions, error) {
	fs := flag.NewFlagSet("ui", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	var repos uiRepoFlag
	var agents uiAgentFlag
	var hide uiRepoFlag
	o := uiOptions{}
	fs.StringVar(&o.Addr, "addr", "127.0.0.1:7777", "listen address")
	fs.Var(&repos, "repo", "git repository agents may work in (repeatable; default: current directory)")
	fs.StringVar(&o.Tokens, "token-file", defaultUITokensFile(), "env file with Claude subscription tokens, ANTHROPIC_API_KEY and/or OPENAI_API_KEY")
	fs.StringVar(&o.Tokens, "tokens", defaultUITokensFile(), "same as --token-file")
	fs.StringVar(&o.Memory, "memory", "auto", "how Cully keeps memory: local (SQLite files on this machine), mcp (the Cully MCP) or auto (detect from the agents' MCP setup); overrides CULLY_MEMORY")
	fs.StringVar(&o.Mode, "mode", "auto", "choose subscription, api, login or auto for Claude; a configured OPENAI_API_KEY always enables Codex API sign-in")
	fs.IntVar(&o.MaxAgents, "max-agents", 4, "agents running at once")
	fs.StringVar(&o.TLSCert, "tls-cert", "", "TLS certificate file")
	fs.StringVar(&o.TLSKey, "tls-key", "", "TLS key file")
	fs.Var(&hide, "hide-sessions-in", "a folder whose sessions are never listed (repeatable; also CULLY_UI_HIDE_SESSIONS_IN, colon separated)")
	fs.Var(&agents, "agent", "an agent you launch Cully with: claude, codex or cursor (repeatable; the UI focuses on these)")
	fs.BoolVar(&o.NoConflictAlerts, "no-conflict-alerts", false, "do not warn agents when two of them edit the same file")
	fs.StringVar(&o.MCPURL, "mcp-url", os.Getenv("CULLY_MCP_URL"), "use this hosted Cully MCP (PostgreSQL and Mem0 elsewhere) instead of the embedded local service")
	fs.StringVar(&o.Relay, "relay", "", "connect out to this Cully relay (cully relay) and run the commands the phone app sends it")
	fs.StringVar(&o.RelayTokenFile, "relay-token-file", filepath.Join(cullyDir(), "relay-host-token"), "file holding the relay's host secret (from cully relay token host)")
	fs.StringVar(&o.RelayName, "relay-name", "", "the name this machine uses on the relay (default: its host name)")
	fs.BoolVar(&o.Quiet, "quiet", false, "do not print the sign-in link (another command shows it)")
	if err := fs.Parse(args); err != nil {
		return o, fmt.Errorf("%v\n%s", err, uiUsage)
	}
	if fs.NArg() != 0 {
		return o, fmt.Errorf("unexpected argument %q (to pick a folder use --repo DIR)\n%s", fs.Arg(0), uiUsage)
	}
	if (o.TLSCert == "") != (o.TLSKey == "") {
		return o, errors.New("--tls-cert and --tls-key go together")
	}
	switch o.Mode {
	case "auto", "subscription", "api", "login":
	default:
		return o, errors.New("--mode must be auto, subscription, api or login")
	}
	switch o.Memory {
	case "auto", "local", "mcp":
	default:
		return o, errors.New("--memory must be auto, local or mcp")
	}
	if o.MaxAgents < 1 {
		return o, errors.New("--max-agents must be at least 1")
	}
	for _, a := range agents {
		if !uiKnownAgent(a) {
			return o, errors.New("--agent must be claude, codex or cursor")
		}
	}
	o.Agents = agents
	for _, h := range append([]string(hide), strings.FieldsFunc(os.Getenv("CULLY_UI_HIDE_SESSIONS_IN"), func(r rune) bool { return r == ':' })...) {
		if !filepath.IsAbs(h) {
			return o, errors.New("--hide-sessions-in needs a full path")
		}
		o.HideSessionsIn = append(o.HideSessionsIn, filepath.Clean(h))
	}
	for _, r := range repos {
		if info, err := os.Stat(r); err != nil || !info.IsDir() {
			return o, fmt.Errorf("--repo %q is not an existing folder", r)
		}
	}
	o.Repos = repos
	if len(o.Repos) == 0 {
		o.Repos = []string{currentDir()}
	}
	return o, nil
}

func defaultUITokensFile() string {
	if p := os.Getenv("CULLY_UI_TOKENS_FILE"); p != "" {
		return p
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".cully", "tokens.env")
}

// uiLoopbackAddr reports whether a listen address is reachable only from this
// machine. An empty host means every interface.
func uiLoopbackAddr(addr string) bool {
	host, _, err := net.SplitHostPort(addr)
	if err != nil || host == "" {
		return false
	}
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func uiExposureWarning(o uiOptions) string {
	if uiLoopbackAddr(o.Addr) || o.TLSCert != "" {
		return ""
	}
	return "warning: listening on " + o.Addr + " over plain HTTP. The login token and agent output cross the network unencrypted. " +
		"Prefer --addr 127.0.0.1:7777 with an SSH tunnel (ssh -L 7777:127.0.0.1:7777 HOST), or pass --tls-cert and --tls-key."
}

// loadOrCreateUIToken returns the UI login token, creating it (mode 0600) on
// first use so the same URL keeps working across restarts.
func loadOrCreateUIToken() (string, error) {
	path := filepath.Join(cullyDir(), "ui-token")
	if b, err := os.ReadFile(path); err == nil {
		if tok := strings.TrimSpace(string(b)); len(tok) >= 32 {
			_ = os.Chmod(path, 0o600)
			return tok, nil
		}
	}
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	tok := hex.EncodeToString(raw)
	// Write a private temp file and link it into place: link fails if another process got there first, so
	// every process ends up with the one code in the file and no reader sees a half-written file.
	tmp, err := os.CreateTemp(filepath.Dir(path), ".ui-token-*")
	if err != nil {
		return "", err
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.WriteString(tok + "\n")
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return "", err
	}
	if err := os.Link(tmp.Name(), path); err != nil {
		if b, rerr := os.ReadFile(path); rerr == nil && len(strings.TrimSpace(string(b))) >= 32 {
			return strings.TrimSpace(string(b)), nil
		}
		// A short or unreadable old file: replace it atomically.
		if rerr := os.Rename(tmp.Name(), path); rerr != nil {
			return "", rerr
		}
	}
	return tok, nil
}

// RunUI implements `cully ui`: the browser UI for spawning and talking to agents.
func RunUI(w io.Writer, args []string) error {
	if len(args) > 0 && args[0] == "sync" {
		return runLocalSyncCLI(w, args[1:])
	}
	if len(args) > 0 && args[0] == "frontend" {
		return runUIFrontend(w, args[1:])
	}
	if len(args) > 0 && args[0] == "code" {
		if len(args) != 1 {
			return errors.New(uiUsage)
		}
		code, err := loadOrCreateUIToken()
		if err != nil {
			return err
		}
		_, err = fmt.Fprintln(w, code)
		return err
	}
	if len(args) > 0 && args[0] == "webhook" {
		tok, err := runUIWebhook(args[1:])
		if err != nil {
			return err
		}
		_, err = fmt.Fprintln(w, tok)
		return err
	}
	if len(args) > 0 && args[0] == "status" {
		if len(args) != 1 {
			return errors.New(uiUsage)
		}
		return printUIStatus(w)
	}
	if len(args) > 0 && args[0] == "url" {
		if len(args) != 1 {
			return errors.New(uiUsage)
		}
		link, _, err := EnsureUI(currentDir())
		if err != nil {
			return err
		}
		fmt.Fprintln(w, link)
		return nil
	}
	o, err := parseUIFlags(args)
	if err != nil {
		return err
	}
	if o.MCPURL != "" {
		if err := setupMCPURLOK(o.MCPURL); err != nil { // https, or http only to this machine
			return fmt.Errorf("--mcp-url: %w", err)
		}
	}
	if o.Relay != "" {
		if err := setupMCPURLOK(o.Relay); err != nil { // https, or http only to this machine
			return fmt.Errorf("--relay: %w", err)
		}
	}
	if o.Memory != "auto" {
		os.Setenv("CULLY_MEMORY", o.Memory) // the flag wins over the environment
	}
	tokens, openAIKey, err := applyUIAuthMode(o.Mode, o.Tokens)
	if err != nil {
		return err
	}
	token, err := loadOrCreateUIToken()
	if err != nil {
		return fmt.Errorf("create UI token: %w", err)
	}
	closeState, err := activateState(&o.MCPURL)
	if err != nil {
		return err
	}
	defer closeState()
	m := newUIManager(uiConfig{Repos: o.Repos, Tokens: tokens, OpenAIKey: openAIKey, MaxAgents: o.MaxAgents, NoConflictAlerts: o.NoConflictAlerts, TrackGoals: true, HideSessionsIn: o.HideSessionsIn})
	m.cfg.ScoutStream = m.streamScout
	m.launchAgents = append([]string(nil), o.Agents...)
	for _, a := range o.Agents {
		_ = m.mcp.markInUse(a)
	}
	if o.Quiet { // the log-file server: stamp each line so runs can be told apart
		w = newStampWriter(w)
		useStampedLog(w)
	}
	if hung, queued := m.recoverAfterRestart(); hung > 0 || queued > 0 {
		fmt.Fprintf(w, "restart: %d interrupted tasks can be resumed, %d queued tasks restored\n", hung, queued)
	}
	ln, err := net.Listen("tcp", o.Addr)
	if err != nil {
		if errors.Is(err, syscall.EADDRINUSE) {
			return fmt.Errorf("port %s is already in use, perhaps by another cully ui. Run `cully ui url` to get the link to the one that is running, or start this one on a free port with --addr 127.0.0.1:0", o.Addr)
		}
		return fmt.Errorf("cannot listen on %s: %w", o.Addr, err)
	}
	scheme := "http"
	if o.TLSCert != "" {
		scheme = "https"
	}
	endpoint := uiServerAddress{Scheme: scheme, Addr: ln.Addr().String()}
	defer recordUIServer(endpoint)()
	if !o.Quiet {
		fmt.Fprintf(w, "Cully UI  %s?token=%s\n", endpoint.link(), token)
	}
	if repos := m.repoList(); len(repos) > 0 {
		fmt.Fprintf(w, "folders: %s\n", strings.Join(repoPaths(repos), ", "))
	} else {
		fmt.Fprintln(w, "folders: none yet; add a git repository folder from the page")
	}
	if tokens.count() > 0 {
		fmt.Fprintf(w, "tokens: %d, assigned round-robin\n", tokens.count())
	}
	if openAIKey != "" {
		fmt.Fprintln(w, "Codex: OpenAI API key configured")
	}
	if warn := uiExposureWarning(o); warn != "" {
		fmt.Fprintln(w, warn)
	}
	if !SetupDone() {
		fmt.Fprintln(w, "Setup is not finished: open the Setup page in the UI, or run cully setup")
	}
	handler := newUIServer(m, token, uiLoopbackAddr(o.Addr))
	if o.MCPURL != "" {
		uiHostedMCPURL.Store(&o.MCPURL)
		fmt.Fprintf(w, "memory: hosted service at %s (the UI embeds no data service)\n", o.MCPURL)
	} else {
		local, err := app.OpenLocal("embedded", MemoryDBPath(), uiMemoryOwner(), uiLogSource)
		if err != nil {
			return fmt.Errorf("start the embedded memory service: %w", err)
		}
		defer local.Close()
		setEmbeddedMemory(local.Call)
		defer setEmbeddedMemory(nil)
		setEmbeddedService(&local.Service)
		defer setEmbeddedService(nil)
		// With the local model set up, searches also rank by meaning and fuse that with the keyword ranking.
		if q, ok := local.Service.Store.(interface{ SetQueryEmbedder(func() embed.Embedder) }); ok {
			q.SetQueryEmbedder(m.embed.embedder)
		}
		handler = uiMountMemory(handler, local.Handler, token, uiLoopbackAddr(o.Addr))
		fmt.Fprintf(w, "memory: embedded local service (SQLite + sqlite-vec) at %smcp, sign-in code as Bearer token\n", endpoint.link())
	}
	srv := &http.Server{Handler: handler, ReadHeaderTimeout: 10 * time.Second}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	// One process indexes at a time. If a curator already holds the lock, this page follows what it writes.
	if release, ok := uiIndexerLock(); ok {
		defer release()
		m.indexerRole = "indexer"
		go m.runIndexer(ctx)
	} else {
		m.indexerRole = "follower"
		fmt.Fprintln(w, "A Cully curator is keeping the library up to date; this page shows its work.")
		go m.followIndexer(ctx)
	}
	go m.prewarmAPI() // the first page load finds the heavy answers built
	if o.Relay != "" {
		b, err := os.ReadFile(o.RelayTokenFile)
		tok := strings.TrimSpace(string(b))
		if err != nil || len(tok) < 32 {
			return fmt.Errorf("--relay needs the relay's host secret in %s (cully relay token host, run where the relay runs)", o.RelayTokenFile)
		}
		name := o.RelayName
		if name == "" {
			name, _ = os.Hostname()
		}
		name = strings.Trim(regexp.MustCompile(`[^A-Za-z0-9._-]+`).ReplaceAllString(name, "-"), "-.")
		if !relayHostName.MatchString(name) {
			return fmt.Errorf("--relay-name must be letters, digits, . _ - (up to 40); got %q", name)
		}
		fmt.Fprintf(w, "relay: taking app commands from %s as %s\n", o.Relay, name)
		go runRelayClient(ctx, m, o.Relay, tok, name, func(f string, a ...any) { fmt.Fprintf(os.Stderr, f+"\n", a...) })
	}
	go func() {
		<-ctx.Done()
		m.stopAll()
		shutdown, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		if srv.Shutdown(shutdown) != nil {
			_ = srv.Close()
		}
	}()
	if o.TLSCert != "" {
		err = srv.ServeTLS(ln, o.TLSCert, o.TLSKey)
	} else {
		err = srv.Serve(ln)
	}
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

// uiMemoryOwner is who the embedded service stores memory for: the person running Cully.
func uiMemoryOwner() string {
	if u := strings.TrimSpace(os.Getenv("USER")); u != "" {
		return u
	}
	return "local"
}

// uiMountMemory serves the embedded memory service at /mcp on the UI's own listener, behind the same sign-in
// code the UI uses (as a Bearer token), because the service itself has no accounts.
func uiMountMemory(ui, mcp http.Handler, token string, loopback bool) http.Handler {
	limiter := authlimit.New()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/mcp" && !strings.HasPrefix(r.URL.Path, "/mcp/") {
			ui.ServeHTTP(w, r)
			return
		}
		if !uiRequestOriginOK(r, loopback) {
			uiError(w, http.StatusForbidden, "cross-origin request refused")
			return
		}
		if !limiter.Check(w, r) {
			return
		}
		got, _ := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		if subtle.ConstantTimeCompare([]byte(got), []byte(token)) != 1 {
			if got != "" {
				limiter.Reject(r)
			}
			uiError(w, http.StatusUnauthorized, "send the Cully sign-in code as a Bearer token")
			return
		}
		limiter.Accept(r)
		mcp.ServeHTTP(w, r)
	})
}
