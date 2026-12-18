package cully

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

type uiServerAddress struct {
	Scheme string `json:"scheme"`
	Addr   string `json:"addr"`
}

func (a uiServerAddress) link() string {
	host, port, _ := net.SplitHostPort(a.Addr)
	if host == "" || net.ParseIP(host).IsUnspecified() {
		host, _ = os.Hostname()
		if host == "" {
			host = "localhost"
		}
	}
	u := url.URL{Scheme: a.Scheme, Host: net.JoinHostPort(host, port), Path: "/"}
	return u.String()
}

// Record the bound address so foreground servers and ephemeral ports can be
// discovered independently of the managed background server's ui.json.
func recordUIServer(a uiServerAddress) func() {
	pruneDeadServerRecords(cullyDir())
	path := filepath.Join(cullyDir(), fmt.Sprintf("ui-server-%d.json", os.Getpid()))
	// Extra fields tie the record to this run's log lines; readers decode only the address.
	b, _ := json.Marshal(struct {
		uiServerAddress
		PID     int    `json:"pid"`
		Boot    string `json:"boot"`
		Started string `json:"started"`
	}{a, os.Getpid(), uiBoot, time.Now().UTC().Format(time.RFC3339)})
	_ = os.WriteFile(path, b, 0o600)
	return func() { _ = os.Remove(path) }
}

// runningUIAddrs returns the http addresses of the Cully UIs that are alive on this computer: the managed
// background UI in ui.json, and every foreground one (`cully ui --addr ...`) through its per-process record.
// A UI started by hand never writes ui.json, so reading only that file left `cully mcp serve` opening
// memory.db beside a running UI.
func runningUIAddrs() []string {
	var out []string
	seen := map[string]bool{}
	add := func(addr string) {
		if addr != "" && !seen[addr] {
			seen[addr] = true
			out = append(out, addr)
		}
	}
	if info, ok := readUIInfo(); ok && uiAlive(info) {
		add(info.Addr)
	}
	paths, _ := filepath.Glob(filepath.Join(cullyDir(), "ui-server-*.json"))
	sort.Strings(paths)
	for _, path := range paths {
		var rec struct {
			uiServerAddress
			PID int `json:"pid"`
		}
		b, err := os.ReadFile(path)
		if err != nil || json.Unmarshal(b, &rec) != nil || (rec.Scheme != "" && rec.Scheme != "http") {
			continue
		}
		if uiAlive(uiInfo{Addr: rec.Addr, PID: rec.PID}) && uiPIDIsMyCully(rec.PID) {
			add(rec.Addr)
		}
	}
	return out
}

// uiPIDIsMyCully reports whether pid is a running cully process of this user. The UI token is sent to the
// recorded address, so a record left by a dead UI, whose port another program has taken, must not qualify.
func uiPIDIsMyCully(pid int) bool {
	out, err := exec.Command("ps", "-o", "uid=,comm=", "-p", strconv.Itoa(pid)).Output()
	f := strings.Fields(string(out))
	return err == nil && len(f) >= 2 && f[0] == strconv.Itoa(os.Getuid()) && strings.Contains(filepath.Base(strings.Join(f[1:], " ")), "cully")
}

func printUIStatus(w io.Writer) error {
	servers := make(map[uiServerAddress]struct{})
	paths, _ := filepath.Glob(filepath.Join(cullyDir(), "ui-server-*.json"))
	for _, path := range paths {
		var a uiServerAddress
		if b, err := os.ReadFile(path); err == nil && json.Unmarshal(b, &a) == nil {
			servers[a] = struct{}{}
		}
	}
	if info, ok := readUIInfo(); ok && uiAlive(info) {
		servers[uiServerAddress{Scheme: "http", Addr: info.Addr}] = struct{}{}
	}
	// Servers started by earlier builds do not write the per-process record.
	if out, err := exec.Command("ps", "-ww", "-axo", "uid=,args=").Output(); err == nil {
		for _, line := range strings.Split(string(out), "\n") {
			if a, ok := legacyUIServer(line, strconv.Itoa(os.Getuid())); ok {
				servers[a] = struct{}{}
			}
		}
	}
	transport := &http.Transport{DisableKeepAlives: true}
	client := &http.Client{
		Transport:     transport,
		Timeout:       500 * time.Millisecond,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	links := make(map[string]struct{})
	for a := range servers {
		if a.responds(client) {
			links[a.link()] = struct{}{}
		}
	}
	if len(links) == 0 {
		return errors.New("no running Cully UI server found")
	}
	sorted := make([]string, 0, len(links))
	for link := range links {
		sorted = append(sorted, link)
	}
	sort.Strings(sorted)
	_, err := fmt.Fprintln(w, strings.Join(sorted, "\n"))
	return err
}

func (a uiServerAddress) responds(client *http.Client) bool {
	host, port, err := net.SplitHostPort(a.Addr)
	n, portErr := strconv.Atoi(port)
	if err != nil || portErr != nil || n <= 0 || n > 65535 || (a.Scheme != "http" && a.Scheme != "https") {
		return false
	}
	if a.Scheme == "http" && (host == "" || net.ParseIP(host).IsUnspecified()) {
		host = "127.0.0.1"
	}
	probe := url.URL{Scheme: a.Scheme, Host: net.JoinHostPort(host, port), Path: "/"}
	if host == "" || net.ParseIP(host).IsUnspecified() {
		probe.Host, _ = os.Hostname()
		probe.Host = net.JoinHostPort(probe.Host, port)
	}
	req, err := http.NewRequest(http.MethodHead, probe.String(), nil)
	if err != nil {
		return false
	}
	resp, err := client.Do(req)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	return resp.StatusCode == http.StatusOK && resp.Header.Get("X-Cully-Build") != ""
}

func legacyUIServer(line, uid string) (uiServerAddress, bool) {
	fields := strings.Fields(line)
	if len(fields) < 3 || fields[0] != uid || fields[2] != "ui" {
		return uiServerAddress{}, false
	}
	name := filepath.Base(fields[1])
	if name != "cully" && name != "cully-ui" && name != "cully-ui-bin" {
		return uiServerAddress{}, false
	}
	if len(fields) > 3 && !strings.HasPrefix(fields[3], "-") {
		return uiServerAddress{}, false
	}
	a := uiServerAddress{Scheme: "http", Addr: "127.0.0.1:7777"}
	for i := 3; i < len(fields); i++ {
		key, value, assigned := strings.Cut(strings.TrimLeft(fields[i], "-"), "=")
		switch key {
		case "addr":
			if !assigned && i+1 < len(fields) {
				i++
				value = fields[i]
			}
			a.Addr = value
		case "tls-cert":
			a.Scheme = "https"
		}
	}
	return a, true
}
