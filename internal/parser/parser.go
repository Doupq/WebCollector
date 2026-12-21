package parser

import (
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/PuerkitoBio/goquery"
)

// PageData 保存解析后的网页内容。
type PageData struct {
	URL          string            `json:"url"`
	Title        string            `json:"title"`
	Description  string            `json:"description"`
	Text         string            `json:"text"`
	Links        []string          `json:"links"`
	Images       []string          `json:"images"`
	Audios       []string          `json:"audios"`
	ImageDetails []ResourceContext `json:"imageDetails,omitempty"`
	AudioDetails []ResourceContext `json:"audioDetails,omitempty"`
}

// ResourceContext records the role and surrounding text of a media resource on its source page.
type ResourceContext struct {
	URL         string `json:"url"`
	Name        string `json:"name,omitempty"`
	Description string `json:"description,omitempty"`
	Alt         string `json:"alt,omitempty"`
	Title       string `json:"title,omitempty"`
	Caption     string `json:"caption,omitempty"`
	Context     string `json:"context,omitempty"`
	Area        string `json:"area,omitempty"`
	Section     string `json:"section,omitempty"`
	Element     string `json:"element,omitempty"`
	Position    int    `json:"position"`
}

// ParseHTML 解析 HTML 文档。
func ParseHTML(document string, pageURL string) (*PageData, error) {
	return ParseHTMLReader(strings.NewReader(document), pageURL)
}

// ParseHTMLReader 从 Reader 解析 HTML 文档。
func ParseHTMLReader(r io.Reader, pageURL string) (*PageData, error) {
	doc, err := goquery.NewDocumentFromReader(r)
	if err != nil {
		return nil, err
	}

	result := &PageData{
		URL: pageURL, Links: []string{}, Images: []string{}, Audios: []string{},
	}
	result.Title = strings.TrimSpace(doc.Find("title").First().Text())
	result.Description, _ = doc.Find(`meta[name="description"]`).First().Attr("content")
	result.Description = strings.TrimSpace(result.Description)

	// Respect the document's first <base href> when resolving relative links and media.
	// Keep result.URL as the original page URL; only the resolution base changes.
	if baseHref, exists := doc.Find("base[href]").First().Attr("href"); exists {
		if effectiveBase := resolveURL(pageURL, baseHref); effectiveBase != "" {
			pageURL = effectiveBase
		}
	}

	// 在移除脚本节点前扫描内嵌脚本，提取其中明确声明的音频 URL。
	doc.Find("script").Each(func(_ int, s *goquery.Selection) {
		source := s.Text()
		addEmbeddedAudioURLs(&result.Audios, pageURL, source)
		addStructuredMediaURLs(&result.Images, &result.Audios, pageURL, source)
	})

	// 收集内联 CSS，避免移除 style 节点后丢失背景图片。
	var cssContents []string
	doc.Find("[style]").Each(func(_ int, s *goquery.Selection) {
		if value, exists := s.Attr("style"); exists {
			cssContents = append(cssContents, value)
		}
	})
	doc.Find("style").Each(func(_ int, s *goquery.Selection) {
		cssContents = append(cssContents, s.Text())
	})

	// 提取链接、图片及音频资源。
	doc.Find("a[href]").Each(func(_ int, s *goquery.Selection) {
		if href, exists := s.Attr("href"); exists {
			if absolute := resolveURL(pageURL, href); absolute != "" {
				result.Links = appendUnique(result.Links, absolute)
				// 画廊链接通常指向原图，而 img/src 指向缩略图。
				if isLikelyImageURL(absolute) {
					addImageResourceURLs(&result.Images, pageURL, href)
				}
			}
		}
	})

	doc.Find("img, picture source").Each(func(_ int, s *goquery.Selection) {
		if isLikelyNonContentImage(s) {
			return
		}
		for _, attr := range imageResourceAttributes {
			if value, exists := s.Attr(attr); exists {
				addImageResourceURLs(&result.Images, pageURL, value)
			}
		}
		for _, attr := range imageSrcsetAttributes {
			if value, exists := s.Attr(attr); exists {
				addSrcsetURLs(&result.Images, pageURL, value)
			}
		}
	})

	doc.Find("meta").Each(func(_ int, s *goquery.Selection) {
		property, _ := s.Attr("property")
		name, _ := s.Attr("name")
		key := strings.ToLower(strings.TrimSpace(property))
		if key == "" {
			key = strings.ToLower(strings.TrimSpace(name))
		}
		itemProp, _ := s.Attr("itemprop")
		if key == "" {
			key = strings.ToLower(strings.TrimSpace(itemProp))
		}
		switch key {
		case "og:image", "og:image:url", "og:image:secure_url", "twitter:image", "twitter:image:src", "image", "thumbnail":
			if value, exists := s.Attr("content"); exists {
				addImageResourceURLs(&result.Images, pageURL, value)
			}
		case "og:audio", "og:audio:secure_url", "twitter:player:stream":
			if value, exists := s.Attr("content"); exists {
				addAudioURLList(&result.Audios, pageURL, value)
			}
		}
	})

	doc.Find("link[rel]").Each(func(_ int, s *goquery.Selection) {
		rel, _ := s.Attr("rel")
		as, _ := s.Attr("as")
		href, _ := s.Attr("href")
		tokens := strings.Fields(strings.ToLower(rel))
		if containsString(tokens, "image_src") {
			addImageResourceURLs(&result.Images, pageURL, href)
		}
		if !containsString(tokens, "preload") && !containsString(tokens, "prefetch") {
			return
		}
		switch strings.ToLower(strings.TrimSpace(as)) {
		case "image":
			addImageResourceURLs(&result.Images, pageURL, href)
			if value, exists := s.Attr("imagesrcset"); exists {
				addSrcsetURLs(&result.Images, pageURL, value)
			}
		case "audio":
			addAudioURLList(&result.Audios, pageURL, href)
		}
	})

	// 兼容常见播放器自定义属性，例如 data-audio、data-audio-src。
	doc.Find("*").Each(func(_ int, s *goquery.Selection) {
		for _, attr := range audioAttributes {
			if value, exists := s.Attr(attr); exists {
				addAudioAttributeURLs(&result.Audios, pageURL, value)
			}
		}
		// 通用懒加载属性仅在值明确带有受支持的音频扩展名时采集，
		// 避免把图片或普通文件误判为音频。
		for _, attr := range genericAudioResourceAttributes {
			if value, exists := s.Attr(attr); exists && audioURLPattern.MatchString(value) {
				addEmbeddedAudioURLs(&result.Audios, pageURL, value)
			}
		}
	})
	doc.Find("audio, audio source, source[type^='audio/']").Each(func(_ int, s *goquery.Selection) {
		for _, attr := range resourceAttributes {
			if value, exists := s.Attr(attr); exists {
				addAudioURLList(&result.Audios, pageURL, value)
			}
		}
	})
	doc.Find("video[poster]").Each(func(_ int, s *goquery.Selection) {
		if value, exists := s.Attr("poster"); exists {
			addImageResourceURLs(&result.Images, pageURL, value)
		}
	})
	doc.Find("embed[type^='audio/'][src], object[type^='audio/'][data]").Each(func(_ int, s *goquery.Selection) {
		attr := "src"
		if goquery.NodeName(s) == "object" {
			attr = "data"
		}
		if value, exists := s.Attr(attr); exists {
			addAudioURLList(&result.Audios, pageURL, value)
		}
	})

	for _, css := range cssContents {
		addCSSURLs(&result.Images, pageURL, css)
	}

	// Capture source-page context before boilerplate and script nodes are removed.
	result.ImageDetails, result.AudioDetails = extractResourceContexts(doc, pageURL, result.Images, result.Audios)

	// 正文提取前移除脚本、导航、页脚、侧栏及常见非正文区域。
	doc.Find("script, style, noscript, template, nav, aside, button, input, select, textarea, option, svg, canvas, iframe, dialog, form, [role='navigation'], [role='banner'], [role='complementary'], [role='contentinfo'], [role='search'], [aria-hidden='true'], [hidden], .navbar, .navigation, .menu, .sidebar, .cookie-banner, .modal, .popup, .player-controls, .audio-controls, .share-toolbar").Remove()
	// Keep semantic headers/footers that belong to an article; they often contain
	// the article title, author, publication date, or source information.
	doc.Find("header, footer").Each(func(_ int, s *goquery.Selection) {
		if !isInsideArticleContent(s) {
			s.Remove()
		}
	})
	doc.Find("body *").Each(func(_ int, s *goquery.Selection) {
		if isBoilerplateElement(s) {
			s.Remove()
		}
	})
	result.Text = extractMainText(doc)

	return result, nil
}

