package stories

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/pders01/fwrd/internal/terminaltext"
)

// Replay identifies a reconstruction, not an archived snapshot.
type Replay struct {
	AsOf       time.Time `json:"as_of"`
	Candidates int       `json:"candidates"`
}

// Report uses an explicit allowlist. Article IDs can contain URLs; bodies,
// descriptions, links and reader state do not belong in diagnostic output.
type Report struct {
	*Replay
	Vocabulary string        `json:"vocabulary,omitempty"`
	Recognized *int          `json:"recognized_titles,omitempty"`
	Window     string        `json:"window"`
	Threshold  int           `json:"threshold"`
	Articles   int           `json:"articles"`
	Grouped    int           `json:"grouped_articles"`
	Standalone int           `json:"standalone_articles"`
	Distinct   int           `json:"distinct_stories"`
	Reduction  float64       `json:"headline_reduction_percent"`
	Groups     []groupReport `json:"groups"`
	NearMisses []missReport  `json:"near_misses,omitempty"`
}
type missReport struct {
	Pair     [2]articleReport `json:"pair"`
	Score    int              `json:"score"`
	Reason   string           `json:"reason"`
	Evidence *Evidence        `json:"evidence,omitempty"`
}
type groupReport struct {
	ID             string          `json:"id"`
	Headline       string          `json:"headline"`
	PrimaryDesk    string          `json:"primary_desk"`
	Desks          []string        `json:"desks"`
	SourceCount    int             `json:"source_count"`
	MinSimilarity  int             `json:"min_similarity"`
	FirstPublished time.Time       `json:"first_published"`
	LastPublished  time.Time       `json:"last_published"`
	Coverage       []articleReport `json:"coverage"`
}
type articleReport struct {
	Title          string    `json:"title"`
	Source         string    `json:"source"`
	Desk           string    `json:"desk"`
	Published      time.Time `json:"published"`
	Representative bool      `json:"representative,omitempty"`
	Match          *Evidence `json:"match,omitempty"`
}

func reportArticle(item Item) articleReport {
	return articleReport{Title: item.Article.Title, Source: item.Source, Desk: item.Desk, Published: item.Article.Published}
}

// NewReport projects a model onto diagnostic data without retaining article bodies.
func NewReport(m *Model, explain bool) Report {
	r := Report{Vocabulary: m.Vocabulary, Window: m.Window.String(), Threshold: MinScore, Distinct: len(m.Stories), Groups: []groupReport{}}
	if m.Vocabulary != "" {
		r.Recognized = new(m.Recognized)
	}
	for _, s := range m.Stories {
		r.Articles += len(s.Coverage)
		if len(s.Coverage) == 1 {
			r.Standalone++
			continue
		}
		r.Grouped += len(s.Coverage)
		g := groupReport{ID: s.ID, Headline: s.Headline.Article.Title, PrimaryDesk: s.Headline.Desk, Desks: s.Desks,
			SourceCount: s.SourceCount, MinSimilarity: s.MinSimilarity, FirstPublished: s.FirstPublished, LastPublished: s.LastPublished}
		for _, item := range s.Coverage {
			a := item.Article
			entry := reportArticle(item)
			entry.Representative = a == s.Headline.Article
			if explain && !entry.Representative {
				e := s.Evidence[a.ID]
				entry.Match = &e
			}
			g.Coverage = append(g.Coverage, entry)
		}
		r.Groups = append(r.Groups, g)
	}
	if r.Articles > 0 {
		r.Reduction = 100 * float64(r.Articles-r.Distinct) / float64(r.Articles)
	}
	for i := range m.NearMisses {
		miss := &m.NearMisses[i]
		p := missReport{Pair: [2]articleReport{reportArticle(miss.Left), reportArticle(miss.Right)}, Score: miss.Evidence.Score, Reason: miss.Evidence.Rejection}
		if explain {
			p.Evidence = &miss.Evidence
		}
		r.NearMisses = append(r.NearMisses, p)
	}
	return r
}

