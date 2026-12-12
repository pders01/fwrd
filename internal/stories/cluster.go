// Package stories groups coverage of individual events in one bounded edition.
// It does not modify articles or persist relationships between editions.
package stories

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"slices"
	"strconv"
	"time"

	"github.com/pders01/fwrd/internal/storage"
)

// Item carries the caller's source identity and explicit desk assignment.
type Item struct {
	Article *storage.Article
	Source  string
	Desk    string
}

type Options struct {
	Now           time.Time
	Window        time.Duration
	NearMissLimit int         // zero disables rejected-pair diagnostics
	Vocabulary    *Vocabulary // nil preserves the ordinary matcher
}

const DefaultWindow = 72 * time.Hour
const MinScore = 65

type Story struct {
	ID                            string // membership fingerprint, not a durable event identifier
	Headline                      Item
	Coverage                      []Item
	SourceCount                   int
	Desks                         []string
	FirstPublished, LastPublished time.Time
	MinSimilarity                 int // weakest pair in the group
	// Pairwise evidence for each additional article against the headline.
	Evidence map[string]Evidence
}

type Model struct {
	Stories         []*Story // includes singletons
	Window          time.Duration
	NearMisses      []NearMiss
	Vocabulary      string
	Recognized      int
	byID, byArticle map[string]*Story
	docs            []document // dated edition, sorted by article ID
	weights         map[string]int
}

func (m *Model) ByID(id string) *Story      { return m.byID[id] }
func (m *Model) ByArticle(id string) *Story { return m.byArticle[id] }

type document struct {
	Item
	features
	titleWeight int
	hint        *eventHint
}
type edge struct{ a, b, score int }

// Build expects an edition-sized selection (normally <=400 unique article
// IDs), not an entire archive. The caller supplies the publication cutoff;
// zero disables the future check without reading the wall clock.
func Build(items []Item, opts Options) *Model {
	if opts.Window <= 0 {
		opts.Window = DefaultWindow
	}
	m := &Model{Window: opts.Window, byID: make(map[string]*Story), byArticle: make(map[string]*Story)}
	if opts.Vocabulary != nil {
		m.Vocabulary = opts.Vocabulary.language
	}
	docs := make([]document, 0, len(items))
	var singles []Item
	for _, item := range items {
		a := item.Article
		if a == nil {
			continue
		}
		if a.Published.IsZero() || (!opts.Now.IsZero() && a.Published.After(opts.Now)) {
			singles = append(singles, item)
			continue
		}
		doc := document{Item: item, features: extract(item)}
		if opts.Vocabulary != nil {
			doc.hint = opts.Vocabulary.recognize(a.Title)
			if doc.hint != nil {
				m.Recognized++
			}
		}
		docs = append(docs, doc)
	}
	slices.SortFunc(docs, func(a, b document) int { return cmp.Compare(a.Article.ID, b.Article.ID) })
	weights := titleWeights(docs)
	m.docs, m.weights = docs, weights
	for i := range docs {
		for _, term := range docs[i].title {
			docs[i].titleWeight += weights[term]
		}
	}
	groups, scores := cluster(docs, opts.Window, weights)
	for _, group := range groups {
		if len(group) == 0 {
			continue
		}
		s := compose(docs, group, scores, opts.Window, weights)
		m.add(s)
	}
	if opts.NearMissLimit > 0 {
		m.findNearMisses(docs, weights, opts.NearMissLimit)
	}
	for _, item := range singles {
		m.add(&Story{Headline: item, Coverage: []Item{item}, Desks: []string{item.Desk}, SourceCount: 1, FirstPublished: item.Article.Published, LastPublished: item.Article.Published})
	}
	slices.SortFunc(m.Stories, func(a, b *Story) int {
		rank := func(s *Story) time.Time {
			if !opts.Now.IsZero() && s.LastPublished.After(opts.Now) {
				return time.Time{}
			}
			return s.LastPublished
		}
		if c := rank(b).Compare(rank(a)); c != 0 {
			return c
		}
		return cmp.Compare(a.ID, b.ID)
	})
	return m
}