var resourceAttributes = []string{
	"src", "data-src", "data-original", "data-lazy-src", "data-url", "data-original-src",
}

var imageResourceAttributes = []string{
	"src", "data-src", "data-original", "data-lazy-src", "data-url", "data-original-src",
	"data-lazy", "data-lazyload", "data-img", "data-image", "data-fallback-src",
	"data-echo", "data-2x", "data-hi-res-src", "data-actualsrc", "data-defer-src",
}

var imageSrcsetAttributes = []string{
	"srcset", "data-srcset", "data-lazy-srcset", "data-original-srcset",
	"data-responsive", "data-responsive-srcset",
}

var audioAttributes = []string{
	"data-audio", "data-audio-src", "data-audio-url", "data-audio-file", "data-audio-source",
	"data-mp3", "data-sound", "data-sound-src", "data-track", "data-track-url",
	"data-voice", "data-voice-src", "data-player-src", "data-stream-url",
	"audio", "audio-src", "audio-url",
}

var genericAudioResourceAttributes = []string{
	"data-src", "data-original", "data-lazy-src", "data-url",
}
var audioURLPattern = regexp.MustCompile(`(?i)(?:https?:)?//[^"'\s<>,]*?\.(?:mp3|m4a|m4b|aac|wav|ogg|oga|opus|flac)(?:\?[^"'\s<>,]*)?|(?:\.\.?/|/)?[^"'\s<>,]*?\.(?:mp3|m4a|m4b|aac|wav|ogg|oga|opus|flac)(?:\?[^"'\s<>,]*)?`)
var audioConfigURLPattern = regexp.MustCompile(`(?i)["']?(?:audio(?:url|src|file|source)?|mp3|sound(?:url|src)?|track(?:url|src)?|stream(?:url|src)?|player(?:url|src))["']?\s*[:=]\s*["']([^"'<>\s]+)["']`)

func addEmbeddedAudioURLs(items *[]string, baseURL, source string) {
	source = strings.NewReplacer(
		"\\/", "/", "\\u0026", "&", "\\u003d", "=",
		"\\u002F", "/", "&amp;", "&", "\\u0026", "&",
	).Replace(source)
	for _, candidate := range audioURLPattern.FindAllString(source, -1) {
		candidate = strings.TrimRight(candidate, ".,;:)]}")
		candidate = strings.Trim(candidate, "`")
		if isBareAudioExtensionHost(candidate) {
			continue
		}
		addResourceURLs(items, baseURL, candidate)
	}
	// Explicit audio player configuration keys may point to extensionless endpoints.
	for _, match := range audioConfigURLPattern.FindAllStringSubmatch(source, -1) {
		if len(match) > 1 {
			addAudioURLList(items, baseURL, match[1])
		}
	}
}

func isBareAudioExtensionHost(rawURL string) bool {
	parsed, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || parsed.Path != "" || parsed.RawQuery != "" {
		return false
	}
	return audioExtensionHostPattern.MatchString(parsed.Hostname())
}

var audioExtensionHostPattern = regexp.MustCompile(`(?i)\.(?:mp3|m4a|m4b|aac|wav|ogg|oga|opus|flac)$`)
func hasUnsupportedURLScheme(rawURL string) bool {
	parsed, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return true
	}
	return parsed.Scheme != "" && parsed.Scheme != "http" && parsed.Scheme != "https"
}

func addAudioURLList(items *[]string, baseURL, value string) {
	value = strings.TrimSpace(value)
	if hasUnsupportedURLScheme(value) {
		return
	}
	// Some players store multiple tracks as a comma-separated attribute/config value.
	// Split before URL resolution so the list is never mistaken for one malformed URL.
	for _, candidate := range strings.Split(value, ",") {
		candidate = strings.TrimSpace(strings.TrimRight(candidate, ".,;:)]}"))
		if candidate == "" || isBareAudioExtensionHost(candidate) {
			continue
		}
		addResourceURLs(items, baseURL, candidate)
	}
}

func addAudioAttributeURLs(items *[]string, baseURL, value string) {
	value = strings.TrimSpace(value)
	if value == "" || hasUnsupportedURLScheme(value) {
		return
	}
	// Handle each track separately; a single attribute may mix file extensions and API endpoints.
	for _, candidate := range strings.Split(value, ",") {
		candidate = strings.TrimSpace(candidate)
		if candidate == "" {
			continue
		}
		if audioURLPattern.MatchString(candidate) {
			addEmbeddedAudioURLs(items, baseURL, candidate)
		} else {
			addAudioURLList(items, baseURL, candidate)
		}
	}
}

var mainContentSelectors = []string{
	"article", "main", "[role='main']", "[itemprop='articleBody']", "[data-testid='article-body']", "#main-content", "#content", "#article", "#article-body",
	".main-content", ".article-content", ".article-body", ".article__content", ".article-main", ".post-content", ".post-body", ".post__content", ".entry-content", ".story-body", ".story-content", ".content-body", ".markdown-body", ".prose",
}

