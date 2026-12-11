package cully

import (
	"context"
	"log"
	"sync"
	"time"

	"github.com/mcp-runtime/cully/internal/memory"
)

// Semantic duplicates in memory, Local mode only. Capture sends each record's vector with its text; the store
// reports existing records whose meaning is close (never merging by default and never into a locked or
// hand-edited record). Records saved before the model was set up, by an agent, or under another model are
// embedded in the background, and a change of model clears the index and embeds everything again.

// uiCaptureDupe is what was found for one captured key, kept in cully.db for the memory page to show.
type uiCaptureDupe struct {
	Key        string             `json:"key"`
	At         time.Time          `json:"at"`
	Model      string             `json:"model"`
	Candidates []memory.Candidate `json:"candidates"`
}

var (
	uiEmbedMaintainMu   sync.Mutex
	uiEmbedCallerWarned sync.Once
)

// captureEmbed adds the record's vector and the duplicate-check settings to in. It returns false (and leaves in
// alone) when there is no embedded service, no ready model, or the index holds vectors from another model that
// the background pass has not replaced yet.
func (m *uiManager) captureEmbed(in *memory.CaptureInput) bool {
	api := embeddedAPI()
	if api.Admin == nil || api.Execute == nil {
		return false
	}
	s, _ := m.embed.semantic()
	if s == nil {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	model := s.Matcher.E.Model()
	if st, err := api.Admin.VectorState(ctx); err != nil || st.Model == "caller" || (st.Model != "" && st.Model != model) {
		return false
	}
	vs, err := s.Matcher.E.Embed(ctx, []string{memory.EmbedText(in.Summary, in.Approach, in.Outcome, in.Issue, in.Learning, in.NextSteps)})
	if err != nil || len(vs) != 1 {
		log.Printf("cully: could not embed a memory record (%s); it is saved without a vector and embedded later", uiClipWords(errText(err), 100))
		return false
	}
	in.Embedding, in.EmbeddingModel = vs[0], model
	in.OnDuplicate, in.MergeAt, in.RelatedAt = memory.OnDuplicateReport, s.Th.Merge, s.Th.Related
	return true
}

func errText(err error) string {
	if err == nil {
		return "no vector"
	}
	return err.Error()
}

// captureSemantic saves a capture that carries a vector, through the service's own request path so the
// duplicate candidates come back, and keeps them for the page.
func (m *uiManager) captureSemantic(in memory.CaptureInput) bool {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	res, err := embeddedAPI().Execute(ctx, memory.Request{Operation: "capture", Capture: &in})
	if err != nil {
		log.Printf("cully: memory capture was not saved (%s); it is retried later", uiClipWords(err.Error(), 120))
		return false
	}
	if len(res.Candidates) > 0 {
		uiDB().put("capture_dupes", in.Key, uiCaptureDupe{Key: in.Key, At: time.Now().UTC(), Model: in.EmbeddingModel, Candidates: res.Candidates})
		log.Printf("cully: memory record %s resembles %d existing record(s) by meaning (best %.2f); kept both; the finding is kept in the UI database", in.Key, len(res.Candidates), res.Candidates[0].Score)
	} else {
		uiDB().del("capture_dupes", in.Key)
	}
	return true
}

const (
	uiEmbedPassBatch  = 50
	uiEmbedPassBudget = 45 * time.Second
)

// embedMaintain brings the vector index up to date: after a model change it clears the index (sqlite-vec fixes
// the dimension at first use) and embeds every active record again; otherwise it embeds records that have no
// vector from the current model for their current text. It stops at a time budget and continues next pass.
// It returns how many records it embedded.
func (m *uiManager) embedMaintain() int {
	api := embeddedAPI()
	if api.Admin == nil {
		return 0
	}
	s, _ := m.embed.semantic()
	if s == nil || !uiEmbedMaintainMu.TryLock() {
		return 0
	}
	defer uiEmbedMaintainMu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), uiEmbedPassBudget+30*time.Second)
	defer cancel()
	model := s.Matcher.E.Model()
	st, err := api.Admin.VectorState(ctx)
	if err != nil {
		return 0
	}
	if st.Model == "caller" {
		uiEmbedCallerWarned.Do(func() {
			log.Printf("cully: memory holds vectors an agent supplied (model unnamed); they are left as they are and local embeddings are not added")
		})
		return 0
	}
	if st.Model != "" && st.Model != model {
		log.Printf("cully: the embedding model changed from %s to %s; clearing the vector index and embedding memory again", st.Model, model)
		if err := api.Admin.ResetVectors(ctx); err != nil {
			log.Printf("cully: could not clear the vector index (%s)", uiClipWords(err.Error(), 100))
			return 0
		}
	}
	owner := uiMemoryOwner()
	done, start := 0, time.Now()
	for time.Since(start) < uiEmbedPassBudget {
		todo, err := api.Admin.Unembedded(ctx, owner, model, uiEmbedPassBatch)
		if err != nil || len(todo) == 0 {
			break
		}
		texts := make([]string, len(todo))
		for i, t := range todo {
			texts[i] = t.Text
		}
		vs, err := s.Matcher.E.Embed(ctx, texts)
		if err != nil || len(vs) != len(todo) {
			log.Printf("cully: embedding memory stopped (%s); it continues on the next pass", uiClipWords(errText(err), 100))
			break
		}
		for i, t := range todo {
			if err := api.Admin.SetVector(ctx, owner, t.ID, model, vs[i]); err != nil {
				log.Printf("cully: could not store a vector (%s)", uiClipWords(err.Error(), 100))
				return done
			}
			done++
		}
	}
	return done
}