// WriteReport lists only multi-source groups; standalone articles count
// towards the summary but never crowd out the coverage under review.
func WriteReport(w io.Writer, m *Model, asJSON, explain bool) error {
	r := NewReport(m, explain)
	if asJSON {
		enc := json.NewEncoder(w)
		enc.SetIndent("", "  ")
		return enc.Encode(r)
	}
	return r.WriteText(w, explain)
}

func (r *Report) WriteText(w io.Writer, explain bool) error {
	var out strings.Builder
	if r.Replay != nil {
		fmt.Fprintf(&out, "\nPublication replay: %s · %d candidates\n", r.AsOf.Format(time.RFC3339Nano), r.Candidates)
	}
	fmt.Fprintf(&out, "Story preview: %d articles · %d distinct stories · %.1f%% fewer headlines\n", r.Articles, r.Distinct, r.Reduction)
	fmt.Fprintf(&out, "Multi-source groups: %d · grouped articles: %d · %d standalone\n", len(r.Groups), r.Grouped, r.Standalone)
	if r.Recognized != nil {
		fmt.Fprintf(&out, "Experimental vocabulary: %s · titles recognized: %d\n", r.Vocabulary, *r.Recognized)
	}
	if explain {
		fmt.Fprintf(&out, "Maximum span: %s · match: %d/100 or an event signature · * representative headline\n", r.Window, r.Threshold)
	}
	for i := range r.Groups {
		g := &r.Groups[i]
		fmt.Fprintf(&out, "\n%02d  %s\n", i+1, oneLine(g.Headline))
		fmt.Fprintf(&out, "    %s · %d sources · %d articles · span %s\n", oneLine(g.PrimaryDesk), g.SourceCount, len(g.Coverage), g.LastPublished.Sub(g.FirstPublished).Round(time.Second))
		if explain {
			fmt.Fprintf(&out, "    Weakest pair: %d/100\n", g.MinSimilarity)
		}
		for _, a := range g.Coverage {
			marker := " "
			if a.Representative {
				marker = "*"
			}
			fmt.Fprintf(&out, "  %s %s [%s]  %s\n", marker, oneLine(a.Source), oneLine(a.Desk), oneLine(a.Title))
			if a.Match != nil {
				writeEvidence(&out, a.Match)
			}
		}
	}
	if len(r.NearMisses) > 0 {
		fmt.Fprintln(&out, "\nNear misses (raw similarity, not grouped):")
		for i := range r.NearMisses {
			p := &r.NearMisses[i]
			fmt.Fprintf(&out, "  %d/100 · %s\n", p.Score, p.Reason)
			for _, a := range p.Pair {
				fmt.Fprintf(&out, "    %s [%s]  %s\n", oneLine(a.Source), oneLine(a.Desk), oneLine(a.Title))
			}
			if p.Evidence != nil {
				writeEvidence(&out, p.Evidence)
			}
		}
	}
	_, err := io.WriteString(w, out.String())
	return err
}

func oneLine(s string) string { return strings.Join(strings.Fields(terminaltext.Safe(s)), " ") }

func writeEvidence(out *strings.Builder, e *Evidence) {
	if e.Concepts != nil {
		for _, hint := range e.Concepts {
			fmt.Fprintf(out, "      Concept: %s · %s (%s)\n", hint.Concept, hint.Expression, hint.Assertion)
		}
	}
	if e.SameURL {
		fmt.Fprintln(out, "      100/100 · same normalized permalink and overlapping title")
		return
	}
	fmt.Fprintf(out, "      %d/100 · title %d · phrases %d · names %d · description %d · time %d\n", e.Score, e.Title, e.Phrase, e.Name, e.Description, e.Time)
	fmt.Fprintf(out, "      Terms: %s\n", oneLine(strings.Join(e.Terms, ", ")))
	if len(e.Anchors) > 0 {
		fmt.Fprintf(out, "      Name hints: %s\n", oneLine(strings.Join(e.Anchors, ", ")))
	}
	if e.Signature != "" {
		fmt.Fprintf(out, "      Event signature: %s\n", e.Signature)
	}
	if len(e.Phrases) > 0 {
		fmt.Fprintf(out, "      Phrases: %s\n", oneLine(strings.Join(e.Phrases, ", ")))
	}
}
