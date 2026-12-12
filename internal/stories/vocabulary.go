package stories

import (
	"bytes"
	_ "embed"
	"fmt"
	"html"
	"slices"
	"strings"

	"github.com/pders01/fwrd/internal/topics"
	"github.com/pelletier/go-toml/v2"
)

//go:embed vocabulary.en.toml
var english []byte

// Vocabulary is an immutable, opt-in phrase index shared by replay cutoffs.
type Vocabulary struct {
	language string
	root     phraseNode
}

type phraseNode struct {
	next                         map[string]*phraseNode
	event, qualifier, expression string
	length                       int
}

// LoadVocabulary compiles only embedded data, never a user-supplied path.
func LoadVocabulary(language string) (*Vocabulary, error) {
	if language != "en" {
		return nil, fmt.Errorf("unsupported vocabulary (available: en)")
	}
	return compileVocabulary(language, english)
}

func compileVocabulary(language string, data []byte) (*Vocabulary, error) {
	var config struct {
		Events     map[string][]string
		Qualifiers map[string][]string
	}
	if err := toml.NewDecoder(bytes.NewReader(data)).DisallowUnknownFields().Decode(&config); err != nil {
		return nil, err
	}
	if len(config.Events) == 0 || len(config.Qualifiers) == 0 {
		return nil, fmt.Errorf("missing events or qualifiers")
	}
	v := &Vocabulary{language: language}
	for kind, section := range []map[string][]string{config.Events, config.Qualifiers} {
		for id, expressions := range section {
			if id == "" || len(expressions) == 0 {
				return nil, fmt.Errorf("empty vocabulary entry")
			}
			for _, expression := range expressions {
				words := vocabularyWords(expression)
				if len(words) == 0 || len(words) > 8 {
					return nil, fmt.Errorf("invalid expression %q", expression)
				}
				node := &v.root
				for _, word := range words {
					if node.next == nil {
						node.next = make(map[string]*phraseNode)
					}
					if node.next[word] == nil {
						node.next[word] = &phraseNode{}
					}
					node = node.next[word]
				}
				if node.expression != "" {
					return nil, fmt.Errorf("duplicate expression %q", expression)
				}
				node.expression = expression
				node.length = len(words)
				if kind == 0 {
					node.event = id
				} else {
					node.qualifier = id
				}
			}
		}
	}
	return v, nil
}

func vocabularyWords(s string) []string {
	return wordPattern.FindAllString(strings.ToLower(s), 81)
}

// ConceptEvidence records a phrase and a heuristic qualifier, not a fact.
type ConceptEvidence struct {
	Concept    string `json:"concept"`
	Expression string `json:"expression"`
	Assertion  string `json:"assertion"`
}

type eventHint struct {
	ConceptEvidence
	context []string
}

func (v *Vocabulary) longest(words []string) *phraseNode {
	node := &v.root
	var match *phraseNode
	for _, word := range words {
		node = node.next[word]
		if node == nil {
			break
		}
		if node.expression != "" {
			match = node
		}
	}
	return match
}

// Match before stop-word removal. Do not infer the scope of multiple
// actions, or promote a question, denial or forecast to a reported event.
func (v *Vocabulary) recognize(title string) *eventHint {
	if len(title) > 4096 {
		return nil
	}
	title = topics.PlainText(html.UnescapeString(title))
	words := vocabularyWords(title)
	if len(words) > 80 {
		return nil
	}
	var event *phraseNode
	assertion := "reported"
	if strings.Contains(title, "?") {
		assertion = "questioned"
	}
	var context []string
	for len(words) > 0 {
		match := v.longest(words)
		if match == nil {
			context = append(context, words[0])
			words = words[1:]
			continue
		}
		if match.event != "" {
			if event != nil {
				return nil
			}
			event = match
			if assertion == "reported" && len(context) > 0 && context[len(context)-1] == "to" {
				assertion = "proposed"
			}
		} else if assertion == "reported" {
			assertion = match.qualifier
		}
		words = words[match.length:]
	}
	if event == nil {
		return nil
	}
	return &eventHint{
		ConceptEvidence: ConceptEvidence{Concept: event.event, Expression: event.expression, Assertion: assertion},
		context:         unique(terms(strings.Join(context, " "), 40, nil)),
	}
}

// Require a name hint and two other non-calendar details outside the action
// itself. A shared concept never suffices, nor does repeating the same phrase.
func vocabularyMatch(a, b *document) bool {
	left, right := a.hint, b.hint
	if left == nil || right == nil || left.Concept != right.Concept || left.Expression == right.Expression ||
		left.Assertion != "reported" || right.Assertion != "reported" {
		return false
	}
	var shared []string
	overlap(left.context, right.context, nil, &shared)
	shared = slices.DeleteFunc(shared, calendarTerm)
	if len(shared) < 3 || dice(len(shared), len(left.context)+len(right.context)) < 60 {
		return false
	}
	// A shared office or place must not hide a different named participant.
	for _, d := range []*document{a, b} {
		for _, name := range d.anchors {
			if slices.Contains(d.hint.context, name) && !slices.Contains(shared, name) {
				return false
			}
		}
	}
	return slices.ContainsFunc(shared, func(w string) bool { return slices.Contains(a.anchors, w) && slices.Contains(b.anchors, w) })
}