var hiddenStylePattern = regexp.MustCompile(`(?i)(?:^|;)\s*(?:display\s*:\s*none|content-visibility\s*:\s*hidden)(?:\s*!important)?\s*(?:;|$)`)

var boilerplatePattern = regexp.MustCompile(`(?i)(^|[-_\s])(nav|navbar|navigation|menu|sidebar|side-bar|footer|header|breadcrumb|breadcrumbs|cookie|consent|popup|modal|ad|ads|ad-slot|ad-unit|advert|advertisement|promo|promotion|sponsor|sponsored|newsletter|subscribe|subscription|paywall|metered|membership|social-share|share-buttons|related|related-posts|related-articles?|related-stories?|popular-posts?|trending|most-read|latest-posts?|more-stories|recommend|recommended|recommendations?|comments?|disqus|outbrain|taboola)([-_\s]|$)`)

func elementIdentity(s *goquery.Selection) string {
	id, _ := s.Attr("id")
	className, _ := s.Attr("class")
	return strings.ToLower(strings.TrimSpace(id + " " + className))
}

func isBoilerplateElement(s *goquery.Selection) bool {
	if _, hidden := s.Attr("hidden"); hidden {
		return true
	}
	if style, exists := s.Attr("style"); exists && hiddenStylePattern.MatchString(style) {
		return true
	}
	if role, exists := s.Attr("role"); exists {
		switch strings.ToLower(strings.TrimSpace(role)) {
		case "banner", "navigation", "complementary", "contentinfo", "search":
			return true
		}
	}
	// Explicit ad and promotion data attributes are common on publisher pages.
	for _, attr := range []string{"data-ad", "data-ad-slot", "data-ad-unit", "data-advertisement", "data-sponsored", "data-promo", "data-recommendation"} {
		if _, exists := s.Attr(attr); exists {
			return true
		}
	}
	if (goquery.NodeName(s) == "header" || goquery.NodeName(s) == "footer") && isInsideArticleContent(s) {
		return false
	}

	// Publishers often use ordinary divs for article metadata instead of
	// semantic <header>/<footer> elements. Preserve these article-scoped blocks
	// before applying the broad site-header/site-footer boilerplate pattern.
	identity := elementIdentity(s)
	if isInsideArticleContent(s) && articleMetadataPattern.MatchString(identity) {
		return false
	}

	// Common publishing platforms expose boilerplate labels through test IDs
	// and accessible names, not only CSS classes or element IDs.
	for _, attr := range []string{"id", "class", "data-testid", "aria-label"} {
		if value, exists := s.Attr(attr); exists && boilerplatePattern.MatchString(value) {
			return true
		}
	}
	return false
}

var articleMetadataPattern = regexp.MustCompile(`(?i)(^|[-_\s])(article|post|story|entry)[-_]?(header|footer)([-_\s]|$)`)

func isInsideArticleContent(s *goquery.Selection) bool {
	// A generic <main> region may contain site-level footer content. Preserve
	// semantic headers and footers only inside article-specific containers.
	const articleContainerSelectors = "article, [itemprop='articleBody'], [data-testid='article-body'], #main-content, #content, #article, #article-body, .main-content, .article-content, .article-body, .article__content, .article-main, .post-content, .post-body, .post__content, .entry-content, .story-body, .story-content, .content-body, .markdown-body, .prose"
	return s.Parents().Filter(articleContainerSelectors).Length() > 0
}

func selectMainContent(doc *goquery.Document) *goquery.Selection {
	var best *goquery.Selection
	bestScore := -1
	for _, selector := range mainContentSelectors {
		doc.Find(selector).Each(func(_ int, candidate *goquery.Selection) {
			score := scoreContentCandidate(candidate)
			if score > bestScore {
				bestScore = score
				best = candidate
			}
		})
	}
	if best != nil && bestScore > 0 {
		return best
	}
	return doc.Find("body").First()
}


func scoreContentCandidate(candidate *goquery.Selection) int {
	text := normalizeText(candidate.Text())
	textLength := len([]rune(text))
	if textLength == 0 { return -1 }

	linkLength := len([]rune(normalizeText(candidate.Find("a").Text())))
	paragraphLength := 0
	candidate.Find("p").Each(func(_ int, paragraph *goquery.Selection) {
		paragraphLength += len([]rune(normalizeText(paragraph.Text())))
	})
	score := textLength
	score += candidate.Find("p").Length() * 60
	score += candidate.Find("h1, h2, h3, h4, h5, h6").Length() * 100
	score += candidate.Find("li").Length() * 25
	score += candidate.Find("pre, table").Length() * 60
	score += paragraphLength / 4

	if linkLength > 0 {
		linkRatio := float64(linkLength) / float64(textLength)
		if linkRatio > 0.25 { score -= int(float64(textLength) * (linkRatio - 0.25)) }
		if linkRatio > 0.75 { score -= textLength / 2 }
	}

	// Prefer dedicated article containers over a broad <main> wrapper. A page's
	// main region can also contain featured stories, recommendation feeds, and
	// other substantial text that would otherwise outweigh the actual article.
	tag := goquery.NodeName(candidate)
	switch tag {
	case "article":
		score += 2200
	case "main":
		score += 500
	}
	if role, _ := candidate.Attr("role"); strings.EqualFold(role, "main") {
		score += 450
	}
	if itemProp, _ := candidate.Attr("itemprop"); strings.EqualFold(itemProp, "articleBody") {
		score += 1800
	}
	if testID, _ := candidate.Attr("data-testid"); strings.EqualFold(testID, "article-body") {
		score += 1800
	}
	identity := elementIdentity(candidate)
	switch {
	case strings.Contains(identity, "article"),
		strings.Contains(identity, "post-body"),
		strings.Contains(identity, "post-content"),
		strings.Contains(identity, "entry-content"),
		strings.Contains(identity, "markdown-body"),
		strings.Contains(identity, "story-body"),
		strings.Contains(identity, "story-content"),
		strings.Contains(identity, "content-body"),
		strings.Contains(identity, "prose"):
		score += 1800
	case strings.Contains(identity, "content"):
		score += 300
	}
	if textLength < 80 {
		score -= 150
	}
	return score
}