func (m *Model) add(s *Story) {
	ids := make([]string, 0, len(s.Coverage))
	for _, item := range s.Coverage {
		ids = append(ids, item.Article.ID)
		m.byArticle[item.Article.ID] = s
	}
	slices.Sort(ids)
	hash := sha256.New()
	for _, id := range ids {
		hash.Write([]byte(strconv.Itoa(len(id)) + ":" + id))
	}
	s.ID = hex.EncodeToString(hash.Sum(nil)[:12])
	m.Stories = append(m.Stories, s)
	m.byID[s.ID] = s
}

// Start with the strongest cross-source pairs. Merge only when every pair
// across both groups qualifies, preventing A–B–C chains from hiding stories.
// A second report from the same source can join but cannot seed a story.
func cluster(docs []document, window time.Duration, weights map[string]int) (groups [][]int, scores [][]uint8) {
	n := len(docs)
	scores = make([][]uint8, n)
	groups = make([][]int, n)
	owners := make([]int, n)
	var edges []edge
	for i := range docs {
		scores[i] = make([]uint8, n)
		owners[i] = i
		groups[i] = []int{i}
		for j := 0; j < i; j++ {
			match := similarity(&docs[i], &docs[j], window, weights, false)
			score := match.Score
			if !match.accepted() {
				continue
			}
			scores[i][j], scores[j][i] = uint8(score), uint8(score)
			if docs[i].Source != "" && docs[j].Source != "" && docs[i].Source != docs[j].Source {
				edges = append(edges, edge{i, j, score})
			}
		}
	}
	// Documents were sorted by ID, so equal scores already have stable order.
	slices.SortStableFunc(edges, func(a, b edge) int { return b.score - a.score })
	for _, e := range edges {
		a, b := owners[e.a], owners[e.b]
		if a == b || !compatible(groups[a], groups[b], scores) {
			continue
		}
		for _, i := range groups[b] {
			owners[i] = a
		}
		groups[a] = append(groups[a], groups[b]...)
		groups[b] = nil
	}
	return groups, scores
}

func compatible(a, b []int, scores [][]uint8) bool {
	for _, i := range a {
		for _, j := range b {
			if scores[i][j] == 0 {
				return false
			}
		}
	}
	return true
}

func compose(docs []document, group []int, scores [][]uint8, window time.Duration, weights map[string]int) *Story {
	slices.SortFunc(group, func(i, j int) int {
		if c := docs[j].Article.Published.Compare(docs[i].Article.Published); c != 0 {
			return c
		}
		return cmp.Compare(docs[i].Article.ID, docs[j].Article.ID)
	})
	s := &Story{FirstPublished: docs[group[len(group)-1]].Article.Published, LastPublished: docs[group[0]].Article.Published}
	sources := map[string]bool{}
	best, totalBest := group[0], -1
	for _, i := range group {
		item := docs[i].Item
		s.Coverage = append(s.Coverage, item)
		sources[item.Source] = true
		if !slices.Contains(s.Desks, item.Desk) {
			s.Desks = append(s.Desks, item.Desk)
		}
		total := 0
		for _, j := range group {
			if i == j {
				continue
			}
			score := int(scores[i][j])
			total += score
			if s.MinSimilarity == 0 || score < s.MinSimilarity {
				s.MinSimilarity = score
			}
		}
		// Choose the most representative real headline. Break ties by recency then ID.
		if total > totalBest {
			best, totalBest = i, total
		}
	}
	s.Headline = docs[best].Item
	s.SourceCount = len(sources)
	slices.Sort(s.Desks)
	if len(group) > 1 {
		s.Evidence = make(map[string]Evidence, len(group)-1)
		for _, i := range group {
			if i != best {
				s.Evidence[docs[i].Article.ID] = similarity(&docs[best], &docs[i], window, weights, true)
			}
		}
	}
	return s
}
