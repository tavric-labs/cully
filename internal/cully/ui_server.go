package cully

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/mcp-runtime/cully/internal/transport/authlimit"
)

//go:embed ui_static
var uiStaticFS embed.FS

const (
	uiCSP = "default-src 'none'; script-src 'self'; style-src 'self'; connect-src 'self'; img-src 'self' data:; media-src blob:; " +
		"frame-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'"
	// the diagram frame runs Mermaid, which styles itself inline; it is sandboxed, has no network
	// and no access to the page, and may be framed only by this site
	// sandbox allow-scripts keeps it opaque-origin even if someone opens the frame address as a page
	uiDiagramCSP  = "default-src 'none'; script-src 'self'; style-src 'unsafe-inline'; img-src data:; font-src data:; frame-ancestors 'self'; base-uri 'none'; form-action 'none'; sandbox allow-scripts"
	uiBodyLimit   = 1 << 20
	uiCookieName  = "cully_ui"
	uiPanelBudget = 25 * time.Second
)

// uiBuildID identifies this build of the server and its embedded page. It is
// sent on every response so a page left open across a restart can tell it is
// stale and offer a reload.
var uiBuildID = uiComputeBuild()

func uiComputeBuild() string {
	files := map[string]string{}
	_ = fs.WalkDir(uiStaticFS, "ui_static", func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			b, _ := uiStaticFS.ReadFile(p)
			files[p] = string(b)
		}
		return nil
	})
	if exe, err := os.Executable(); err == nil {
		if info, err := os.Stat(exe); err == nil {
			files["<executable>"] = fmt.Sprintf("%d %d", info.Size(), info.ModTime().UnixNano())
		}
	}
	return uiBuildFrom(files)
}

func uiBuildFrom(files map[string]string) string {
	names := make([]string, 0, len(files))
	for n := range files {
		names = append(names, n)
	}
	sort.Strings(names)
	h := sha256.New()
	for _, n := range names {
		h.Write([]byte(n))
		h.Write([]byte{0})
		h.Write([]byte(files[n]))
		h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil))[:12]
}

var uiPanels = []string{"advisor", "scout", "handoff", "status", "timeline", "replay", "suggestions", "impact", "jobs", "rescue"}

var uiANSI = regexp.MustCompile(`\x1b\[[0-9;?]*[ -/]*[@-~]|\x1b\][^\x07\x1b]*(\x07|\x1b\\)|\x1b[()][A-Za-z0-9]`)

func uiStripANSI(s string) string { return uiANSI.ReplaceAllString(s, "") }

type uiServer struct {
	m        *uiManager
	token    string
	cookie   string
	loopback bool
	apps     *uiAppStore
	limiter  *authlimit.Limiter
}