func extractMainText(doc *goquery.Document) string {
	root := selectMainContent(doc)
	if root.Length() == 0 {
		return ""
	}

	var blocks []string
	root.Find("h1, h2, h3, h4, h5, h6, p, li, blockquote, pre, table, figcaption, dt, dd").Each(func(_ int, node *goquery.Selection) {
		tag := goquery.NodeName(node)
		if tag == "li" && node.Parents().Filter("li").Length() > 0 { return }
		if tag == "p" && node.Parents().Filter("li, figcaption, dt, dd").Length() > 0 { return }
		// A blockquote is emitted as one block; don't emit its nested paragraphs
		// and headings again as independent article blocks.
		if tag != "blockquote" && node.Parents().Filter("blockquote").Length() > 0 { return }
		if tag != "table" && node.Parents().Filter("table").Length() > 0 { return }

		var block string
		switch tag {
		case "h1", "h2", "h3", "h4", "h5", "h6":
			text := normalizeText(node.Text())
			if text == "" { return }
			block = strings.Repeat("#", int(tag[1]-48)) + " " + text
		case "p":
			block = normalizeText(node.Text())
		case "li":
			block = renderListItem(node)
		case "blockquote":
			text := normalizeText(node.Text())
			if text != "" { block = "> " + strings.ReplaceAll(text, "\n", "\n> ") }
		case "pre":
			block = renderCodeBlock(node)
		case "table":
			block = renderMarkdownTable(node)
		case "figcaption":
			text := normalizeText(node.Text())
			if text != "" { block = "*Caption: " + text + "*" }
		case "dt":
			text := normalizeText(node.Text())
			if text != "" { block = "**" + text + "**" }
		case "dd":
			text := normalizeText(node.Text())
			if text != "" { block = ": " + text }
		}
		if block != "" { blocks = append(blocks, block) }
	})
	if len(blocks) > 0 { return strings.Join(blocks, "\n\n") }
	return normalizeText(root.Text())
}


func renderListItem(item *goquery.Selection) string {
	return renderListItemAtDepth(item, 0)
}

func renderListItemAtDepth(item *goquery.Selection, depth int) string {
	clone := item.Clone()
	// Nested lists can be wrapped in div/section elements, not only direct
	// children of <li>. Remove all descendants before rendering the parent text.
	clone.Find("ul, ol").Remove()
	text := normalizeText(clone.Text())
	var lines []string
	if text != "" {
		marker := "- "
		if goquery.NodeName(item.Parent()) == "ol" {
			marker = orderedListMarker(item)
		}
		lines = append(lines, strings.Repeat("  ", depth)+marker+text)
	}

	// Render only list containers whose nearest owning <li> is this item.
	// This avoids rendering deeper descendants twice during recursion.
	item.Find("ul, ol").Each(func(_ int, list *goquery.Selection) {
		owner := list.ParentsFiltered("li").First()
		if owner.Length() == 0 || owner.Get(0) != item.Get(0) {
			return
		}
		list.ChildrenFiltered("li").Each(func(_ int, child *goquery.Selection) {
			rendered := renderListItemAtDepth(child, depth+1)
			if rendered != "" {
				lines = append(lines, rendered)
			}
		})
	})
	return strings.Join(lines, "\n")
}

func orderedListMarker(item *goquery.Selection) string {
	parent := item.Parent()
	step := 1
	if _, reversed := parent.Attr("reversed"); reversed {
		step = -1
	}

	marker := 1
	if start, exists := parent.Attr("start"); exists {
		if parsed, err := strconv.Atoi(strings.TrimSpace(start)); err == nil {
			marker = parsed
		}
	} else if step < 0 {
		marker = parent.ChildrenFiltered("li").Length()
	}

	parent.ChildrenFiltered("li").EachWithBreak(func(_ int, sibling *goquery.Selection) bool {
		if value, exists := sibling.Attr("value"); exists {
			if parsed, err := strconv.Atoi(strings.TrimSpace(value)); err == nil {
				marker = parsed
			}
		}
		if sibling.Get(0) == item.Get(0) {
			return false
		}
		marker += step
		return true
	})
	return fmt.Sprintf("%d. ", marker)
}

func renderCodeBlock(pre *goquery.Selection) string {
	code := pre.Find("code").First()
	content := pre.Text()
	if code.Length() > 0 { content = code.Text() }
	content = strings.Trim(content, "\n")
	if strings.TrimSpace(content) == "" { return "" }
	language := ""
	if code.Length() > 0 {
		className, _ := code.Attr("class")
		for _, token := range strings.Fields(className) {
			if strings.HasPrefix(token, "language-") {
				language = strings.TrimPrefix(token, "language-")
				break			}
		}
	}
	fenceLength := 3
	longestTildeRun := 0
	currentTildeRun := 0
	for _, character := range content {
		if character == '~' {
			currentTildeRun++
			if currentTildeRun > longestTildeRun {
				longestTildeRun = currentTildeRun
			}
		} else {
			currentTildeRun = 0
		}
	}
	if longestTildeRun >= fenceLength {
		fenceLength = longestTildeRun + 1
	}
	fence := strings.Repeat("~", fenceLength)
	return fence + language + "\n" + content + "\n" + fence
}

func renderMarkdownTable(table *goquery.Selection) string {
	// Markdown tables cannot express merged cells. Expand colspan/rowspan into a
	// rectangular grid, keeping the cell text in the first covered column and
	// leaving the remaining covered positions blank.
	var rows [][]string
	rowspans := make(map[int]int)

	table.Find("tr").Each(func(_ int, row *goquery.Selection) {
		// Ignore rows belonging to a nested table.
		nearestTable := row.ParentsFiltered("table").First()
		if nearestTable.Length() == 0 || nearestTable.Get(0) != table.Get(0) {
			return
		}

		grid := make([]string, 0)
		occupied := make(map[int]bool)
		for column, remaining := range rowspans {
			if remaining > 0 {
				occupied[column] = true
				for len(grid) <= column {
					grid = append(grid, "")
				}
				rowspans[column] = remaining - 1
			}
		}

		column := 0
		row.Children().Each(func(_ int, cell *goquery.Selection) {
			tag := goquery.NodeName(cell)
			if tag != "td" && tag != "th" {
				return
			}
			for occupied[column] {
				column++
			}

			value := strings.ReplaceAll(normalizeText(cell.Text()), "|", "\\|")
			colspan := positiveSpan(cell, "colspan")
			rowspan := positiveSpan(cell, "rowspan")
			for offset := 0; offset < colspan; offset++ {
				current := column + offset
				for len(grid) <= current {
					grid = append(grid, "")
				}
				occupied[current] = true
				if offset == 0 {
					grid[current] = value
				}
				if rowspan > 1 {
					rowspans[current] = rowspan - 1
				}
			}
			column += colspan
		})

		if len(grid) > 0 {
			rows = append(rows, grid)
		}
	})

	if len(rows) == 0 {
		return ""
	}
	width := 0
	for _, row := range rows {
		if len(row) > width {
			width = len(row)
		}
	}
	var lines []string
	for index, row := range rows {
		for len(row) < width {
			row = append(row, "")
		}
		lines = append(lines, "| "+strings.Join(row, " | ")+" |")
		// Markdown has one header separator. Additional HTML header rows are
		// retained as ordinary rows rather than discarded.
		if index == 0 {
			separators := make([]string, width)
			for column := range separators {
				separators[column] = "---"
			}
			lines = append(lines, "| "+strings.Join(separators, " | ")+" |")
		}
	}
	return strings.Join(lines, "\n")
}

