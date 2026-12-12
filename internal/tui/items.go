package tui

import (
	"fmt"

	"github.com/pders01/fwrd/internal/media"
	"github.com/pders01/fwrd/internal/storage"
	"github.com/pders01/fwrd/internal/terminaltext"
)

type feedItem struct {
	feed *storage.Feed
}

func (i feedItem) Title() string {
	if i.feed.LastError != "" {
		return terminaltext.Safe(i.feed.Title) + " " + StatusErrorStyle.Render("✗ fetch failed")
	}
	return terminaltext.Safe(i.feed.Title)
}

func (i feedItem) Description() string {
	if i.feed.LastError == "" {
		return terminaltext.Safe(i.feed.Description)
	}
	line := "last refresh failed"
	if !i.feed.LastErrorAt.IsZero() {
		line += " " + i.feed.LastErrorAt.Format("Jan 2, 15:04")
	}
	line += ": " + truncateEnd(terminaltext.Safe(i.feed.LastError), defaultMaxDescriptionLength)
	return ErrorMessageStyle.Render(line)
}

func (i feedItem) FilterValue() string { return terminaltext.Safe(i.feed.Title) }

type articleItem struct {
	article    *storage.Article
	maxDescLen int
}

func (i articleItem) Title() string {
	star := ""
	if i.article.Starred {
		star = StarStyle.Render("★ ")
	}
	if i.article.Read {
		return star + ReadItemStyle.Render(terminaltext.Safe(i.article.Title))
	}
	return star + UnreadItemStyle.Render("● "+terminaltext.Safe(i.article.Title))
}

func (i articleItem) Description() string {
	desc := terminaltext.Safe(i.article.Description)
	limit := i.maxDescLen
	if limit <= 0 {
		limit = defaultMaxDescriptionLength
	}
	desc = truncateEnd(desc, limit)

	timeStr := ""
	if !i.article.Published.IsZero() {
		timeStr = TimeStyle.Render(" • " + i.article.Published.Format("Jan 2, 15:04"))
	}

	return renderMuted(desc) + timeStr
}

func (i articleItem) FilterValue() string { return terminaltext.Safe(i.article.Title) }

type searchResultItem struct {
	feed      *storage.Feed
	article   *storage.Article
	icons     *IconSet
	isArticle bool
}

func (i searchResultItem) Title() string {
	icons := i.iconSet()
	if i.isArticle {
		if i.article.Read {
			return ReadItemStyle.Render(withIcon(icons.Article, terminaltext.Safe(i.article.Title)))
		}
		marker := icons.Article
		if marker == "" {
			marker = icons.Unread
		}
		return UnreadItemStyle.Render(withIcon(marker, terminaltext.Safe(i.article.Title)))
	}

	return FeedTitleStyle.Render(withIcon(icons.Feed, terminaltext.Safe(i.feed.Title)))
}

func (i searchResultItem) iconSet() IconSet {
	if i.icons != nil {
		return *i.icons
	}
	return unicodeIcons
}

func (i searchResultItem) Description() string {
	if i.isArticle {
		desc := truncateEnd(terminaltext.Safe(i.article.Description), searchResultDescLength)

		// Show which feed this article belongs to
		feedName := "Unknown Feed"
		if i.feed != nil {
			feedName = i.feed.Title
			if feedName == "" {
				feedName = i.feed.URL
			}
		}

		timeStr := ""
		if !i.article.Published.IsZero() {
			timeStr = i.article.Published.Format("Jan 2")
		}

		return renderMuted(desc + " • from " + feedName + " • " + timeStr)
	}

	url := truncateMiddle(terminaltext.Safe(i.feed.URL), 80)
	return renderMuted(url)
}

func (i searchResultItem) FilterValue() string {
	if i.isArticle {
		return terminaltext.Safe(i.article.Title + " " + i.article.Description)
	}
	return terminaltext.Safe(i.feed.Title + " " + i.feed.Description)
}

type mediaItem struct {
	url       string
	icons     *IconSet
	mediaType media.Type
	index     int
	total     int
	// isArticle marks the synthetic "open article" entry that
	// openMediaList prepends so users can still reach the parent
	// article's canonical URL even when the article carries multiple
	// media URLs. The entry is not part of currentArticle.MediaURLs.
	isArticle bool
}

func (i mediaItem) Title() string {
	icons := unicodeIcons
	if i.icons != nil {
		icons = *i.icons
	}
	if i.isArticle {
		return withIcon(icons.Article, "Open article")
	}
	var typeStr string
	switch i.mediaType {
	case media.TypeVideo:
		typeStr = withIcon(icons.Video, "Video")
	case media.TypeImage:
		typeStr = withIcon(icons.Image, "Image")
	case media.TypeAudio:
		typeStr = withIcon(icons.Audio, "Audio")
	case media.TypePDF:
		typeStr = withIcon(icons.PDF, "PDF")
	default:
		typeStr = "Unknown"
	}
	return fmt.Sprintf("%s %d/%d", typeStr, i.index+1, i.total)
}

func (i mediaItem) Description() string {
	// Show truncated URL
	url := truncateMiddle(terminaltext.Safe(i.url), 80)
	return url
}

func (i mediaItem) FilterValue() string {
	return terminaltext.Safe(i.url)
}