// newUIServer returns the UI handler. loopback true means the listener is
// bound to a loopback address, so requests with any other Host are refused
// (DNS rebinding); the token is required either way.
func newUIServer(m *uiManager, token string, loopback bool) http.Handler {
	// Browsers share cookies across ports on the same host. Keep Cully
	// instances with distinct login tokens from overwriting each other.
	digest := sha256.Sum256([]byte(token))
	s := &uiServer{m: m, token: token, cookie: uiCookieName + "_" + hex.EncodeToString(digest[:8]), loopback: loopback, apps: newUIAppStore(), limiter: authlimit.New()}
	static, _ := fs.Sub(uiStaticFS, "ui_static")
	mux := http.NewServeMux()
	mux.Handle("GET /api/info", s.api(s.info))
	mux.HandleFunc("POST /webhook/task", s.webhookTask)
	mux.HandleFunc("GET /webhook/tasks", s.webhookList)
	mux.HandleFunc("GET /webhook/task/{id}", s.webhookStatus)
	mux.HandleFunc("POST /webhook/task/{id}/message", s.webhookMessage)
	mux.HandleFunc("POST /webhook/task/{id}/stop", s.webhookStop)
	mux.HandleFunc("POST /webhook/task/{id}/permission/{pid}", s.webhookPermission)
	mux.Handle("GET /api/interrupted", s.api(s.interruptedGet))
	s.setupRoutes(mux)
	s.backfillRoutes(mux)
	mux.Handle("GET /api/memory-capture", s.api(s.captureGet))
	mux.Handle("POST /api/memory-capture", s.api(s.capturePost))
	mux.Handle("GET /api/memory", s.api(s.memoryInfoGet))
	mux.Handle("GET /api/memory/records", s.api(s.memoryRecords))
	mux.Handle("GET /api/memory/records/{id}", s.api(s.memoryRecord))
	mux.Handle("POST /api/memory/records/{id}", s.api(s.memoryEdit))
	mux.Handle("POST /api/memory/records/{id}/pin", s.api(s.memoryPin))
	mux.Handle("DELETE /api/memory/records/{id}", s.api(s.memoryDelete))
	mux.Handle("POST /api/memory/forget", s.api(s.memoryForget))
	mux.Handle("GET /api/memory/export", s.api(s.memoryExport))
	mux.Handle("GET /api/agents", s.api(s.listAgents))
	mux.Handle("POST /api/agents", s.api(s.createAgent))
	mux.Handle("GET /api/agents/{id}", s.api(s.getAgent))
	mux.Handle("GET /api/agents/{id}/events", s.api(s.events))
	mux.Handle("GET /api/agents/{id}/activity", s.api(s.agentActivity))
	mux.Handle("GET /api/agents/{id}/graph", s.api(s.agentGraph))
	mux.Handle("GET /api/tasks/{id}/graph", s.api(s.taskGraph))
	mux.Handle("POST /api/agents/{id}/message", s.api(s.message))
	mux.Handle("GET /api/agents/{id}/queue", s.api(s.queueOfAgent))
	mux.Handle("DELETE /api/agents/{id}/queue/{qid}", s.api(s.queueCancel))
	mux.Handle("POST /api/agents/{id}/queue/{qid}/promote", s.api(s.queuePromote))
	mux.Handle("POST /api/agents/{id}/stop", s.api(s.stop))
	mux.Handle("GET /api/agents/{id}/handoff", s.api(s.handoff))
	mux.Handle("GET /api/agents/{id}/transcript", s.api(s.transcriptGet))
	mux.Handle("GET /api/agents/{id}/diff", s.api(s.diff))
	mux.Handle("GET /api/agents/{id}/checkpoints", s.api(s.checkpointList))
	mux.Handle("GET /api/agents/{id}/checkpoints/{n}/diff", s.api(s.checkpointDiffGet))
	mux.Handle("POST /api/agents/{id}/checkpoints/{n}/diff", s.api(s.checkpointDiffGet))
	mux.Handle("POST /api/agents/{id}/checkpoints/{n}/revert", s.api(s.checkpointRevert))
	mux.Handle("GET /api/board", s.api(s.board))
	mux.Handle("GET /api/admin/tools", s.api(s.adminToolsGet))
	mux.Handle("PUT /api/admin/tools", s.api(s.adminToolsPut))
	mux.Handle("GET /api/queue", s.api(s.queueList))
	mux.Handle("POST /api/queue", s.api(s.queueAdd))
	mux.Handle("DELETE /api/queue/{id}", s.api(s.queueRemove))
	mux.Handle("POST /api/queue/{id}/start", s.api(s.queueStart))
	mux.Handle("POST /api/fanout", s.api(s.fanout))
	mux.Handle("GET /api/recipes", s.api(s.recipesGet))
	mux.Handle("GET /api/groups/{id}", s.api(s.groupGet))
	mux.Handle("GET /api/fs", s.api(s.browse))
	mux.Handle("GET /api/files", s.api(s.filesGet))
	mux.Handle("POST /api/setup/{agent}/enable", s.api(s.enableAgent))
	mux.Handle("POST /api/setup/advisor/start", s.api(s.startAdvisor))
	mux.Handle("POST /api/mcp/{agent}/connect", s.api(s.connectMCP))
	mux.Handle("GET /api/jobs", s.api(s.jobList))
	mux.Handle("GET /api/jobs/{name}/runs", s.api(s.jobRunsList))
	mux.Handle("GET /api/jobs/{name}/runs/{id}", s.api(s.jobRunGet))
	mux.Handle("POST /api/jobs/{name}/run", s.api(s.runJob))
	mux.Handle("POST /api/jobs/draft", s.api(s.jobDraftH))
	mux.Handle("POST /api/jobs", s.api(s.jobCreateH))
	mux.Handle("PUT /api/jobs/{name}", s.api(s.jobEditH))
	mux.Handle("DELETE /api/jobs/{name}", s.api(s.jobRemoveH))
	mux.Handle("POST /api/jobs/{name}/pause", s.api(s.jobPauseH(true)))
	mux.Handle("POST /api/jobs/{name}/resume", s.api(s.jobPauseH(false)))
	mux.Handle("POST /api/scout/run", s.api(s.scoutRun))
	mux.Handle("GET /api/scout/runs", s.api(s.scoutRunList))
	mux.Handle("GET /api/setup", s.api(s.setup))
	mux.Handle("GET /api/impact", s.api(s.impact))
	mux.Handle("GET /api/activity", s.api(s.activity))
	mux.Handle("GET /api/sessions", s.api(s.sessionList))
	mux.Handle("GET /api/history", s.api(s.historyList))
	mux.Handle("GET /api/sessions/library", s.api(s.libraryGet))
	mux.Handle("GET /api/sessions/evals", s.api(s.evalList))
	mux.Handle("GET /api/evals/runs", s.api(s.evalRunsGet))
	mux.Handle("GET /api/evals/quality", s.api(s.evalQualityGet))
	mux.Handle("GET /api/evals/plan", s.api(s.evalPlanGet))
	mux.Handle("GET /api/coach", s.api(s.coachGetH))
	mux.Handle("GET /api/running", s.api(s.runningGet))
	mux.Handle("GET /api/limits", s.api(s.limitsGet))
	mux.Handle("GET /api/rules", s.api(s.rulesGet))
	mux.Handle("POST /api/rules/propose", s.api(s.rulesProposeH))
	mux.Handle("POST /api/rules/{id}/approve", s.api(s.rulesApproveH))
	mux.Handle("POST /api/rules/{id}/dismiss", s.api(s.rulesDismissH))
	mux.Handle("GET /api/harness", s.api(s.harnessGet))
	mux.Handle("POST /api/harness/probe", s.api(s.harnessProbe))
	mux.Handle("GET /api/harness/server", s.api(s.harnessServerGet))
	mux.Handle("GET /api/harness/commands", s.api(s.slashGet))
	mux.Handle("POST /api/harness/server/details", s.api(s.harnessServerLoad))
	mux.Handle("GET /api/usage", s.api(s.usageGet))
	mux.Handle("GET /api/agents/health", s.api(s.agentHealthH))
	mux.Handle("POST /api/agents/health/dismiss", s.api(s.agentHealthDismissH))
	mux.Handle("GET /api/agent-suggestions", s.api(s.agentSuggestListH))
	mux.Handle("POST /api/agent-suggestions/run", s.api(s.agentSuggestRunH))
	mux.Handle("POST /api/agent-suggestions/{id}/{state}", s.api(s.agentSuggestSetH))
	mux.Handle("GET /api/identities", s.api(s.identityListH))
	mux.Handle("POST /api/identities", s.api(s.identityCreateH))
	mux.Handle("PUT /api/identities/{id}", s.api(s.identityUpdateH))
	mux.Handle("DELETE /api/identities/{id}", s.api(s.identityDeleteH))
	mux.Handle("POST /api/identities/draft", s.api(s.agentDraftH))
	mux.Handle("GET /api/identities/{id}/export", s.api(s.identityExportH))
	mux.Handle("POST /api/identities/{id}/run", s.api(s.identityRunH))
	mux.Handle("POST /api/identities/{id}/approve", s.api(s.identityApproveH))
	mux.Handle("GET /api/identities/{id}/evals", s.api(s.agentEvalsGet))
	mux.Handle("POST /api/identities/{id}/evals/suggest", s.api(s.agentEvalsSuggest))
	mux.Handle("POST /api/identities/{id}/evals/run", s.api(s.agentEvalsRun))
	mux.Handle("POST /api/identities/{id}/evals/{cid}/approve", s.api(s.agentEvalsApprove))
	mux.Handle("DELETE /api/identities/{id}/evals/{cid}", s.api(s.agentEvalsRemove))
	mux.Handle("GET /api/research", s.api(s.researchGet))
	mux.Handle("GET /api/feed", s.api(s.feedGet))
	mux.Handle("GET /api/agents/{id}/report", s.api(s.reportGet))
	mux.Handle("GET /api/harness/capabilities", s.api(s.capabilitiesGet))
	mux.Handle("GET /api/harness/probe", s.api(s.probeGet))
	mux.Handle("POST /api/harness/probe/refresh", s.api(s.probeRefresh))
	mux.Handle("GET /api/pause", s.api(s.pauseGet))
	mux.Handle("POST /api/pause", s.api(s.pauseSet))
	s.workerRoutes(mux)
	mux.Handle("GET /api/harness/available", s.api(s.harnessAvailable))
	mux.Handle("GET /api/harness/default", s.api(s.defaultHarnessGet))
	mux.Handle("POST /api/harness/default", s.api(s.defaultHarnessSet))
	mux.Handle("POST /api/tasks/{id}/switch", s.api(s.taskSwitchH))
	mux.Handle("GET /api/tasks", s.api(s.tasksGet))
	mux.Handle("POST /api/tasks/{id}/continue", s.api(s.taskContinueH))
	mux.Handle("POST /api/tasks/{id}/close", s.api(s.taskCloseH))
	mux.Handle("POST /api/limits/refresh", s.api(s.limitsRefresh))
	mux.Handle("GET /api/harness/tools", s.api(s.harnessToolsGet))
	mux.Handle("GET /api/harness/mcp-audit", s.api(s.mcpAuditGet))
	mux.Handle("GET /api/harness/workflow", s.api(s.workflowAdviceGet))
	mux.Handle("POST /api/harness/workflow/rules", s.api(s.workflowRulesPost))
	mux.Handle("POST /api/agents/{id}/permissions/{pid}", s.api(s.permissionDecide))
	mux.Handle("GET /api/embed", s.api(s.embedGet))
	mux.Handle("POST /api/embed/setup", s.api(s.embedSetup))
	mux.Handle("GET /api/voice", s.api(s.voiceGet))
	mux.Handle("POST /api/voice/setup", s.api(s.voiceSetup))
	mux.Handle("POST /api/voice/transcribe", s.api(s.voiceTranscribe))
	mux.Handle("GET /api/suggestions", s.api(s.suggestionsGet))
	s.ledgerRoutes(mux)
	mux.Handle("GET /api/hook-suggestions", s.api(s.hookSuggestionsGet))
	mux.Handle("GET /api/hooks-added", s.api(s.hooksAddedGet))
	mux.Handle("POST /api/hook-suggestions/{id}/accept", s.api(s.hookSuggestAccept))
	mux.Handle("POST /api/hook-suggestions/{id}/dismiss", s.api(s.hookSuggestDismiss))
	mux.Handle("POST /api/hook-suggestions/{id}/remove", s.api(s.hookSuggestRemove))
	mux.Handle("GET /api/job-suggestions", s.api(s.jobSuggestionsGet))
	mux.Handle("POST /api/job-suggestions/run", s.api(s.jobSuggestRunH))
	mux.Handle("POST /api/job-suggestions/{id}/accept", s.api(s.jobSuggestAcceptH))
	mux.Handle("POST /api/job-suggestions/{id}/dismiss", s.api(s.jobSuggestDismissH))
	mux.Handle("POST /api/coach/run", s.api(s.coachRunH))
	mux.Handle("POST /api/evals/{id}/run", s.api(s.evalRunStart))
	mux.Handle("POST /api/evals/suite/run", s.api(s.evalSuiteStart))
	mux.Handle("POST /api/evals/budget", s.api(s.evalBudgetSet))
	mux.Handle("GET /api/evals/facts", s.api(s.evalFactsGet))
	mux.Handle("GET /api/evals/judge", s.api(s.evalJudgeGet))
	mux.Handle("POST /api/evals/judge", s.api(s.evalJudgeSet))
	mux.Handle("GET /api/evals/commands", s.api(s.evalCommandsGet))
	mux.Handle("POST /api/evals/commands/approve", s.api(s.evalCommandSet(true)))
	mux.Handle("POST /api/evals/commands/revoke", s.api(s.evalCommandSet(false)))
	mux.Handle("GET /api/evals/schedule", s.api(s.evalScheduleGet))
	mux.Handle("POST /api/evals/schedule", s.api(s.evalScheduleSet))
	mux.Handle("POST /api/evals/{id}/check", s.api(s.evalCheckMake))
	mux.Handle("POST /api/evals/retire", s.api(s.evalRetirePost(false)))
	mux.Handle("POST /api/evals/restore", s.api(s.evalRetirePost(true)))
	mux.Handle("GET /api/sessions/{id}", s.api(s.sessionDetailGet))
	mux.Handle("POST /api/sessions/{id}/summarize", s.api(s.summarize))
	mux.Handle("GET /api/sessions/{id}/handoff", s.api(s.sessionHandoffGet))
	mux.Handle("POST /api/sessions/{id}/continue", s.api(s.sessionContinue))
	mux.Handle("POST /api/sessions/{id}/eval", s.api(s.evalCreate))
	mux.Handle("GET /api/sessions/{id}/eval", s.api(s.evalGet))
	mux.Handle("POST /api/sessions/analysis", s.api(s.analysisSet))
	mux.Handle("GET /api/sessions/analysis", s.api(s.analysisStatusH))
	mux.Handle("POST /api/scout/auto", s.api(s.autoScoutSet))
	mux.Handle("POST /api/history/{id}/resume", s.api(s.historyResume))
	mux.Handle("POST /api/repos", s.api(s.addRepo))
	mux.Handle("GET /api/scout", s.api(s.scoutList))
	mux.Handle("GET /api/advice", s.api(s.adviceList))
	s.teamRoutes(mux)
	s.registerTeamVoice(mux)
	mux.Handle("GET /api/handoff", s.api(s.repoHandoff))
	mux.Handle("GET /api/agents/{id}/summary", s.api(s.summary))
	mux.Handle("POST /api/agents/{id}/advise", s.api(s.advise))
	mux.Handle("GET /api/agents/{id}/goal", s.api(s.goalGet))
	mux.Handle("GET /api/agents/{id}/requests", s.api(s.requestsGet))
	mux.Handle("GET /api/agents/{id}/instructions", s.api(s.instructionsGet))
	mux.Handle("GET /api/agents/{id}/rename", s.api(s.renameGet))
	mux.Handle("POST /api/agents/{id}/rename/{decision}", s.api(s.renameDecide))
	mux.Handle("POST /api/agents/{id}/goal/undo", s.api(s.goalUndoH))
	mux.Handle("POST /api/agents/{id}/goal/{gid}/{what}", s.api(s.goalDecideH))
	mux.Handle("POST /api/agents/{id}/asks/{aid}/send", s.api(s.askSend))
	mux.Handle("POST /api/agents/{id}/asks/{aid}/unhelpful", s.api(s.askUnhelpful))
	mux.Handle("POST /api/agents/{id}/advice/{aid}/apply", s.api(s.adviceApply))
	mux.Handle("POST /api/agents/{id}/advice/{aid}/dismiss", s.api(s.adviceDismiss))
	mux.Handle("POST /api/agents/{id}/relay", s.api(s.relay))
	mux.Handle("POST /api/agents/{id}/review", s.api(s.review))
	mux.Handle("GET /api/mcp", s.api(s.mcpStatus))
	mux.Handle("POST /api/mcp/in-use", s.api(s.mcpInUse))
	mux.Handle("POST /api/mcp/{agent}/login", s.api(s.mcpLogin))
	mux.Handle("GET /api/mcp/{agent}/login", s.api(s.mcpLoginView))
	mux.Handle("POST /api/mcp/{agent}/login/paste", s.api(s.mcpPaste))
	mux.Handle("POST /api/mcp/{agent}/login/cancel", s.api(s.mcpCancel))
	mux.Handle("GET /api/mcpapp/status", s.api(func(w http.ResponseWriter, r *http.Request) {
		uiJSON(w, http.StatusOK, map[string]bool{"on": uiMCPAppsOn()})
	}))
	mux.Handle("POST /api/mcpapp", s.api(s.mcpAppOpen))
	mux.HandleFunc("GET /mcpapp/{id}", s.mcpAppFrame)
	mux.Handle("GET /api/panel/{name}", s.api(s.panel))
	s.registerSyncRoutes(mux)
	mux.Handle("GET /", uiStaticCache(http.FileServerFS(static), uiBuildID))

	// Compression wraps the conditional layer, which hashes and answers 304 on the plain JSON before it is compressed.
	apiGzip := uiGzipJSON(uiConditionalJSON(mux))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		uiPageHeaders(w.Header(), r.URL.Path)
		w.Header().Set("X-Cully-Build", uiBuildID)
		if s.loopback && !uiLoopbackHost(r.Host) {
			http.Error(w, "forbidden host", http.StatusForbidden)
			return
		}
		if strings.HasPrefix(r.URL.Path, "/api/") && !uiRequestOriginOK(r, s.loopback) {
			uiError(w, http.StatusForbidden, "cross-site request refused")
			return
		}
		if r.URL.Path == "/" && r.URL.Query().Has("token") {
			if !s.limiter.Check(w, r) {
				return
			}
			if s.tokenOK(r.URL.Query().Get("token")) {
				s.limiter.Accept(r)
				s.setSignInCookie(w, r)
			} else {
				s.limiter.Reject(r)
			}
			http.Redirect(w, r, "/", http.StatusFound)
			return
		}
		if r.URL.Path == "/api/login" && r.Method == http.MethodPost {
			s.signIn(w, r)
			return
		}
		if strings.HasPrefix(r.URL.Path, "/api/") {
			if r.Method != http.MethodGet && r.Method != http.MethodHead && r.Method != http.MethodOptions {
				// Drop the kept answers once the change is made (when the reply starts, so a read that follows
				// the reply cannot beat it) and again when the handler returns.
				w = &uiOnReplyWriter{ResponseWriter: w, fn: func() { s.invalidateFor(r) }}
				defer s.invalidateFor(r)
			}
			apiGzip.ServeHTTP(w, r)
			return
		}
		mux.ServeHTTP(w, r)
	})
}