func positiveSpan(cell *goquery.Selection, attribute string) int {
	value, exists := cell.Attr(attribute)
	if !exists {
		return 1
	}
	var span int
	if _, err := fmt.Sscanf(strings.TrimSpace(value), "%d", &span); err != nil || span < 1 {
		return 1
	}
	return span
}

func addResourceURLs(items *[]string, baseURL, rawURL string) {
	rawURL = strings.TrimSpace(rawURL)
	if rawURL == "" {
		return
	}
	if absolute := resolveURL(baseURL, rawURL); absolute != "" {
		absolute = normalizeMediaURL(absolute)
		*items = appendUnique(*items, absolute)
	}
}

// normalizeMediaURL canonicalizes only URL components that do not change the
// requested resource. Query strings and path casing are intentionally preserved.
func normalizeMediaURL(rawURL string) string {
	parsed, err := url.Parse(rawURL)
	if err != nil {
		return rawURL
	}

	parsed.Scheme = strings.ToLower(parsed.Scheme)
	hostname := strings.ToLower(parsed.Hostname())
	if hostname == "" {
		return rawURL
	}

	port := parsed.Port()
	if (parsed.Scheme == "http" && port == "80") || (parsed.Scheme == "https" && port == "443") {
		port = ""
	}
	host := hostname
	if port != "" {
		host = net.JoinHostPort(hostname, port)
	} else if strings.Contains(hostname, ":") {
		host = "[" + hostname + "]"
	}
	if parsed.User != nil {
		host = parsed.User.String() + "@" + host
	}
	parsed.Host = host

	// Fragments are client-side identifiers and are never sent in HTTP requests.
	parsed.Fragment = ""
	parsed.RawFragment = ""
	return parsed.String()
}

func addImageResourceURLs(items *[]string, baseURL, rawURL string) {
	if isLikelyTrackingImageURL(rawURL) {
		return
	}
	addResourceURLs(items, baseURL, rawURL)
}

func isLikelyNonContentImage(s *goquery.Selection) bool {
	width, widthOK := positiveHTMLDimension(s, "width")
	height, heightOK := positiveHTMLDimension(s, "height")
	if widthOK && heightOK && width <= 1 && height <= 1 {
		return true
	}
	return false
}

func positiveHTMLDimension(s *goquery.Selection, attr string) (int, bool) {
	value, exists := s.Attr(attr)
	if !exists {
		return 0, false
	}
	var dimension int
	if _, err := fmt.Sscanf(strings.TrimSpace(value), "%d", &dimension); err != nil || dimension <= 0 {
		return 0, false
	}
	return dimension, true
}

var trackingImagePattern = regexp.MustCompile(`(?i)(?:^|/)(?:pixel|tracking|tracker|beacon|spacer|blank|1x1)(?:[-_.](?:tracking|tracker|beacon|pixel|[0-9]+x[0-9]+))*\.(?:avif|bmp|gif|png|jpe?g|svg|webp)(?:$|\?)`)
var trackingEndpointPattern = regexp.MustCompile(`(?i)(?:^|/)(?:pixel|tracking|tracker|beacon|spacer|blank|1x1)$`)
var placeholderImagePattern = regexp.MustCompile(`(?i)(?:^|/)placeholder(?:[-_.][^/]*)?\.(?:avif|bmp|gif|png|jpe?g|svg|webp)(?:$|\?)`)
var imageFileExtensionPattern = regexp.MustCompile(`(?i)\.(?:avif|bmp|gif|jpe?g|png|svg|webp)(?:$|[?#])`)

func isLikelyImageURL(rawURL string) bool {
	parsed, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return false
	}
	return imageFileExtensionPattern.MatchString(parsed.Path)
}

func isLikelyTrackingImageURL(rawURL string) bool {
	rawURL = strings.TrimSpace(rawURL)
	if rawURL == "" || strings.HasPrefix(strings.ToLower(rawURL), "data:") {
		return true
	}
	parsed, err := url.Parse(rawURL)
	if err != nil {
		return false
	}
	path := strings.ToLower(parsed.Path)
	return trackingImagePattern.MatchString(path) || trackingEndpointPattern.MatchString(path) || placeholderImagePattern.MatchString(path)
}

var cssURLPattern = regexp.MustCompile(`(?i)url\(\s*(?:"([^"]*)"|'([^']*)'|([^)]*))\s*\)`)

func addCSSURLs(items *[]string, baseURL, css string) {
	for _, match := range cssURLPattern.FindAllStringSubmatch(css, -1) {
		value := ""
		for _, group := range match[1:] {
			if group != "" {
				value = group
				break
			}
		}
		addImageResourceURLs(items, baseURL, strings.TrimSpace(value))
	}
}

func addSrcsetURLs(items *[]string, baseURL, srcset string) {
	for _, candidate := range splitSrcsetCandidates(srcset) {
		fields := strings.Fields(strings.TrimSpace(candidate))
		if len(fields) > 0 {
			addImageResourceURLs(items, baseURL, fields[0])
		}
	}
}

// splitSrcsetCandidates follows the srcset token boundaries: a URL token ends
// at whitespace, while a comma after its optional descriptor ends the candidate.
// This is important for data URLs, whose payload may itself contain commas.
func splitSrcsetCandidates(srcset string) []string {
	var candidates []string
	for i := 0; i < len(srcset); {
		// Skip separators and whitespace between candidates.
		for i < len(srcset) && (srcset[i] == ',' || srcset[i] == ' ' || srcset[i] == '\t' || srcset[i] == '\n' || srcset[i] == '\r' || srcset[i] == '\f') {
			i++
		}
		if i >= len(srcset) {
			break
		}

		urlStart := i
		isDataURL := strings.HasPrefix(strings.ToLower(srcset[i:]), "data:")
		for i < len(srcset) && srcset[i] != ' ' && srcset[i] != '\t' && srcset[i] != '\n' && srcset[i] != '\r' && srcset[i] != '\f' {
			if !isDataURL && srcset[i] == ',' {
				break
			}
			i++
		}
		urlToken := srcset[urlStart:i]
		if urlToken == "" {
			continue
		}

		// Read the descriptor (for example, 1x or 800w) through the next
		// candidate separator. Commas inside the URL token remain untouched.
		descriptorStart := i
		for i < len(srcset) && srcset[i] != ',' {
			i++
		}
		descriptor := strings.TrimSpace(srcset[descriptorStart:i])
		candidate := urlToken
		if descriptor != "" {
			candidate += " " + descriptor
		}
		candidates = append(candidates, candidate)

		if i < len(srcset) && srcset[i] == ',' {
			i++
		}
	}
	return candidates
}

