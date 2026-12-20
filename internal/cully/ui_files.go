package cully

import (
	"net/http"
	"path"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

const (
	uiFilesMax      = 50      // results returned for one query
	uiFilesScanMax  = 200_000 // paths looked at in one repository
	uiFilesQueryMax = 200     // bytes of query accepted
	uiFilesTTL      = 5 * time.Second
)

type uiFileHit struct {
	Path string `json:"path"`
	Dir  bool   `json:"dir"`
}

type uiFileList struct {
	at    time.Time
	paths []string
}

var (
	uiFilesMu    sync.Mutex
	uiFilesCache = map[string]uiFileList{}
)

// uiSafeRelPath reports whether a name from git can be offered as a mention: relative, inside the
// repository, valid text and free of control characters.
func uiSafeRelPath(p string) bool {
	if p == "" || len(p) > 1024 || !utf8.ValidString(p) || strings.HasPrefix(p, "/") || strings.Contains(p, "\\") {
		return false
	}
	for _, r := range p {
		if r < 0x20 || r == 0x7f {
			return false
		}
	}
	for _, part := range strings.Split(p, "/") {
		if part == "" || part == "." || part == ".." {
			return false
		}
	}
	return true
}

// uiRepoFiles lists tracked and untracked, non-ignored files of a repository with the same guarded
// git reader the diff uses (no hooks, no file-system monitor, no filter commands). It is kept for a
// few seconds so typing after an @ does not run git on every key.
func uiRepoFiles(dir string) []string {
	uiFilesMu.Lock()
	if c, ok := uiFilesCache[dir]; ok && time.Since(c.at) < uiFilesTTL {
		uiFilesMu.Unlock()
		return c.paths
	}
	uiFilesMu.Unlock()
	raw, _ := uiReadGit(dir, "ls-files", "-z", "--cached", "--others", "--exclude-standard")
	seen := map[string]bool{}
	var paths []string
	for _, p := range strings.Split(raw, "\x00") {
		if len(paths) >= uiFilesScanMax {
			break
		}
		if !uiSafeRelPath(p) || seen[p] {
			continue
		}
		seen[p] = true
		paths = append(paths, p)
	}
	uiFilesMu.Lock()
	if len(uiFilesCache) > 16 {
		uiFilesCache = map[string]uiFileList{}
	}
	uiFilesCache[dir] = uiFileList{at: time.Now(), paths: paths}
	uiFilesMu.Unlock()
	return paths
}

// uiFuzzyScore scores q as a subsequence of p (case-insensitive); higher is better, -1 is no match.
// Matches in the file name, at word starts and in a row score higher; shorter paths win ties.
func uiFuzzyScore(p, q string) int {
	if q == "" {
		return 1000 - len(p)
	}
	lp, lq := []rune(strings.ToLower(p)), []rune(strings.ToLower(q))
	base := len([]rune(path.Dir(p)))
	if base > 0 {
		base++
	}
	score, qi, prev := 0, 0, -2
	for i, r := range lp {
		if qi < len(lq) && r == lq[qi] {
			score += 10
			if i == prev+1 {
				score += 15
			}
			if i == 0 || strings.ContainsRune("/._- ", lp[i-1]) {
				score += 12
			}
			if i >= base {
				score += 6
			}
			prev = i
			qi++
		}
	}
	if qi < len(lq) {
		return -1
	}
	if strings.Contains(strings.ToLower(path.Base(p)), strings.ToLower(q)) {
		score += 80
	}
	return score*10 - len(lp)
}

// uiFileSearch returns the best matches: files, and the folders that hold them.
func uiFileSearch(paths []string, q string) []uiFileHit {
	type cand struct {
		hit   uiFileHit
		score int
	}
	var cs []cand
	dirs := map[string]bool{}
	add := func(p string, dir bool) {
		if s := uiFuzzyScore(p, q); s >= 0 {
			cs = append(cs, cand{uiFileHit{p, dir}, s})
		}
	}
	for _, p := range paths {
		add(p, false)
		for d := path.Dir(p); d != "." && d != "/" && !dirs[d]; d = path.Dir(d) {
			dirs[d] = true
			add(d, true)
		}
	}
	sort.SliceStable(cs, func(i, j int) bool {
		if cs[i].score != cs[j].score {
			return cs[i].score > cs[j].score
		}
		return cs[i].hit.Path < cs[j].hit.Path
	})
	if len(cs) > uiFilesMax {
		cs = cs[:uiFilesMax]
	}
	out := make([]uiFileHit, 0, len(cs))
	for _, c := range cs {
		if c.hit.Dir {
			c.hit.Path += "/"
		}
		out = append(out, c.hit)
	}
	return out
}

// filesGet answers GET /api/files?repo=&q= for the @ mention menu. The repository must be one the page
// was given, and only paths git lists inside it are returned.
func (s *uiServer) filesGet(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query().Get("q")
	if len(q) > uiFilesQueryMax || !utf8.ValidString(q) || strings.ContainsAny(q, "\x00\n\r") {
		uiError(w, http.StatusBadRequest, "query is not valid")
		return
	}
	dir, err := s.m.resolveRepo(r.URL.Query().Get("repo"))
	if err != nil {
		uiError(w, http.StatusBadRequest, err.Error())
		return
	}
	paths := uiRepoFiles(dir)
	uiJSON(w, http.StatusOK, map[string]any{"files": uiFileSearch(paths, q), "total": len(paths)})
}