// uiDiagramCacheControl lets the browser keep the fixed, embedded diagram frame; uiStaticCache keeps it.
const uiDiagramCacheControl = "public, max-age=3600"

func uiPageHeaders(h http.Header, path string) {
	diagram := strings.HasPrefix(path, "/diagram/")
	if diagram {
		h.Set("Content-Security-Policy", uiDiagramCSP)
		h.Set("Cache-Control", uiDiagramCacheControl)
		h.Set("X-Frame-Options", "SAMEORIGIN")
	} else {
		h.Set("Content-Security-Policy", uiCSP)
		h.Set("Cache-Control", "no-store")
		h.Set("X-Frame-Options", "DENY")
	}
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("Permissions-Policy", uiPermissionsPolicy)
	h.Set("Cross-Origin-Opener-Policy", "same-origin")
}

// uiPermissionsPolicy turns off every browser feature the page does not use. The
// microphone stays on for this origin because the composer can dictate.
const uiPermissionsPolicy = "accelerometer=(), camera=(), geolocation=(), gyroscope=(), magnetometer=(), payment=(), usb=(), " +
	"microphone=(self), clipboard-write=(self), clipboard-read=(), display-capture=(), publickey-credentials-get=(), serial=(), hid=()"

// uiRequestOriginOK refuses a browser request that another site started. A
// browser always sends Sec-Fetch-Site, and it says cross-site for a request a
// foreign page caused. On a loopback listener the Host header is already pinned,
// so an Origin header must name that same host too (a page on another local port
// is a different origin even though cookies treat it as the same site). Requests
// with neither header, such as curl with the bearer token, pass.
func uiRequestOriginOK(r *http.Request, loopback bool) bool {
	if r.Header.Get("Sec-Fetch-Site") == "cross-site" {
		return false
	}
	o := r.Header.Get("Origin")
	if o == "" || !loopback {
		return true
	}
	u, err := url.Parse(o)
	return err == nil && u.Host != "" && strings.EqualFold(u.Host, r.Host)
}

func uiLoopbackHost(hostport string) bool {
	host := hostport
	if h, _, err := net.SplitHostPort(hostport); err == nil {
		host = h
	}
	host = strings.Trim(host, "[]")
	return host == "localhost" || host == "127.0.0.1" || host == "::1"
}

func (s *uiServer) tokenOK(got string) bool {
	return len(got) > 0 && subtle.ConstantTimeCompare([]byte(got), []byte(s.token)) == 1
}

const uiSessionLife = 30 * 24 * time.Hour

// uiSessionValue signs an expiry with a key derived from the login token, so the
// cookie never holds the token itself and stops working when the token changes.
func uiSessionValue(token string, exp time.Time) string {
	key := sha256.Sum256([]byte("cully-ui-session|" + token))
	ts := strconv.FormatInt(exp.Unix(), 10)
	mac := hmac.New(sha256.New, key[:])
	mac.Write([]byte(ts))
	return "v1." + ts + "." + hex.EncodeToString(mac.Sum(nil))
}

func (s *uiServer) sessionOK(v string) bool {
	parts := strings.Split(v, ".")
	if len(parts) != 3 || parts[0] != "v1" {
		return false
	}
	sec, err := strconv.ParseInt(parts[1], 10, 64)
	if err != nil || !time.Now().Before(time.Unix(sec, 0)) {
		return false
	}
	want := uiSessionValue(s.token, time.Unix(sec, 0))
	return subtle.ConstantTimeCompare([]byte(v), []byte(want)) == 1
}