func containsString(items []string, target string) bool {
	for _, item := range items {
		if item == target {
			return true
		}
	}
	return false
}

var playerControlLabelPattern = regexp.MustCompile(`(?i)^play\s+from\s+sentence\s*\d+\s*`)

func normalizeText(value string) string {
	value = strings.Join(strings.Fields(value), " ")
	value = playerControlLabelPattern.ReplaceAllString(value, "")
	return strings.TrimSpace(value)
}

func resolveURL(baseURL, rawURL string) string {
	rawURL = strings.TrimSpace(rawURL)
	if rawURL == "" {
		return ""
	}
	ref, err := url.Parse(rawURL)
	if err != nil || (ref.Scheme != "" && ref.Scheme != "http" && ref.Scheme != "https") {
		return ""
	}
	if baseURL == "" {
		if ref.IsAbs() {
			return ref.String()
		}
		return ""
	}
	base, err := url.Parse(baseURL)
	if err != nil || !base.IsAbs() || (base.Scheme != "http" && base.Scheme != "https") {
		return ""
	}
	resolved := base.ResolveReference(ref)
	if resolved.Scheme != "http" && resolved.Scheme != "https" {
		return ""
	}
	return resolved.String()
}

func appendUnique(items []string, value string) []string {
	for _, item := range items {		if item == value {
			return items
		}
	}
	return append(items, value)
}



var resourceContextLabelPattern = regexp.MustCompile("(?i)(player|audio|track|episode|gallery|photo|image|media|caption)")

// extractResourceContexts enriches the discovered URL lists without changing their order or contents.
func extractResourceContexts(doc *goquery.Document, baseURL string, images, audios []string) ([]ResourceContext, []ResourceContext) {
	imageByURL := make(map[string]*ResourceContext, len(images))
	audioByURL := make(map[string]*ResourceContext, len(audios))
	imageDetails := make([]ResourceContext, len(images))
	audioDetails := make([]ResourceContext, len(audios))
	for i, resourceURL := range images {
		detail := ResourceContext{URL: resourceURL, Position: i + 1}
		imageDetails[i] = detail
		copy := detail
		imageByURL[resourceURL] = &copy
	}
	for i, resourceURL := range audios {
		detail := ResourceContext{URL: resourceURL, Position: i + 1}
		audioDetails[i] = detail
		copy := detail
		audioByURL[resourceURL] = &copy
	}

	doc.Find("script").Each(func(_ int, script *goquery.Selection) {
		var structured any
		if err := json.Unmarshal([]byte(strings.TrimSpace(script.Text())), &structured); err == nil {
			walkStructuredResourceContext(structured, "", baseURL, imageByURL, audioByURL)
		}
	})

	var metaTitle, metaDescription, metaImageAlt string
	doc.Find("meta").Each(func(_ int, meta *goquery.Selection) {
		property, _ := meta.Attr("property")
		name, _ := meta.Attr("name")
		itemProp, _ := meta.Attr("itemprop")
		key := strings.ToLower(strings.TrimSpace(property))
		if key == "" { key = strings.ToLower(strings.TrimSpace(name)) }
		if key == "" { key = strings.ToLower(strings.TrimSpace(itemProp)) }
		value, _ := meta.Attr("content")
		value = strings.TrimSpace(value)
		switch key {
		case "og:title", "twitter:title":
			if metaTitle == "" { metaTitle = value }
		case "og:description", "twitter:description", "description":
			if metaDescription == "" { metaDescription = value }
		case "og:image:alt", "twitter:image:alt":
			if metaImageAlt == "" { metaImageAlt = value }
		}
	})
	doc.Find("meta").Each(func(_ int, meta *goquery.Selection) {
		property, _ := meta.Attr("property")
		name, _ := meta.Attr("name")
		itemProp, _ := meta.Attr("itemprop")
		key := strings.ToLower(strings.TrimSpace(property))
		if key == "" { key = strings.ToLower(strings.TrimSpace(name)) }
		if key == "" { key = strings.ToLower(strings.TrimSpace(itemProp)) }
		switch key {
		case "og:image", "og:image:url", "og:image:secure_url", "twitter:image", "twitter:image:src", "image", "thumbnail":
			value, _ := meta.Attr("content")
			if target := imageByURL[normalizeResolvedURL(baseURL, value)]; target != nil {
				if target.Name == "" { target.Name = metaTitle }
				if target.Description == "" { target.Description = metaDescription }
				if target.Alt == "" { target.Alt = metaImageAlt }
				if target.Area == "" { target.Area = "meta" }
				if target.Element == "" { target.Element = "meta" }
			}
		}
	})

	doc.Find("img, picture source").Each(func(_ int, node *goquery.Selection) {
		if isLikelyNonContentImage(node) {
			return
		}
		detail := resourceContextFromNode(node, "image")
		if goquery.NodeName(node) == "source" {
			if image := node.Parent().Find("img").First(); image.Length() > 0 {
				mergeResourceContext(&detail, resourceContextFromNode(image, "image"))
			}
		}
		for _, resourceURL := range imageURLsFromNode(node, baseURL) {
			if target := imageByURL[resourceURL]; target != nil {
				mergeResourceContext(target, detail)
			}
		}
	})

	doc.Find("a[href]").Each(func(_ int, node *goquery.Selection) {
		href, exists := node.Attr("href")
		if !exists {
			return
		}
		resourceURL := normalizeResolvedURL(baseURL, href)
		if target := imageByURL[resourceURL]; target != nil {
			detail := resourceContextFromNode(node, "image")
			if image := node.Find("img").First(); image.Length() > 0 {
				mergeResourceContext(&detail, resourceContextFromNode(image, "image"))
			}
			mergeResourceContext(target, detail)
		}
	})

	doc.Find("video[poster]").Each(func(_ int, node *goquery.Selection) {
		poster, _ := node.Attr("poster")
		if target := imageByURL[normalizeResolvedURL(baseURL, poster)]; target != nil {
			mergeResourceContext(target, resourceContextFromNode(node, "image"))
		}
	})

	doc.Find("[style]").Each(func(_ int, node *goquery.Selection) {
		style, _ := node.Attr("style")
		detail := resourceContextFromNode(node, "image")
		for _, resourceURL := range imageURLsFromCSS(style, baseURL) {
			if target := imageByURL[resourceURL]; target != nil {
				mergeResourceContext(target, detail)
			}
		}
	})

	doc.Find("*").Each(func(_ int, node *goquery.Selection) {
		resourceURLs := audioURLsFromNode(node, baseURL)
		if len(resourceURLs) == 0 {
			return
		}
		detail := resourceContextFromNode(node, "audio")
		for _, resourceURL := range resourceURLs {
			if target := audioByURL[resourceURL]; target != nil {
				mergeResourceContext(target, detail)
			}
		}
	})

	for i := range imageDetails {
		if target := imageByURL[imageDetails[i].URL]; target != nil {
			imageDetails[i] = *target
		}
	}
	for i := range audioDetails {
		if target := audioByURL[audioDetails[i].URL]; target != nil {
			audioDetails[i] = *target
		}
	}
	return imageDetails, audioDetails
}

