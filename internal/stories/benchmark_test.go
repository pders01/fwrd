package stories

import (
	"fmt"
	"testing"
	"time"
)

// All articles fall within the window. Include recurrent titles with numbers
// and multiple similar but distinct reports without numeric short-circuits.
func BenchmarkEdition400(b *testing.B) {
	for _, kind := range []string{"numbered", "mixed", "mixed-en"} {
		b.Run(kind, func(b *testing.B) {
			items := make([]Item, 400)
			patterns := []string{
				"%s launches new privacy controls for developers",
				"%s approves revised rail funding plan",
				"After delays, %s opens its first railway terminal",
				"Supreme Court hears %s privacy appeal",
				"Major earthquake strikes northern %s",
				"%s election: what the results mean for local business",
				"New satellite images of %s reveal record flooding",
				"Annual %s research conference announces prize winners",
			}
			for i := range items {
				event := i / 3
				title := fmt.Sprintf("Orbital mission %d completes lunar landing", event)
				if kind != "numbered" {
					name := fmt.Sprintf("City%c%c", 'a'+event/26, 'a'+event%26)
					title = fmt.Sprintf(patterns[event%len(patterns)], name)
				}
				items[i] = item(fmt.Sprint(i), fmt.Sprintf("source%d", i%40), title, time.Duration(i)*time.Minute)
				items[i].Article.Description = "<p>" + title + ". More details and analysis in today's report.</p>"
			}
			opts := Options{Now: now}
			if kind == "mixed-en" {
				v, err := LoadVocabulary("en")
				if err != nil {
					b.Fatal(err)
				}
				opts.Vocabulary = v
			}
			if n := len(Build(items, opts).Stories); n != 134 {
				b.Fatalf("got %d stories, want 134", n)
			}
			b.ReportAllocs()
			for b.Loop() {
				Build(items, opts)
			}
		})
	}
}