func (s *uiServer) setSignInCookie(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{
		Name: s.cookie, Value: uiSessionValue(s.token, time.Now().Add(uiSessionLife)), Path: "/", MaxAge: int(uiSessionLife / time.Second),
		HttpOnly: true, SameSite: http.SameSiteStrictMode, Secure: authlimit.HTTPS(r),
	})
}

func (s *uiServer) signIn(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("X-Cully-UI") != "1" || !uiRequestOriginOK(r, true) {
		uiError(w, http.StatusForbidden, "cross-site sign-in refused")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 512)
	var form struct {
		Code string `json:"code"`
	}
	if !uiDecode(w, r, &form) {
		return
	}
	if !s.limiter.Check(w, r) {
		return
	}
	if !s.tokenOK(strings.TrimSpace(form.Code)) {
		s.limiter.Reject(r)
		uiError(w, http.StatusUnauthorized, "incorrect access code")
		return
	}
	s.limiter.Accept(r)
	s.setSignInCookie(w, r)
	w.WriteHeader(http.StatusNoContent)
}

// api wraps a handler with authentication and the mutation header check.
func (s *uiServer) api(h http.HandlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.limiter.Check(w, r) {
			return
		}
		authed, guessed := false, false
		if auth := r.Header.Get("Authorization"); len(auth) > 7 && strings.EqualFold(auth[:7], "Bearer ") {
			guessed, authed = true, s.tokenOK(auth[7:])
		} else if c, err := r.Cookie(s.cookie); err == nil {
			// A stale or forged signed cookie is not a guess at the access code.
			authed = s.sessionOK(c.Value)
		}
		if !authed {
			if guessed {
				s.limiter.Reject(r)
			}
			uiError(w, http.StatusUnauthorized, "sign in to Cully")
			return
		}
		if r.Method != http.MethodGet && r.Header.Get("X-Cully-UI") != "1" {
			uiError(w, http.StatusForbidden, "missing X-Cully-UI header")
			return
		}
		h(w, r)
	})
}

func uiError(w http.ResponseWriter, code int, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": msg})
}

func uiJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func uiDecode(w http.ResponseWriter, r *http.Request, v any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, uiBodyLimit)
	if err := json.NewDecoder(r.Body).Decode(v); err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			uiError(w, http.StatusRequestEntityTooLarge, "request body too large")
		} else {
			uiError(w, http.StatusBadRequest, "invalid JSON body")
		}
		return false
	}
	return true
}

func (s *uiServer) info(w http.ResponseWriter, r *http.Request) {
	accounts := s.m.cfg.Tokens.count()
	mode := "login" // the agents use this machine's own Claude login
	switch {
	case accounts > 0:
		mode = "subscription"
	case os.Getenv("ANTHROPIC_API_KEY") != "" || os.Getenv("ANTHROPIC_AUTH_TOKEN") != "":
		mode = "api-key"
	case os.Getenv("CLAUDE_CODE_OAUTH_TOKEN") != "":
		mode, accounts = "subscription", 1
	}
	codexMode := "login"
	if s.m.cfg.OpenAIKey != "" {
		codexMode = "api-key"
	}
	uiJSON(w, http.StatusOK, map[string]any{
		"repos": repoPaths(s.m.repoList()), "repoInfo": s.m.repoListNow(), "tokens": accounts, "host": uiHostname(), "user": uiUsername(),
		"auth":      map[string]any{"mode": mode, "accounts": accounts, "codexMode": codexMode},
		"maxAgents": s.m.cfg.MaxAgents, "panels": uiPanels, "memoryOverride": uiMemoryOverride(), "setupDone": SetupDone(), "build": uiBuildInfo(),
		"restored": s.m.restoredInfo(), "defaultHarness": s.m.defaultTaskHarness(),
	})
}

// interruptedGet lists the tasks a restart of the server interrupted, for the list on the left.
func (s *uiServer) interruptedGet(w http.ResponseWriter, r *http.Request) {
	uiJSON(w, http.StatusOK, s.m.interruptedList())
}

func (s *uiServer) listAgents(w http.ResponseWriter, r *http.Request) {
	uiJSON(w, http.StatusOK, s.m.list())
}

func (s *uiServer) createAgent(w http.ResponseWriter, r *http.Request) {
	if s.askIfPaused(w, r) {
		return
	}
	var req uiStartRequest
	if !uiDecode(w, r, &req) {
		return
	}
	a, err := s.m.start(req)
	if err != nil {
		uiError(w, http.StatusBadRequest, err.Error())
		return
	}
	uiJSON(w, http.StatusCreated, a.snapshot())
}

func (s *uiServer) agent(w http.ResponseWriter, r *http.Request) (*uiAgent, bool) {
	a, ok := s.m.get(r.PathValue("id"))
	if !ok {
		uiError(w, http.StatusNotFound, "no such agent")
	}
	return a, ok
}

// uiTailDefault is how many events a page gets when it asks for "before" without a count.
const uiTailDefault = 200

// uiAgentTail is a task with one window of its events: the latest ones, or the ones before a given Seq.
type uiAgentTail struct {
	uiAgentView
	EventList []uiEvent `json:"eventList"` // oldest first
	Total     int       `json:"total"`     // events the task keeps
	First     int       `json:"first"`     // Seq of the first event in EventList, 0 when it is empty
	More      bool      `json:"more"`      // older events remain: ask again with before=first
}