func imageURLsFromNode(node *goquery.Selection, baseURL string) []string {
	var urls []string
	for _, attr := range imageResourceAttributes {
		if value, exists := node.Attr(attr); exists {
			for _, candidate := range strings.Fields(value) {
				resolved := normalizeResolvedURL(baseURL, candidate)
				if resolved != "" && !isLikelyTrackingImageURL(candidate) {
					urls = appendUnique(urls, resolved)
				}
			}
		}
	}
	for _, attr := range imageSrcsetAttributes {
		if value, exists := node.Attr(attr); exists {
			for _, candidate := range splitSrcsetCandidates(value) {
				fields := strings.Fields(strings.TrimSpace(candidate))
				if len(fields) == 0 {
					continue
				}
				resolved := normalizeResolvedURL(baseURL, fields[0])
				if resolved != "" && !isLikelyTrackingImageURL(fields[0]) {
					urls = appendUnique(urls, resolved)
				}
			}
		}
	}
	return urls
}

func audioURLsFromNode(node *goquery.Selection, baseURL string) []string {
	var urls []string
	for _, attr := range audioAttributes {
		if value, exists := node.Attr(attr); exists {
			addAudioAttributeURLs(&urls, baseURL, value)
		}
	}
	for _, attr := range genericAudioResourceAttributes {
		if value, exists := node.Attr(attr); exists && audioURLPattern.MatchString(value) {
			addEmbeddedAudioURLs(&urls, baseURL, value)
		}
	}
	tag := goquery.NodeName(node)
	if tag == "audio" || tag == "source" {
		for _, attr := range resourceAttributes {
			if value, exists := node.Attr(attr); exists {
				addAudioURLList(&urls, baseURL, value)
			}
		}
	}
	return urls
}

func normalizeResolvedURL(baseURL, rawURL string) string {
	resolved := resolveURL(baseURL, rawURL)
	if resolved == "" {
		return ""
	}
	return normalizeMediaURL(resolved)
}

func resourceContextFromNode(node *goquery.Selection, kind string) ResourceContext {
	detail := ResourceContext{Element: goquery.NodeName(node)}
	detail.Alt, _ = node.Attr("alt")
	detail.Title, _ = node.Attr("title")
	if detail.Element == "a" {
		detail.Name = firstNonEmptyAttribute(node, "data-title", "data-name", "aria-label")
	} else {
		detail.Name = firstNonEmptyAttribute(node, "data-title", "data-name", "title", "aria-label", "alt")
	}
	detail.Description = firstNonEmptyAttribute(node, "data-description", "data-summary", "data-caption", "data-tippy-content", "data-tooltip", "aria-description")
	detail.Caption = strings.TrimSpace(node.Closest("figure").Find("figcaption").First().Text())
	if detail.Caption == "" {
		detail.Caption = strings.TrimSpace(node.Parent().Find(".caption, .image-caption, .audio-caption").First().Text())
	}
	if detail.Description == "" {
		detail.Description = detail.Caption
	}

	parent := resourceContextParent(node)
	if parent.Length() > 0 {
		parentName := firstNonEmptyAttribute(parent, "data-title", "data-name", "title", "aria-label")
		if kind == "audio" && parentName != "" {
			detail.Name = parentName
		} else if detail.Name == "" {
			detail.Name = parentName
		}
		if detail.Description == "" {
			detail.Description = firstNonEmptyAttribute(parent, "data-description", "data-summary", "data-caption")
		}
		detail.Context = truncateResourceText(normalizeText(parent.Text()), 320)
		detail.Area = resourceArea(parent)
		detail.Section = resourceSection(node, parent)
	}
	return detail
}

func firstNonEmptyAttribute(node *goquery.Selection, attrs ...string) string {
	for _, attr := range attrs {
		if value, exists := node.Attr(attr); exists {			if value = strings.TrimSpace(value); value != "" {
				return value
			}
		}
	}
	return ""
}

func resourceContextParent(node *goquery.Selection) *goquery.Selection {
	var fallback *goquery.Selection
	node.Parents().EachWithBreak(func(_ int, parent *goquery.Selection) bool {
		if fallback == nil {
			fallback = parent
		}
		tag := goquery.NodeName(parent)
		id, _ := parent.Attr("id")
		className, _ := parent.Attr("class")
		identity := strings.ToLower(id + " " + className)
		if tag == "figure" || resourceContextLabelPattern.MatchString(identity) ||
			tag == "section" || tag == "article" || tag == "main" {
			fallback = parent
			return false
		}
		return true
	})
	if fallback == nil {
		return node.Parent()
	}
	return fallback
}

func resourceArea(parent *goquery.Selection) string {
	if parent.Length() == 0 {
		return ""
	}
	tag := goquery.NodeName(parent)
	if tag == "figure" {
		return "figure"
	}
	id, _ := parent.Attr("id")
	className, _ := parent.Attr("class")
	identity := strings.ToLower(id + " " + className)
	switch {
	case strings.Contains(identity, "player") || strings.Contains(identity, "audio") || strings.Contains(identity, "track"):
		return "audio-player"
	case strings.Contains(identity, "gallery") || strings.Contains(identity, "photo") || strings.Contains(identity, "image"):
		return "gallery"
	case tag == "section":
		return "section"
	case tag == "article":
		return "article"
	case tag == "main":
		return "main"
	default:
		return "container"
	}
}

func resourceSection(node, parent *goquery.Selection) string {
	if parent.Length() == 0 {
		return ""
	}
	section := parent.Closest("section, article, main")
	if section.Length() == 0 {
		return ""
	}
	target := node.Get(0)
	heading := ""
	section.Find("*").EachWithBreak(func(_ int, candidate *goquery.Selection) bool {
		if candidate.Get(0) == target {
			return false
		}
		insideResourceContainer := false
		candidate.Parents().EachWithBreak(func(_ int, ancestor *goquery.Selection) bool {
			if ancestor.Get(0) == parent.Get(0) {
				insideResourceContainer = true
				return false
			}
			return true
		})
		if insideResourceContainer {
			return true
		}
		switch goquery.NodeName(candidate) {
		case "h1", "h2", "h3", "h4", "h5", "h6":
			if text := normalizeText(candidate.Text()); text != "" {
				heading = text
			}
		}
		return true
	})
	if heading == "" {
		heading = normalizeText(section.Find("h1, h2, h3, h4, h5, h6").First().Text())
	}
	return truncateResourceText(heading, 120)
}

