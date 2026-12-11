package cully

import (
	"context"
	"flag"
	"fmt"
	"io"
	"time"

	"github.com/mcp-runtime/cully/internal/embed"
)

// RunEmbed is `cully embed setup|status|calibrate`: the local embedding model behind semantic duplicate checks.
func RunEmbed(w io.Writer, args []string) error {
	usage := fmt.Errorf("usage: cully embed setup | status | calibrate [--pairs FILE] [--save]")
	if len(args) == 0 {
		return usage
	}
	e := &uiEmbed{}
	m, known := uiEmbedSelected()
	if !known {
		fmt.Fprintf(w, "CULLY_EMBED_MODEL names an unknown model; using %s. Supported: ", m.Name)
		for i, k := range embed.Models {
			if i > 0 {
				fmt.Fprint(w, ", ")
			}
			fmt.Fprint(w, k.Alias)
		}
		fmt.Fprintln(w)
	}
	switch args[0] {
	case "setup":
		fmt.Fprintf(w, "Setting up %s in %s (a private Python environment; the model downloads once, about 100 MB).\n", m.Name, uiEmbedDir())
		if err := e.install(m); err != nil {
			return err
		}
		fmt.Fprintln(w, "Ready. Restart `cully ui` so the proposal gate and memory capture use it; they fall back to word overlap until then.")
		return nil
	case "status":
		th, _ := embed.LoadThresholds(uiEmbedThresholdsPath(), m.Name)
		fmt.Fprintf(w, "model: %s (%d dimensions, %d tokens)\nset up: %v\n", m.Name, m.Dims, m.MaxTokens, e.ready())
		kind := "starting guesses, not measured"
		if th.Measured {
			kind = fmt.Sprintf("calibrated on %d labelled pairs", th.Pairs)
		}
		fmt.Fprintf(w, "thresholds: merge %.3f, related %.3f (%s)\n", th.Merge, th.Related, kind)
		if !e.ready() {
			fmt.Fprintln(w, "Until the model is set up (cully embed setup), duplicate checks use word overlap only.")
		}
		return nil
	case "calibrate":
		fs := flag.NewFlagSet("embed calibrate", flag.ContinueOnError)
		pairs := fs.String("pairs", "", "JSON file of labelled pairs ({a, b, label: duplicate|related|distinct}); default: the 36 pairs shipped with Cully")
		save := fs.Bool("save", false, "keep the chosen thresholds for this model")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		if !e.ready() {
			return fmt.Errorf("the model %s is not set up; run `cully embed setup` first", m.Name)
		}
		var ps []embed.Pair
		var err error
		if *pairs != "" {
			ps, err = embed.LoadPairs(*pairs)
		} else {
			ps, err = embed.ParsePairs(embed.DefaultPairs)
		}
		if err != nil {
			return err
		}
		defer e.stop()
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
		defer cancel()
		rep, err := embed.Calibrate(ctx, e, ps)
		if err != nil {
			return err
		}
		fmt.Fprintf(w, "model %s, %d pairs\n", rep.Thresholds.Model, len(ps))
		for _, l := range []string{embed.Duplicate, embed.Related, embed.Distinct} {
			sc := rep.Scores[l]
			if len(sc) == 0 {
				continue
			}
			lo, hi := sc[0], sc[0]
			for _, s := range sc {
				if s < lo {
					lo = s
				}
				if s > hi {
					hi = s
				}
			}
			fmt.Fprintf(w, "  %-9s %2d pairs, score %.3f to %.3f\n", l, len(sc), lo, hi)
		}
		fmt.Fprintf(w, "merge   %.3f  duplicates precision %.2f, recall %.2f\n", rep.Thresholds.Merge, rep.MergePrecision, rep.MergeRecall)
		fmt.Fprintf(w, "related %.3f  duplicate-or-related precision %.2f, recall %.2f\n", rep.Thresholds.Related, rep.RelatedPrecision, rep.RelatedRecall)
		fmt.Fprintln(w, "These figures are measured on the pairs the thresholds were chosen from, so they are optimistic. Add pairs from your own memory (--pairs) before trusting them.")
		if *save {
			if err := embed.SaveThresholds(uiEmbedThresholdsPath(), rep.Thresholds); err != nil {
				return err
			}
			fmt.Fprintln(w, "Saved. Restart `cully ui` to use them.")
		} else {
			fmt.Fprintln(w, "Not saved; add --save to keep them.")
		}
		return nil
	}
	return usage
}