// getAgent answers with the task. With ?tail=N (and optionally &before=SEQ) it also carries a window of its
// events, so the page can show the latest N and offer "Show earlier"; without them the answer is as before.
func (s *uiServer) getAgent(w http.ResponseWriter, r *http.Request) {
	a, ok := s.agent(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	if !q.Has("tail") && !q.Has("before") {
		uiJSON(w, http.StatusOK, a.snapshot())
		return
	}
	tail, before := uiTailDefault, 0
	if q.Has("tail") {
		n, err := strconv.Atoi(q.Get("tail"))
		if err != nil || n < 1 {
			uiError(w, http.StatusBadRequest, "tail must be a whole number of 1 or more")
			return
		}
		tail = min(n, uiEventCap)
	}
	if q.Has("before") {
		n, err := strconv.Atoi(q.Get("before"))
		if err != nil || n < 1 {
			uiError(w, http.StatusBadRequest, "before must be an event number of 1 or more")
			return
		}
		before = n
	}
	evs, total, first, more := a.eventPage(tail, before)
	uiJSON(w, http.StatusOK, uiAgentTail{uiAgentView: a.snapshot(), EventList: evs, Total: total, First: first, More: more})
}

func (s *uiServer) message(w http.ResponseWriter, r *http.Request) {
	a, ok := s.agent(w, r)
	if !ok {
		return
	}
	var body struct {
		Text string `json:"text"`
		Mode string `json:"mode"` // steer or followup; empty means steer while the task works
	}
	if !uiDecode(w, r, &body) {
		return
	}
	if ident, q, ok := s.m.askTarget(body.Text); ok { // "@agent question": ask one of your agents, not the task
		ask, err := s.m.askAgent(a, ident, q)
		if err != nil {
			uiError(w, http.StatusBadRequest, err.Error())
			return
		}
		uiJSON(w, http.StatusOK, map[string]any{"status": "asked", "ask": ask})
		return
	}
	res, err := a.submit(body.Text, body.Mode)
	if err != nil {
		code := http.StatusConflict // the task cannot take it now
		if errors.Is(err, errBadMessage) {
			code = http.StatusBadRequest
		}
		uiError(w, code, err.Error())
		return
	}
	if res.Status == "sent" {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	uiJSON(w, http.StatusOK, res)
}

func (s *uiServer) stop(w http.ResponseWriter, r *http.Request) {
	if a, ok := s.agent(w, r); ok {
		a.stop()
		w.WriteHeader(http.StatusNoContent)
	}
}

func (s *uiServer) events(w http.ResponseWriter, r *http.Request) {
	a, ok := s.agent(w, r)
	if !ok {
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		uiError(w, http.StatusInternalServerError, "streaming unsupported")
		return
	}
	since, _ := strconv.Atoi(r.URL.Query().Get("since"))
	if id, err := strconv.Atoi(r.Header.Get("Last-Event-ID")); err == nil && id > since {
		since = id
	}
	if t, err := strconv.Atoi(r.URL.Query().Get("tail")); err == nil && t > 0 && since == 0 {
		// Start from the latest t events: the stream then sends only those, then follows new ones.
		if evs, _, first, _ := a.eventPage(t, 0); len(evs) > 0 {
			since = first - 1
		}
	}
	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	for {
		evs, wake := a.eventsSince(since)
		for _, e := range evs {
			data, _ := json.Marshal(e)
			fmt.Fprintf(w, "id: %d\ndata: %s\n\n", e.Seq, data)
			since = e.Seq
		}
		flusher.Flush()
		select {
		case <-wake:
		case <-r.Context().Done():
			return
		case <-time.After(20 * time.Second):
			fmt.Fprint(w, ": keepalive\n\n")
		}
	}
}

func (s *uiServer) handoff(w http.ResponseWriter, r *http.Request) {
	a, ok := s.agent(w, r)
	if !ok {
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	_, _ = io.WriteString(w, uiStripANSI(uiContextPack(a.worktree)))
}

// panel renders an existing Cully command into text for the dashboard. The
// advisor, scout and handoff views are structured and have their own endpoints.
func (s *uiServer) panel(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	known := false
	for _, p := range uiPanels {
		known = known || p == name
	}
	if !known {
		uiError(w, http.StatusNotFound, "unknown panel")
		return
	}
	repo, err := s.m.resolveRepo(r.URL.Query().Get("repo"))
	if err != nil {
		uiError(w, http.StatusBadRequest, err.Error())
		return
	}
	var buf bytes.Buffer
	run := func() error {
		switch name {
		case "status":
			RunStatus(&buf, repo)
		case "timeline":
			return RunTimeline(&buf, []string{"--cwd", repo})
		case "replay":
			return RunReplay(&buf, []string{"--cwd", repo, "--instant"})
		case "handoff":
			buf.WriteString(uiContextPack(repo))
		case "suggestions":
			return RunSuggestions(&buf, nil)
		case "impact":
			return RunImpact(&buf, nil)
		case "jobs":
			return RunJobs(&buf, nil)
		case "rescue":
			return RunRescue(&buf, []string{"--cwd", repo, "--no-ai"})
		}
		return nil
	}
	done := make(chan error, 1)
	go func() { done <- run() }()
	var text string
	select {
	case err := <-done:
		text = buf.String()
		if err != nil {
			text += "\nerror: " + err.Error()
		}
	case <-time.After(uiPanelBudget):
		text = "timed out after " + uiPanelBudget.String()
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	_, _ = io.WriteString(w, uiStripANSI(text))
}

func (s *uiServer) diff(w http.ResponseWriter, r *http.Request) {
	a, ok := s.agent(w, r)
	if !ok {
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	_, _ = io.WriteString(w, a.diff())
}

func (s *uiServer) board(w http.ResponseWriter, r *http.Request) {
	uiJSON(w, http.StatusOK, s.m.board())
}

func (s *uiServer) mcpStatus(w http.ResponseWriter, r *http.Request) {
	uiJSON(w, http.StatusOK, s.m.mcp.statusFor(r.Context(), s.m.mcp.isInUse))
}

func (s *uiServer) mcpAgent(w http.ResponseWriter, r *http.Request) (string, bool) {
	agent := r.PathValue("agent")
	if !uiKnownAgent(agent) {
		uiError(w, http.StatusNotFound, "unknown agent")
		return "", false
	}
	return agent, true
}

func (s *uiServer) mcpLogin(w http.ResponseWriter, r *http.Request) {
	agent, ok := s.mcpAgent(w, r)
	if !ok {
		return
	}
	v, err := s.m.mcp.startLogin(agent)
	if err != nil {
		uiError(w, http.StatusBadRequest, err.Error())
		return
	}
	uiJSON(w, http.StatusOK, v)
}

func (s *uiServer) mcpLoginView(w http.ResponseWriter, r *http.Request) {
	if agent, ok := s.mcpAgent(w, r); ok {
		v, _ := s.m.mcp.loginView(agent)
		uiJSON(w, http.StatusOK, v)
	}
}

func (s *uiServer) mcpPaste(w http.ResponseWriter, r *http.Request) {
	agent, ok := s.mcpAgent(w, r)
	if !ok {
		return
	}
	var body struct {
		URL string `json:"url"`
	}
	if !uiDecode(w, r, &body) {
		return
	}
	if err := s.m.mcp.paste(agent, body.URL); err != nil {
		uiError(w, http.StatusBadRequest, err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *uiServer) mcpCancel(w http.ResponseWriter, r *http.Request) {
	if agent, ok := s.mcpAgent(w, r); ok {
		s.m.mcp.cancel(agent)
		w.WriteHeader(http.StatusNoContent)
	}
}

func (s *uiServer) relay(w http.ResponseWriter, r *http.Request) {
	from, ok := s.agent(w, r)
	if !ok {
		return
	}
	var body struct {
		To   string `json:"to"`
		What string `json:"what"`
		Note string `json:"note"`
	}
	if !uiDecode(w, r, &body) {
		return
	}
	if err := s.m.relay(from.id, body.To, body.What, body.Note); err != nil {
		uiError(w, http.StatusBadRequest, err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *uiServer) review(w http.ResponseWriter, r *http.Request) {
	a, ok := s.agent(w, r)
	if !ok {
		return
	}
	rev, err := s.m.review(a.id)
	if err != nil {
		uiError(w, http.StatusBadRequest, err.Error())
		return
	}
	uiJSON(w, http.StatusCreated, rev.snapshot())
}

func (s *uiServer) mcpInUse(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Agent string `json:"agent"`
	}
	if !uiDecode(w, r, &body) {
		return
	}
	if err := s.m.mcp.markInUse(body.Agent); err != nil {
		uiError(w, http.StatusBadRequest, err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// uiMemoryOverride lets a user pin how Cully keeps memory: "local" for files
// on this machine, "mcp" for the Cully MCP. Anything else means detect.
func uiMemoryOverride() string {
	switch v := strings.ToLower(strings.TrimSpace(os.Getenv("CULLY_MEMORY"))); v {
	case "local", "mcp":
		return v
	}
	return ""
}

func (s *uiServer) scoutList(w http.ResponseWriter, r *http.Request) {
	list := s.m.scouts()
	if list == nil {
		list = []uiScoutView{}
	}
	uiJSON(w, http.StatusOK, list)
}

func (s *uiServer) adviceList(w http.ResponseWriter, r *http.Request) {
	list := s.m.adviceAll()
	if list == nil {
		list = []uiAdviceFor{}
	}
	uiJSON(w, http.StatusOK, list)
}

func (s *uiServer) summary(w http.ResponseWriter, r *http.Request) {
	if a, ok := s.agent(w, r); ok {
		uiJSON(w, http.StatusOK, a.summary())
	}
}

func (s *uiServer) repoHandoff(w http.ResponseWriter, r *http.Request) {
	repo, err := s.m.resolveRepo(r.URL.Query().Get("repo"))
	if err != nil {
		uiError(w, http.StatusBadRequest, err.Error())
		return
	}
	uiJSON(w, http.StatusOK, uiRepoSummary(repo))
}

func (s *uiServer) advise(w http.ResponseWriter, r *http.Request) {
	a, ok := s.agent(w, r)
	if !ok {
		return
	}
	if err := s.m.advise(a.id); err != nil {
		uiError(w, http.StatusBadRequest, err.Error())
		return
	}
	w.WriteHeader(http.StatusAccepted)
}

func (s *uiServer) adviceApply(w http.ResponseWriter, r *http.Request) {
	if err := s.m.applyAdvice(r.PathValue("id"), r.PathValue("aid")); err != nil {
		uiError(w, http.StatusBadRequest, err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *uiServer) adviceDismiss(w http.ResponseWriter, r *http.Request) {
	if err := s.m.dismissAdvice(r.PathValue("id"), r.PathValue("aid")); err != nil {
		uiError(w, http.StatusBadRequest, err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func repoPaths(list []uiRepoInfo) []string {
	out := make([]string, 0, len(list))
	for _, r := range list {
		out = append(out, r.Path)
	}
	return out
}

func (s *uiServer) sessionList(w http.ResponseWriter, r *http.Request) {
	// Every harness on the machine, each marked with which one it is. Only a task
	// started from this page is tied to the harness the page was opened through.
	all := s.m.sessions()
	if all == nil {
		all = []uiSession{}
	}
	for i := range all {
		all[i].Snapshot = s.m.snapshotFor(all[i].Agent, all[i].Cwd)
	}
	uiJSON(w, http.StatusOK, all)
}

func (s *uiServer) addRepo(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Path string `json:"path"`
		Init bool   `json:"init"` // make the folder a git repository first
	}
	if !uiDecode(w, r, &body) {
		return
	}
	info, err := s.m.addRepoInit(body.Path, body.Init)
	if err != nil {
		uiError(w, http.StatusBadRequest, err.Error())
		return
	}
	uiJSON(w, http.StatusCreated, info)
}

func (s *uiServer) setup(w http.ResponseWriter, r *http.Request) {
	uiJSON(w, http.StatusOK, uiSetupFor(s.m.mcp.isInUse))
}

func (s *uiServer) impact(w http.ResponseWriter, r *http.Request) {
	days, _ := strconv.Atoi(r.URL.Query().Get("days"))
	uiJSON(w, http.StatusOK, uiImpactIn(days, uiRequestZone(r, time.Local)))
}

func (s *uiServer) activity(w http.ResponseWriter, r *http.Request) {
	repo, err := s.m.resolveRepo(r.URL.Query().Get("repo"))
	if err != nil {
		uiError(w, http.StatusBadRequest, err.Error())
		return
	}
	uiJSON(w, http.StatusOK, s.m.activity(repo))
}

func (s *uiServer) enableAgent(w http.ResponseWriter, r *http.Request) {
	agent := r.PathValue("agent")
	if !uiKnownAgent(agent) {
		uiError(w, http.StatusNotFound, "unknown agent")
		return
	}
	msg, err := uiEnableAgent(agent)
	if err != nil {
		uiError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.m.mcp.forget(agent)
	uiJSON(w, http.StatusOK, map[string]string{"message": msg})
}

func (s *uiServer) startAdvisor(w http.ResponseWriter, r *http.Request) {
	if err := uiStartAdvisor(); err != nil {
		uiError(w, http.StatusBadRequest, "The advisor could not start: "+err.Error())
		return
	}
	uiJSON(w, http.StatusOK, map[string]string{"message": "The advisor is running."})
}

func (s *uiServer) connectMCP(w http.ResponseWriter, r *http.Request) {
	agent, ok := s.mcpAgent(w, r)
	if !ok {
		return
	}
	var body struct {
		URL string `json:"url"`
	}
	if !uiDecode(w, r, &body) {
		return
	}
	endpoint := strings.TrimSpace(body.URL)
	if err := validateMCPURL(endpoint); err != nil {
		uiError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := uiAddMCP(agent, endpoint); err != nil {
		uiError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.m.mcp.forget(agent)
	w.WriteHeader(http.StatusNoContent)
}

func (s *uiServer) jobList(w http.ResponseWriter, r *http.Request) {
	uiJSON(w, http.StatusOK, uiJobs())
}

func (s *uiServer) runJob(w http.ResponseWriter, r *http.Request) {
	if s.askIfPaused(w, r) {
		return
	}
	name := r.PathValue("name")
	known := false
	for _, j := range uiJobs() {
		known = known || j.Name == name
	}
	if !known {
		uiError(w, http.StatusNotFound, "no such job")
		return
	}
	if err := uiStartJob(name); err != nil {
		uiError(w, http.StatusBadRequest, err.Error())
		return
	}
	w.WriteHeader(http.StatusAccepted)
}

func (s *uiServer) scoutRun(w http.ResponseWriter, r *http.Request) {
	if s.askIfPaused(w, r) {
		return
	}
	var body struct {
		Query string `json:"query"`
	}
	if !uiDecode(w, r, &body) {
		return
	}
	v, err := s.m.startScout(body.Query)
	if err != nil {
		uiError(w, http.StatusBadRequest, err.Error())
		return
	}
	uiJSON(w, http.StatusAccepted, v)
}

func (s *uiServer) scoutRunList(w http.ResponseWriter, r *http.Request) {
	uiJSON(w, http.StatusOK, s.m.scoutRuns())
}

// repoListNow is repoList with each repository's current branch.
func (m *uiManager) repoListNow() []uiRepoInfo {
	list := m.repoList()
	for i := range list {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		if out, err := exec.CommandContext(ctx, "git", "-C", list[i].Path, "branch", "--show-current").Output(); err == nil {
			list[i].Branch = strings.TrimSpace(string(out))
		}
		cancel()
	}
	return list
}

func uiUsername() string {
	if u, err := user.Current(); err == nil {
		return u.Username
	}
	// A container running as a bare UID has no passwd entry.
	for _, key := range []string{"USER", "LOGNAME"} {
		if name := os.Getenv(key); name != "" {
			return name
		}
	}
	return ""
}

func (s *uiServer) browse(w http.ResponseWriter, r *http.Request) {
	path := r.URL.Query().Get("path")
	if path == "" {
		path = uiHomeMarker
	}
	v, err := uiBrowse(path, r.URL.Query().Get("hidden") == "1")
	if err != nil {
		uiError(w, http.StatusBadRequest, err.Error())
		return
	}
	uiJSON(w, http.StatusOK, v)
}

func (s *uiServer) queueList(w http.ResponseWriter, r *http.Request) {
	uiJSON(w, http.StatusOK, s.m.queueList())
}

func (s *uiServer) queueAdd(w http.ResponseWriter, r *http.Request) {
	var req uiStartRequest
	if !uiDecode(w, r, &req) {
		return
	}
	q, err := s.m.enqueue(req)
	if err != nil {
		uiError(w, http.StatusBadRequest, err.Error())
		return
	}
	uiJSON(w, http.StatusCreated, q)
}

func (s *uiServer) queueRemove(w http.ResponseWriter, r *http.Request) {
	if err := s.m.dequeue(r.PathValue("id")); err != nil {
		uiError(w, http.StatusNotFound, err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *uiServer) queueStart(w http.ResponseWriter, r *http.Request) {
	if s.askIfPaused(w, r) {
		return
	}
	a, err := s.m.startQueued(r.PathValue("id"))
	if err != nil {
		uiError(w, http.StatusConflict, err.Error())
		return
	}
	uiJSON(w, http.StatusCreated, a.snapshot())
}

func (s *uiServer) fanout(w http.ResponseWriter, r *http.Request) {
	if s.askIfPaused(w, r) {
		return
	}
	var body struct {
		uiStartRequest
		Count int `json:"count"`
	}
	if !uiDecode(w, r, &body) {
		return
	}
	res, err := s.m.fanout(body.uiStartRequest, body.Count)
	if err != nil {
		uiError(w, http.StatusBadRequest, err.Error())
		return
	}
	uiJSON(w, http.StatusCreated, res)
}

func (s *uiServer) historyList(w http.ResponseWriter, r *http.Request) {
	agent := r.URL.Query().Get("agent")
	if agent == "" {
		agent = "all" // every harness on the machine
	}
	if agent != "all" && !uiKnownAgent(agent) {
		uiError(w, http.StatusBadRequest, "unknown agent")
		return
	}
	days := 7
	if q := r.URL.Query().Get("days"); q != "" {
		n, err := strconv.Atoi(q)
		if err != nil || n < 0 || n > uiHistoryAllMax {
			uiError(w, http.StatusBadRequest, "days must be a number from 0 to 3650")
			return
		}
		days = n
	}
	uiJSON(w, http.StatusOK, s.m.history(agent, days))
}

func (s *uiServer) historyResume(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Prompt string `json:"prompt"`
		Fork   bool   `json:"fork"`
	}
	if !uiDecode(w, r, &body) {
		return
	}
	if len([]rune(body.Prompt)) > uiMaxPromptRunes {
		uiError(w, http.StatusBadRequest, "prompt is too long")
		return
	}
	a, err := s.m.resumeSession(r.PathValue("id"), body.Prompt, body.Fork)
	if err != nil {
		uiError(w, http.StatusBadRequest, err.Error())
		return
	}
	uiJSON(w, http.StatusCreated, a.snapshot())
}

func (s *uiServer) adminToolsGet(w http.ResponseWriter, r *http.Request) {
	uiJSON(w, http.StatusOK, s.m.toolsView())
}

func (s *uiServer) adminToolsPut(w http.ResponseWriter, r *http.Request) {
	var in uiPolicyInput
	if !uiDecode(w, r, &in) {
		return
	}
	before := s.m.policySnap()
	if err := s.m.setToolPolicy(in); err != nil {
		uiError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.m.ledgerPolicy(before, "user")
	uiJSON(w, http.StatusOK, s.m.toolsView())
}

// uiLibraryTTL and uiSetupTTL are how old a kept library or setup answer may get before a request starts a
// background rebuild (it is still served at once).
const (
	uiLibraryTTL = 5 * time.Second
	uiSetupTTL   = 5 * time.Second
)

// libraryBuild indexes sessions that are new or changed, then encodes the whole library. It runs in the
// background, never in a request.
func (m *uiManager) libraryBuild() ([]byte, error) {
	m.indexSessions(200)
	return uiEncodeJSON(m.sessionLibrary())
}

func (s *uiServer) libraryGet(w http.ResponseWriter, r *http.Request) {
	uiServeSWR(w, r, &s.m.libCache, s.m.libraryBuild)
}

// invalidateFor drops the kept answers a change you made would outdate, so the page's next read sees it.
func (s *uiServer) invalidateFor(r *http.Request) {
	if r.Method == http.MethodGet || r.Method == http.MethodHead || r.Method == http.MethodOptions {
		return
	}
	p := r.URL.Path
	for _, pre := range []string{"/api/sessions", "/api/scout", "/api/history", "/api/evals", "/api/repos", "/api/rules", "/api/identities"} {
		if strings.HasPrefix(p, pre) {
			s.m.libCache.Invalidate()
			break
		}
	}
	for _, pre := range []string{"/api/setup", "/api/mcp", "/api/harness", "/api/rules", "/api/sessions", "/api/repos"} {
		if strings.HasPrefix(p, pre) {
			s.m.setupCache.Invalidate()
			break
		}
	}
}

func (s *uiServer) analysisSet(w http.ResponseWriter, r *http.Request) {
	var body struct {
		On          *bool `json:"on,omitempty"`
		DailyTokens *int  `json:"dailyTokens,omitempty"` // the day's cap on estimated analysis tokens; 0 means the default
		CatchUp     *bool `json:"catchUp,omitempty"`     // finish the first pass without the hourly limit or token budgets
	}
	if !uiDecode(w, r, &body) {
		return
	}
	before := s.m.sessionLibrary()
	wasOn, wasCatch := before.Analysis.On, s.m.catchingUp()
	if body.DailyTokens != nil {
		s.m.setAnalysisBudget(*body.DailyTokens)
	}
	if body.On != nil {
		s.m.setAnalysis(*body.On)
	}
	if body.CatchUp != nil {
		s.m.setCatchUp(*body.CatchUp)
	}
	lib := s.m.sessionLibrary()
	if body.DailyTokens == nil {
		lib.Notice = uiAnalysisNotice(body.On, body.CatchUp, wasOn, wasCatch, lib.Totals.Analyzed, lib.Totals.Pending, lib.Totals.Analyzed+lib.Totals.Pending)
	}
	uiJSON(w, http.StatusOK, lib)
}

func (s *uiServer) evalList(w http.ResponseWriter, r *http.Request) {
	uiJSON(w, http.StatusOK, s.m.listEvals())
}

func (s *uiServer) evalCreate(w http.ResponseWriter, r *http.Request) {
	c, err := s.m.createEval(r.PathValue("id"))
	if err != nil {
		uiError(w, http.StatusBadRequest, err.Error())
		return
	}
	uiJSON(w, http.StatusCreated, c)
}

func (s *uiServer) evalGet(w http.ResponseWriter, r *http.Request) {
	c, ok := s.m.evalCase(r.PathValue("id"))
	if !ok {
		uiError(w, http.StatusNotFound, "no eval for this session")
		return
	}
	uiJSON(w, http.StatusOK, c)
}

func (s *uiServer) summarize(w http.ResponseWriter, r *http.Request) {
	e, err := s.m.summarizeOneWith(r.PathValue("id"), r.URL.Query().Get("force") == "1")
	if err != nil {
		uiError(w, http.StatusBadRequest, err.Error())
		return
	}
	uiJSON(w, http.StatusOK, e)
}

func (s *uiServer) evalRunsGet(w http.ResponseWriter, r *http.Request) {
	uiJSON(w, http.StatusOK, s.m.evalRunList())
}

func (s *uiServer) evalRunStart(w http.ResponseWriter, r *http.Request) {
	k, _ := strconv.Atoi(r.URL.Query().Get("k"))
	run, err := s.m.evalRunRepeated(r.PathValue("id"), k)
	if err != nil {
		uiError(w, http.StatusBadRequest, err.Error())
		return
	}
	uiJSON(w, http.StatusCreated, run)
}

func (s *uiServer) coachGetH(w http.ResponseWriter, r *http.Request) {
	uiJSON(w, http.StatusOK, s.m.coachGet())
}

func (s *uiServer) coachRunH(w http.ResponseWriter, r *http.Request) {
	c, err := s.m.coachRun()
	if err != nil {
		uiError(w, http.StatusBadRequest, err.Error())
		return
	}
	uiJSON(w, http.StatusOK, c)
}

func (s *uiServer) researchGet(w http.ResponseWriter, r *http.Request) {
	kind := r.URL.Query().Get("kind")
	if kind != "" && kind != "scout" && kind != "recall" && kind != "advice" && kind != "digest" {
		uiError(w, http.StatusBadRequest, "kind must be scout, recall, advice or digest")
		return
	}
	uiJSON(w, http.StatusOK, s.m.researchList(kind, 200))
}

func (s *uiServer) autoScoutSet(w http.ResponseWriter, r *http.Request) {
	var body struct {
		On bool `json:"on"`
	}
	if !uiDecode(w, r, &body) {
		return
	}
	s.m.setAutoScout(body.On)
	uiJSON(w, http.StatusOK, s.m.sessionLibrary().Analysis)
}

func (s *uiServer) identityListH(w http.ResponseWriter, r *http.Request) {
	uiJSON(w, http.StatusOK, uiIdentitiesByLifecycle(s.m.identityList(), r.URL.Query().Get("archived") == "1"))
}

func (s *uiServer) identityCreateH(w http.ResponseWriter, r *http.Request) {
	var in uiIdentityInput
	if !uiDecode(w, r, &in) {
		return
	}
	id, err := s.m.identityCreate(in)
	if err != nil {
		uiError(w, http.StatusBadRequest, err.Error())
		return
	}
	uiJSON(w, http.StatusCreated, id)
}

func (s *uiServer) identityUpdateH(w http.ResponseWriter, r *http.Request) {
	var in uiIdentityInput
	if !uiDecode(w, r, &in) {
		return
	}
	id, err := s.m.identityUpdate(r.PathValue("id"), in)
	if err != nil {
		uiError(w, http.StatusBadRequest, err.Error())
		return
	}
	uiJSON(w, http.StatusOK, id)
}

func (s *uiServer) identityDeleteH(w http.ResponseWriter, r *http.Request) {
	if err := s.m.identityDelete(r.PathValue("id")); err != nil {
		uiError(w, http.StatusNotFound, err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *uiServer) identityRunH(w http.ResponseWriter, r *http.Request) {
	run, err := s.m.identityRun(r.PathValue("id"))
	if err != nil {
		uiError(w, http.StatusBadRequest, err.Error())
		return
	}
	uiJSON(w, http.StatusCreated, run)
}

func (s *uiServer) agentSuggestListH(w http.ResponseWriter, r *http.Request) {
	s.m.proposalsCurate()
	out := []uiAgentSuggestionView{}
	byName := map[string]uiIdentity{}
	for _, a := range s.m.identityAll() {
		byName[strings.ToLower(strings.TrimSpace(a.Name))] = a
	}
	for _, x := range s.m.agentSuggestionsList() {
		// A proposal still waiting under the name of an agent that exists would fail on accept, so it is shown as
		// an update of that agent. This catches ones made before the name was checked.
		if a, ok := byName[strings.ToLower(strings.TrimSpace(x.Name))]; ok && x.State == "new" && x.Replaces == "" {
			x.Replaces, x.Name = a.ID, a.Name
		}
		out = append(out, uiAgentSuggestionView{x, s.m.agentPreview(x)})
	}
	uiJSON(w, http.StatusOK, out)
}

func (s *uiServer) agentSuggestRunH(w http.ResponseWriter, r *http.Request) {
	n, err := s.m.agentSuggestRun()
	if err != nil {
		uiError(w, http.StatusBadRequest, err.Error())
		return
	}
	uiJSON(w, http.StatusOK, map[string]int{"added": n})
}

func (s *uiServer) agentSuggestSetH(w http.ResponseWriter, r *http.Request) {
	state := r.PathValue("state")
	if state != "accepted" && state != "dismissed" {
		uiError(w, http.StatusBadRequest, "state must be accepted or dismissed")
		return
	}
	if err := s.m.agentSuggestionSet(r.PathValue("id"), state); err != nil {
		uiError(w, http.StatusNotFound, err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *uiServer) usageGet(w http.ResponseWriter, r *http.Request) {
	days := 14
	if q := r.URL.Query().Get("days"); q != "" {
		n, err := strconv.Atoi(q)
		if err != nil || n < 1 || n > 365 {
			uiError(w, http.StatusBadRequest, "days must be a number from 1 to 365")
			return
		}
		days = n
	}
	uiJSON(w, http.StatusOK, s.m.usageSummaryIn(days, uiRequestZone(r, time.UTC)))
}

func (s *uiServer) identityApproveH(w http.ResponseWriter, r *http.Request) {
	id, err := s.m.identityApprove(r.PathValue("id"))
	if err != nil {
		uiError(w, http.StatusBadRequest, err.Error())
		return
	}
	uiJSON(w, http.StatusOK, id)
}

func (s *uiServer) runningGet(w http.ResponseWriter, r *http.Request) {
	uiJSON(w, http.StatusOK, s.m.running())
}

func (s *uiServer) sessionDetailGet(w http.ResponseWriter, r *http.Request) {
	offset := 0
	if q := r.URL.Query().Get("offset"); q != "" {
		n, err := strconv.Atoi(q)
		if err != nil || n < 0 {
			uiError(w, http.StatusBadRequest, "offset must be a nonnegative integer")
			return
		}
		offset = n
	}
	detail, err := s.m.sessionDetail(r.PathValue("id"), offset)
	if err != nil {
		uiError(w, http.StatusNotFound, err.Error())
		return
	}
	uiJSON(w, http.StatusOK, detail)
}

func (s *uiServer) sessionHandoffGet(w http.ResponseWriter, r *http.Request) {
	e, err := s.m.sessionEntry(r.PathValue("id"))
	if err != nil {
		uiError(w, http.StatusNotFound, err.Error())
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	_, _ = io.WriteString(w, s.m.cfg.Tokens.redact(uiSessionHandoff(e)))
}

func (s *uiServer) sessionContinue(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Prompt string `json:"prompt"`
	}
	if r.ContentLength > 0 && !uiDecode(w, r, &body) {
		return
	}
	a, err := s.m.continueFromSession(r.PathValue("id"), body.Prompt)
	if err != nil {
		uiError(w, http.StatusBadRequest, err.Error())
		return
	}
	uiJSON(w, http.StatusCreated, a.snapshot())
}

func (s *uiServer) limitsGet(w http.ResponseWriter, r *http.Request) {
	uiJSON(w, http.StatusOK, s.m.limitsAll())
}

func (s *uiServer) harnessGet(w http.ResponseWriter, r *http.Request) {
	agent := r.URL.Query().Get("agent")
	if agent == "" {
		agent = "claude"
		for _, a := range []string{"claude", "codex", "cursor"} {
			if s.m.mcp.isInUse(a) {
				agent = a
				break
			}
		}
	}
	if !uiKnownAgent(agent) {
		uiError(w, http.StatusBadRequest, "unknown harness")
		return
	}
	uiJSON(w, http.StatusOK, s.m.harnessInfo(agent))
}

func (s *uiServer) rulesGet(w http.ResponseWriter, r *http.Request) {
	uiJSON(w, http.StatusOK, s.m.rulesView())
}

func (s *uiServer) rulesProposeH(w http.ResponseWriter, r *http.Request) {
	added, err := s.m.rulesPropose()
	if err != nil {
		uiError(w, http.StatusBadRequest, err.Error())
		return
	}
	uiJSON(w, http.StatusOK, map[string]bool{"added": added})
}

func (s *uiServer) rulesApproveH(w http.ResponseWriter, r *http.Request) {
	t, err := s.m.rulesApprove(r.PathValue("id"))
	if err != nil {
		uiError(w, http.StatusBadRequest, err.Error())
		return
	}
	uiJSON(w, http.StatusOK, t)
}

func (s *uiServer) rulesDismissH(w http.ResponseWriter, r *http.Request) {
	if err := s.m.rulesDismiss(r.PathValue("id")); err != nil {
		uiError(w, http.StatusBadRequest, err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *uiServer) harnessServerGet(w http.ResponseWriter, r *http.Request) {
	d, err := s.m.serverDetail(r.URL.Query().Get("agent"), r.URL.Query().Get("name"))
	if err != nil {
		uiError(w, http.StatusNotFound, err.Error())
		return
	}
	uiJSON(w, http.StatusOK, d)
}

func (s *uiServer) harnessServerLoad(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Agent string `json:"agent"`
		Name  string `json:"name"`
	}
	if !uiDecode(w, r, &body) {
		return
	}
	d, err := s.m.loadServerDetails(body.Agent, body.Name)
	if err != nil {
		uiError(w, http.StatusBadRequest, err.Error())
		return
	}
	uiJSON(w, http.StatusOK, d)
}

func (s *uiServer) agentEvalsGet(w http.ResponseWriter, r *http.Request) {
	e, err := s.m.agentEvalsView(r.PathValue("id"))
	if err != nil {
		uiError(w, http.StatusNotFound, err.Error())
		return
	}
	uiJSON(w, http.StatusOK, e)
}

func (s *uiServer) agentEvalsSuggest(w http.ResponseWriter, r *http.Request) {
	n, err := s.m.agentEvalSuggest(r.PathValue("id"))
	if err != nil {
		uiError(w, http.StatusBadRequest, err.Error())
		return
	}
	uiJSON(w, http.StatusOK, map[string]int{"added": n})
}

func (s *uiServer) agentEvalsRun(w http.ResponseWriter, r *http.Request) {
	k, _ := strconv.Atoi(r.URL.Query().Get("k"))
	id, err := s.m.agentEvalRun(r.PathValue("id"), k)
	if err != nil {
		uiError(w, http.StatusBadRequest, err.Error())
		return
	}
	uiJSON(w, http.StatusCreated, map[string]string{"run": id})
}

func (s *uiServer) agentEvalsApprove(w http.ResponseWriter, r *http.Request) {
	if err := s.m.agentEvalSetCase(r.PathValue("id"), r.PathValue("cid"), true, false); err != nil {
		uiError(w, http.StatusBadRequest, err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *uiServer) agentEvalsRemove(w http.ResponseWriter, r *http.Request) {
	if err := s.m.agentEvalSetCase(r.PathValue("id"), r.PathValue("cid"), false, true); err != nil {
		uiError(w, http.StatusBadRequest, err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *uiServer) harnessProbe(w http.ResponseWriter, r *http.Request) {
	n, err := s.m.probeHarness()
	if err != nil {
		uiError(w, http.StatusBadRequest, err.Error())
		return
	}
	uiJSON(w, http.StatusOK, map[string]int{"servers": n})
}

func (s *uiServer) goalGet(w http.ResponseWriter, r *http.Request) {
	if a, ok := s.agent(w, r); ok {
		uiJSON(w, http.StatusOK, a.goalSnapshot())
	}
}

func (s *uiServer) goalUndoH(w http.ResponseWriter, r *http.Request) {
	a, ok := s.agent(w, r)
	if !ok {
		return
	}
	if err := a.goalUndo(); err != nil {
		uiError(w, http.StatusBadRequest, err.Error())
		return
	}
	uiJSON(w, http.StatusOK, a.goalSnapshot())
}

func (s *uiServer) goalDecideH(w http.ResponseWriter, r *http.Request) {
	a, ok := s.agent(w, r)
	if !ok {
		return
	}
	if err := a.goalDecide(r.PathValue("gid"), r.PathValue("what")); err != nil {
		uiError(w, http.StatusBadRequest, err.Error())
		return
	}
	uiJSON(w, http.StatusOK, a.goalSnapshot())
}

func (s *uiServer) askSend(w http.ResponseWriter, r *http.Request) {
	a, ok := s.agent(w, r)
	if !ok {
		return
	}
	if err := s.m.sendAsk(a, r.PathValue("aid")); err != nil {
		uiError(w, http.StatusBadRequest, err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *uiServer) askUnhelpful(w http.ResponseWriter, r *http.Request) {
	a, ok := s.agent(w, r)
	if !ok {
		return
	}
	if err := s.m.rateAsk(a, r.PathValue("aid")); err != nil {
		uiError(w, http.StatusBadRequest, err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *uiServer) requestsGet(w http.ResponseWriter, r *http.Request) {
	a, ok := s.agent(w, r)
	if !ok {
		return
	}
	list := a.requests()
	s.m.summariseRequests(a, &list)
	uiJSON(w, http.StatusOK, list)
}

// instructionsGet is what the research would change in the task's project instruction file (AGENTS.md or
// CLAUDE.md). It reads the project's own files and a few build files; it changes nothing.
func (s *uiServer) instructionsGet(w http.ResponseWriter, r *http.Request) {
	a, ok := s.agent(w, r)
	if !ok {
		return
	}
	items := agentsMDAdvice(a.repo)
	for _, it := range s.m.failureRoadmap() { // what keeps failing in this project's earlier sessions
		if it.Folder == a.repo {
			items = append(items, it)
		}
	}
	uiJSON(w, http.StatusOK, map[string]any{"folder": filepath.Base(a.repo), "items": items})
}

func (s *uiServer) renameGet(w http.ResponseWriter, r *http.Request) {
	a, ok := s.agent(w, r)
	if !ok {
		return
	}
	uiJSON(w, http.StatusOK, map[string]any{"suggest": s.m.titleSuggestion(a)})
}

func (s *uiServer) renameDecide(w http.ResponseWriter, r *http.Request) {
	a, ok := s.agent(w, r)
	if !ok {
		return
	}
	d := r.PathValue("decision")
	if d != "accept" && d != "dismiss" {
		uiError(w, http.StatusBadRequest, "decision must be accept or dismiss")
		return
	}
	if err := s.m.decideTitle(a, d == "accept"); err != nil {
		uiError(w, http.StatusBadRequest, err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