func truncateResourceText(value string, limit int) string {
	runes := []rune(strings.TrimSpace(value))
	if len(runes) <= limit {
		return string(runes)
	}
	return string(runes[:limit]) + "…"
}

func mergeResourceContext(target *ResourceContext, incoming ResourceContext) {
	if target == nil {
		return
	}
	if target.Name == "" { target.Name = incoming.Name }
	if target.Description == "" { target.Description = incoming.Description }
	if target.Alt == "" { target.Alt = incoming.Alt }
	if target.Title == "" { target.Title = incoming.Title }
	if target.Caption == "" { target.Caption = incoming.Caption }
	if target.Context == "" { target.Context = incoming.Context }
	if target.Area == "" { target.Area = incoming.Area }
	if target.Section == "" { target.Section = incoming.Section }
	if target.Element == "" { target.Element = incoming.Element }
}


// addStructuredMediaURLs reads JSON-LD and JSON player data using media-specific keys only.
func addStructuredMediaURLs(images, audios *[]string, baseURL, source string) {
	var payload any
	if err := json.Unmarshal([]byte(strings.TrimSpace(source)), &payload); err != nil {
		return
	}
	walkStructuredMedia(payload, "", images, audios, baseURL)
}

func walkStructuredMedia(value any, inheritedKind string, images, audios *[]string, baseURL string) {
	switch item := value.(type) {
	case []any:
		for _, child := range item {
			walkStructuredMedia(child, inheritedKind, images, audios, baseURL)
		}
	case map[string]any:
		kind := inheritedKind
		if typeValue, ok := item["@type"]; ok {
			typeName := strings.ToLower(fmt.Sprint(typeValue))
			switch {
			case strings.Contains(typeName, "imageobject"):
				kind = "image"
			case strings.Contains(typeName, "audioobject"):
				kind = "audio"
			}
		}
		keys := make([]string, 0, len(item))
		for key := range item {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		for _, key := range keys {
			child := item[key]
			switch strings.ToLower(key) {
			case "@type", "type":
				continue
			case "image", "images", "thumbnail", "thumbnailurl", "thumbnail_url", "poster", "cover", "artwork":
				if images != nil {
					walkStructuredMedia(child, "image", images, audios, baseURL)
				}
			case "audio", "audiourl", "audio_url", "audiofile", "audio_file", "streamurl", "stream_url":
				if audios != nil {
					walkStructuredMedia(child, "audio", images, audios, baseURL)
				}
			case "contenturl", "content_url", "url":
				if kind == "image" && images != nil {
					addStructuredImageValue(images, baseURL, child)
				} else if kind == "audio" && audios != nil {
					addStructuredAudioValue(audios, baseURL, child)
				} else if _, ok := child.(map[string]any); ok {
					walkStructuredMedia(child, kind, images, audios, baseURL)
				} else if _, ok := child.([]any); ok {
					walkStructuredMedia(child, kind, images, audios, baseURL)
				}
			default:
				switch child.(type) {
				case map[string]any, []any:
					walkStructuredMedia(child, kind, images, audios, baseURL)
				}
			}
		}
	case string:
		switch inheritedKind {
		case "image":
			if images != nil {
				addImageResourceURLs(images, baseURL, item)
			}
		case "audio":
			if audios != nil {
				addAudioURLList(audios, baseURL, item)
			}
		}
	}
}

func addStructuredImageValue(images *[]string, baseURL string, value any) {
	if images == nil {
		return
	}
	switch item := value.(type) {
	case string:
		addImageResourceURLs(images, baseURL, item)
	case []any:
		for _, child := range item {
			addStructuredImageValue(images, baseURL, child)
		}
	case map[string]any:
		walkStructuredMedia(item, "image", images, nil, baseURL)
	}
}

func addStructuredAudioValue(audios *[]string, baseURL string, value any) {
	if audios == nil {
		return
	}
	switch item := value.(type) {
	case string:
		addAudioURLList(audios, baseURL, item)
	case []any:
		for _, child := range item {
			addStructuredAudioValue(audios, baseURL, child)
		}
	case map[string]any:
		walkStructuredMedia(item, "audio", nil, audios, baseURL)
	}
}


func imageURLsFromCSS(css, baseURL string) []string {
	var urls []string
	for _, match := range cssURLPattern.FindAllStringSubmatch(css, -1) {
		value := ""
		for _, group := range match[1:] {
			if group != "" {
				value = group
				break
			}
		}
		if isLikelyTrackingImageURL(value) {
			continue
		}
		if resolved := normalizeResolvedURL(baseURL, value); resolved != "" {
			urls = appendUnique(urls, resolved)
		}
	}
	return urls
}

func walkStructuredResourceContext(value any, inheritedKind, baseURL string, images, audios map[string]*ResourceContext) {
	switch item := value.(type) {
	case []any:
		for _, child := range item {
			walkStructuredResourceContext(child, inheritedKind, baseURL, images, audios)
		}
	case map[string]any:
		kind := inheritedKind
		if typeValue, ok := item["@type"]; ok {
			typeName := strings.ToLower(fmt.Sprint(typeValue))
			switch {
			case strings.Contains(typeName, "imageobject"):
				kind = "image"
			case strings.Contains(typeName, "audioobject"):
				kind = "audio"
			}
		}
		if kind == "image" || kind == "audio" {
			detail := ResourceContext{
				Name: firstStructuredString(item, "name", "headline"),
				Description: firstStructuredString(item, "description"),
				Alt: firstStructuredString(item, "alt", "alternateName"),
				Title: firstStructuredString(item, "title"),
				Caption: firstStructuredString(item, "caption"),
				Element: "json-ld",
			}
			for _, key := range []string{"url", "contentUrl", "content_url"} {
				if rawURL, ok := item[key].(string); ok {
					resolved := normalizeResolvedURL(baseURL, rawURL)
					if kind == "image" {
						mergeResourceContext(images[resolved], detail)
					} else {
						mergeResourceContext(audios[resolved], detail)
					}
				}
			}
		}
		for key, child := range item {
			switch strings.ToLower(key) {
			case "image", "images", "thumbnail", "thumbnailurl", "thumbnail_url", "poster", "cover", "artwork":
				walkStructuredResourceContext(child, "image", baseURL, images, audios)
			case "audio", "audiourl", "audio_url", "audiofile", "audio_file", "streamurl", "stream_url":
				walkStructuredResourceContext(child, "audio", baseURL, images, audios)
			default:
				switch child.(type) {
				case map[string]any, []any:
					if kind == "" {
						walkStructuredResourceContext(child, "", baseURL, images, audios)
					}
				}
			}
		}
	}
}

func firstStructuredString(values map[string]any, keys ...string) string {
	for _, key := range keys {
		if value, ok := values[key].(string); ok {
			if value = strings.TrimSpace(value); value != "" {
				return value
			}
		}
	}
	return ""
}