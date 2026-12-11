package parser

import (
	"fmt"
	"io"
	"net/url"
	"regexp"
	"strings"

	"github.com/PuerkitoBio/goquery"
)

// PageData 保存解析后的网页内容。
type PageData struct {
	URL         string   `json:"url"`
	Title       string   `json:"title"`
	Description string   `json:"description"`
	Text        string   `json:"text"`
	Links       []string `json:"links"`
	Images      []string `json:"images"`
	Audios      []string `json:"audios"`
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
		addEmbeddedAudioURLs(&result.Audios, pageURL, s.Text())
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
		switch key {
		case "og:image", "og:image:url", "twitter:image":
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

	for _, css := range cssContents {
		addCSSURLs(&result.Images, pageURL, css)
	}

	// 正文提取前移除脚本、导航、页脚、侧栏及常见非正文区域。
	doc.Find("script, style, noscript, template, nav, footer, header, aside, [role='navigation'], [role='contentinfo'], [aria-hidden='true'], [hidden], .navbar, .navigation, .menu, .sidebar, .footer, .header, .cookie-banner, .modal, .popup").Remove()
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
func addAudioURLList(items *[]string, baseURL, value string) {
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
	if value == "" {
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
	"article", "main", "[role='main']", "#main-content", "#content", "#article", "#article-body",
	".main-content", ".article-content", ".article-body", ".post-content", ".post-body", ".entry-content", ".markdown-body",
}

var boilerplatePattern = regexp.MustCompile(`(?i)(^|[-_\s])(nav|navbar|navigation|menu|sidebar|side-bar|footer|header|breadcrumb|breadcrumbs|cookie|consent|popup|modal|advert|advertisement|ads|social-share|share-buttons|related-posts|recommendations|comments?)([-_\s]|$)`)

func isBoilerplateElement(s *goquery.Selection) bool {
	if _, hidden := s.Attr("hidden"); hidden {
		return true
	}
	for _, attr := range []string{"id", "class"} {
		if value, exists := s.Attr(attr); exists && boilerplatePattern.MatchString(value) {
			return true
		}
	}
	return false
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
	if text == "" {
		return -1
	}
	score := len([]rune(text))
	score += candidate.Find("p").Length() * 80
	score += candidate.Find("h1, h2, h3, h4, h5, h6").Length() * 100
	score += candidate.Find("li").Length() * 20
	linkText := normalizeText(candidate.Find("a").Text())
	if len(text) > 0 && len(linkText) > len(text)/2 {
		score -= len([]rune(text)) / 2
	}
	tag := goquery.NodeName(candidate)
	switch tag {
	case "article":
		score += 500
	case "main":
		score += 450
	}
	if role, _ := candidate.Attr("role"); strings.EqualFold(role, "main") {
		score += 400
	}
	if id, _ := candidate.Attr("id"); id != "" {
		if strings.Contains(strings.ToLower(id), "content") || strings.Contains(strings.ToLower(id), "article") {
			score += 250
		}
	}
	return score
}

func extractMainText(doc *goquery.Document) string {
	root := selectMainContent(doc)
	if root.Length() == 0 {
		return ""
	}

	var lines []string
	root.Find("h1, h2, h3, h4, h5, h6, p, li, blockquote, pre").Each(func(_ int, s *goquery.Selection) {
		// 忽略嵌套列表项及列表项内部段落，避免同一段内容重复输出。
		tag := goquery.NodeName(s)
		if tag == "li" && s.Parents().Filter("li").Length() > 0 {
			return
		}
		if tag == "p" && s.Parents().Filter("li").Length() > 0 {
			return
		}
		text := normalizeText(s.Text())
		if text == "" {
			return
		}
		switch tag {
		case "h1":
			text = "# " + text
		case "h2":
			text = "## " + text
		case "h3":
			text = "### " + text
		case "h4", "h5", "h6":
			text = "#### " + text
		case "li":
			text = "- " + text
		case "blockquote":
			text = "> " + text
		}
		lines = append(lines, text)
	})
	if len(lines) > 0 {
		return strings.Join(lines, "\n\n")
	}
	return normalizeText(root.Text())
}

func addResourceURLs(items *[]string, baseURL, rawURL string) {
	rawURL = strings.TrimSpace(rawURL)
	if rawURL == "" {
		return
	}
	if absolute := resolveURL(baseURL, rawURL); absolute != "" {
		// URL fragments are client-side identifiers and are never sent in HTTP requests.
		// Remove them so the same media file referenced with different fragments is
		// collected only once. Keep query strings because they may select distinct files.
		if parsed, err := url.Parse(absolute); err == nil {
			parsed.Fragment = ""
			parsed.RawFragment = ""
			absolute = parsed.String()
		}
		*items = appendUnique(*items, absolute)
	}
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

var trackingImagePattern = regexp.MustCompile(`(?i)(?:^|/)(?:pixel|tracking|tracker|beacon|spacer|blank|1x1)(?:[-_.](?:tracking|tracker|beacon|pixel|[0-9]+x[0-9]+))*\.(?:avif|bmp|gif|png|jpe?g|svg|webp)package parser

import (
	"fmt"
	"io"
	"net/url"
	"regexp"
	"strings"

	"github.com/PuerkitoBio/goquery"
)

// PageData 保存解析后的网页内容。
type PageData struct {
	URL         string   `json:"url"`
	Title       string   `json:"title"`
	Description string   `json:"description"`
	Text        string   `json:"text"`
	Links       []string `json:"links"`
	Images      []string `json:"images"`
	Audios      []string `json:"audios"`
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
		addEmbeddedAudioURLs(&result.Audios, pageURL, s.Text())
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
		switch key {
		case "og:image", "og:image:url", "twitter:image":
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

	for _, css := range cssContents {
		addCSSURLs(&result.Images, pageURL, css)
	}

	// 正文提取前移除脚本、导航、页脚、侧栏及常见非正文区域。
	doc.Find("script, style, noscript, template, nav, footer, header, aside, [role='navigation'], [role='contentinfo'], [aria-hidden='true'], [hidden], .navbar, .navigation, .menu, .sidebar, .footer, .header, .cookie-banner, .modal, .popup").Remove()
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
func addAudioURLList(items *[]string, baseURL, value string) {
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
	if value == "" {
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
	"article", "main", "[role='main']", "#main-content", "#content", "#article", "#article-body",
	".main-content", ".article-content", ".article-body", ".post-content", ".post-body", ".entry-content", ".markdown-body",
}

var boilerplatePattern = regexp.MustCompile(`(?i)(^|[-_\s])(nav|navbar|navigation|menu|sidebar|side-bar|footer|header|breadcrumb|breadcrumbs|cookie|consent|popup|modal|advert|advertisement|ads|social-share|share-buttons|related-posts|recommendations|comments?)([-_\s]|$)`)

func isBoilerplateElement(s *goquery.Selection) bool {
	if _, hidden := s.Attr("hidden"); hidden {
		return true
	}
	for _, attr := range []string{"id", "class"} {
		if value, exists := s.Attr(attr); exists && boilerplatePattern.MatchString(value) {
			return true
		}
	}
	return false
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
	if text == "" {
		return -1
	}
	score := len([]rune(text))
	score += candidate.Find("p").Length() * 80
	score += candidate.Find("h1, h2, h3, h4, h5, h6").Length() * 100
	score += candidate.Find("li").Length() * 20
	linkText := normalizeText(candidate.Find("a").Text())
	if len(text) > 0 && len(linkText) > len(text)/2 {
		score -= len([]rune(text)) / 2
	}
	tag := goquery.NodeName(candidate)
	switch tag {
	case "article":
		score += 500
	case "main":
		score += 450
	}
	if role, _ := candidate.Attr("role"); strings.EqualFold(role, "main") {
		score += 400
	}
	if id, _ := candidate.Attr("id"); id != "" {
		if strings.Contains(strings.ToLower(id), "content") || strings.Contains(strings.ToLower(id), "article") {
			score += 250
		}
	}
	return score
}

func extractMainText(doc *goquery.Document) string {
	root := selectMainContent(doc)
	if root.Length() == 0 {
		return ""
	}

	var lines []string
	root.Find("h1, h2, h3, h4, h5, h6, p, li, blockquote, pre").Each(func(_ int, s *goquery.Selection) {
		// 忽略嵌套列表项及列表项内部段落，避免同一段内容重复输出。
		tag := goquery.NodeName(s)
		if tag == "li" && s.Parents().Filter("li").Length() > 0 {
			return
		}
		if tag == "p" && s.Parents().Filter("li").Length() > 0 {
			return
		}
		text := normalizeText(s.Text())
		if text == "" {
			return
		}
		switch tag {
		case "h1":
			text = "# " + text
		case "h2":
			text = "## " + text
		case "h3":
			text = "### " + text
		case "h4", "h5", "h6":
			text = "#### " + text
		case "li":
			text = "- " + text
		case "blockquote":
			text = "> " + text
		}
		lines = append(lines, text)
	})
	if len(lines) > 0 {
		return strings.Join(lines, "\n\n")
	}
	return normalizeText(root.Text())
}

func addResourceURLs(items *[]string, baseURL, rawURL string) {
	rawURL = strings.TrimSpace(rawURL)
	if rawURL == "" {
		return
	}
	if absolute := resolveURL(baseURL, rawURL); absolute != "" {
		// URL fragments are client-side identifiers and are never sent in HTTP requests.
		// Remove them so the same media file referenced with different fragments is
		// collected only once. Keep query strings because they may select distinct files.
		if parsed, err := url.Parse(absolute); err == nil {
			parsed.Fragment = ""
			parsed.RawFragment = ""
			absolute = parsed.String()
		}
		*items = appendUnique(*items, absolute)
	}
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

)
var trackingEndpointPattern = regexp.MustCompile(`(?i)(?:^|/)(?:pixel|tracking|tracker|beacon|spacer|blank|1x1)package parser

import (
	"fmt"
	"io"
	"net/url"
	"regexp"
	"strings"

	"github.com/PuerkitoBio/goquery"
)

// PageData 保存解析后的网页内容。
type PageData struct {
	URL         string   `json:"url"`
	Title       string   `json:"title"`
	Description string   `json:"description"`
	Text        string   `json:"text"`
	Links       []string `json:"links"`
	Images      []string `json:"images"`
	Audios      []string `json:"audios"`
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
		addEmbeddedAudioURLs(&result.Audios, pageURL, s.Text())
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
		switch key {
		case "og:image", "og:image:url", "twitter:image":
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

	for _, css := range cssContents {
		addCSSURLs(&result.Images, pageURL, css)
	}

	// 正文提取前移除脚本、导航、页脚、侧栏及常见非正文区域。
	doc.Find("script, style, noscript, template, nav, footer, header, aside, [role='navigation'], [role='contentinfo'], [aria-hidden='true'], [hidden], .navbar, .navigation, .menu, .sidebar, .footer, .header, .cookie-banner, .modal, .popup").Remove()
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
func addAudioURLList(items *[]string, baseURL, value string) {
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
	if value == "" {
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
	"article", "main", "[role='main']", "#main-content", "#content", "#article", "#article-body",
	".main-content", ".article-content", ".article-body", ".post-content", ".post-body", ".entry-content", ".markdown-body",
}

var boilerplatePattern = regexp.MustCompile(`(?i)(^|[-_\s])(nav|navbar|navigation|menu|sidebar|side-bar|footer|header|breadcrumb|breadcrumbs|cookie|consent|popup|modal|advert|advertisement|ads|social-share|share-buttons|related-posts|recommendations|comments?)([-_\s]|$)`)

func isBoilerplateElement(s *goquery.Selection) bool {
	if _, hidden := s.Attr("hidden"); hidden {
		return true
	}
	for _, attr := range []string{"id", "class"} {
		if value, exists := s.Attr(attr); exists && boilerplatePattern.MatchString(value) {
			return true
		}
	}
	return false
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
	if text == "" {
		return -1
	}
	score := len([]rune(text))
	score += candidate.Find("p").Length() * 80
	score += candidate.Find("h1, h2, h3, h4, h5, h6").Length() * 100
	score += candidate.Find("li").Length() * 20
	linkText := normalizeText(candidate.Find("a").Text())
	if len(text) > 0 && len(linkText) > len(text)/2 {
		score -= len([]rune(text)) / 2
	}
	tag := goquery.NodeName(candidate)
	switch tag {
	case "article":
		score += 500
	case "main":
		score += 450
	}
	if role, _ := candidate.Attr("role"); strings.EqualFold(role, "main") {
		score += 400
	}
	if id, _ := candidate.Attr("id"); id != "" {
		if strings.Contains(strings.ToLower(id), "content") || strings.Contains(strings.ToLower(id), "article") {
			score += 250
		}
	}
	return score
}

func extractMainText(doc *goquery.Document) string {
	root := selectMainContent(doc)
	if root.Length() == 0 {
		return ""
	}

	var lines []string
	root.Find("h1, h2, h3, h4, h5, h6, p, li, blockquote, pre").Each(func(_ int, s *goquery.Selection) {
		// 忽略嵌套列表项及列表项内部段落，避免同一段内容重复输出。
		tag := goquery.NodeName(s)
		if tag == "li" && s.Parents().Filter("li").Length() > 0 {
			return
		}
		if tag == "p" && s.Parents().Filter("li").Length() > 0 {
			return
		}
		text := normalizeText(s.Text())
		if text == "" {
			return
		}
		switch tag {
		case "h1":
			text = "# " + text
		case "h2":
			text = "## " + text
		case "h3":
			text = "### " + text
		case "h4", "h5", "h6":
			text = "#### " + text
		case "li":
			text = "- " + text
		case "blockquote":
			text = "> " + text
		}
		lines = append(lines, text)
	})
	if len(lines) > 0 {
		return strings.Join(lines, "\n\n")
	}
	return normalizeText(root.Text())
}

func addResourceURLs(items *[]string, baseURL, rawURL string) {
	rawURL = strings.TrimSpace(rawURL)
	if rawURL == "" {
		return
	}
	if absolute := resolveURL(baseURL, rawURL); absolute != "" {
		// URL fragments are client-side identifiers and are never sent in HTTP requests.
		// Remove them so the same media file referenced with different fragments is
		// collected only once. Keep query strings because they may select distinct files.
		if parsed, err := url.Parse(absolute); err == nil {
			parsed.Fragment = ""
			parsed.RawFragment = ""
			absolute = parsed.String()
		}
		*items = appendUnique(*items, absolute)
	}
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

)
var placeholderImagePattern = regexp.MustCompile(`(?i)(?:^|/)placeholder(?:[-_.][^/]*)?\.(?:avif|bmp|gif|png|jpe?g|svg|webp)package parser

import (
	"fmt"
	"io"
	"net/url"
	"regexp"
	"strings"

	"github.com/PuerkitoBio/goquery"
)

// PageData 保存解析后的网页内容。
type PageData struct {
	URL         string   `json:"url"`
	Title       string   `json:"title"`
	Description string   `json:"description"`
	Text        string   `json:"text"`
	Links       []string `json:"links"`
	Images      []string `json:"images"`
	Audios      []string `json:"audios"`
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
		addEmbeddedAudioURLs(&result.Audios, pageURL, s.Text())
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
		switch key {
		case "og:image", "og:image:url", "twitter:image":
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

	for _, css := range cssContents {
		addCSSURLs(&result.Images, pageURL, css)
	}

	// 正文提取前移除脚本、导航、页脚、侧栏及常见非正文区域。
	doc.Find("script, style, noscript, template, nav, footer, header, aside, [role='navigation'], [role='contentinfo'], [aria-hidden='true'], [hidden], .navbar, .navigation, .menu, .sidebar, .footer, .header, .cookie-banner, .modal, .popup").Remove()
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
func addAudioURLList(items *[]string, baseURL, value string) {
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
	if value == "" {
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
	"article", "main", "[role='main']", "#main-content", "#content", "#article", "#article-body",
	".main-content", ".article-content", ".article-body", ".post-content", ".post-body", ".entry-content", ".markdown-body",
}

var boilerplatePattern = regexp.MustCompile(`(?i)(^|[-_\s])(nav|navbar|navigation|menu|sidebar|side-bar|footer|header|breadcrumb|breadcrumbs|cookie|consent|popup|modal|advert|advertisement|ads|social-share|share-buttons|related-posts|recommendations|comments?)([-_\s]|$)`)

func isBoilerplateElement(s *goquery.Selection) bool {
	if _, hidden := s.Attr("hidden"); hidden {
		return true
	}
	for _, attr := range []string{"id", "class"} {
		if value, exists := s.Attr(attr); exists && boilerplatePattern.MatchString(value) {
			return true
		}
	}
	return false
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
	if text == "" {
		return -1
	}
	score := len([]rune(text))
	score += candidate.Find("p").Length() * 80
	score += candidate.Find("h1, h2, h3, h4, h5, h6").Length() * 100
	score += candidate.Find("li").Length() * 20
	linkText := normalizeText(candidate.Find("a").Text())
	if len(text) > 0 && len(linkText) > len(text)/2 {
		score -= len([]rune(text)) / 2
	}
	tag := goquery.NodeName(candidate)
	switch tag {
	case "article":
		score += 500
	case "main":
		score += 450
	}
	if role, _ := candidate.Attr("role"); strings.EqualFold(role, "main") {
		score += 400
	}
	if id, _ := candidate.Attr("id"); id != "" {
		if strings.Contains(strings.ToLower(id), "content") || strings.Contains(strings.ToLower(id), "article") {
			score += 250
		}
	}
	return score
}

func extractMainText(doc *goquery.Document) string {
	root := selectMainContent(doc)
	if root.Length() == 0 {
		return ""
	}

	var lines []string
	root.Find("h1, h2, h3, h4, h5, h6, p, li, blockquote, pre").Each(func(_ int, s *goquery.Selection) {
		// 忽略嵌套列表项及列表项内部段落，避免同一段内容重复输出。
		tag := goquery.NodeName(s)
		if tag == "li" && s.Parents().Filter("li").Length() > 0 {
			return
		}
		if tag == "p" && s.Parents().Filter("li").Length() > 0 {
			return
		}
		text := normalizeText(s.Text())
		if text == "" {
			return
		}
		switch tag {
		case "h1":
			text = "# " + text
		case "h2":
			text = "## " + text
		case "h3":
			text = "### " + text
		case "h4", "h5", "h6":
			text = "#### " + text
		case "li":
			text = "- " + text
		case "blockquote":
			text = "> " + text
		}
		lines = append(lines, text)
	})
	if len(lines) > 0 {
		return strings.Join(lines, "\n\n")
	}
	return normalizeText(root.Text())
}

func addResourceURLs(items *[]string, baseURL, rawURL string) {
	rawURL = strings.TrimSpace(rawURL)
	if rawURL == "" {
		return
	}
	if absolute := resolveURL(baseURL, rawURL); absolute != "" {
		// URL fragments are client-side identifiers and are never sent in HTTP requests.
		// Remove them so the same media file referenced with different fragments is
		// collected only once. Keep query strings because they may select distinct files.
		if parsed, err := url.Parse(absolute); err == nil {
			parsed.Fragment = ""
			parsed.RawFragment = ""
			absolute = parsed.String()
		}
		*items = appendUnique(*items, absolute)
	}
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

)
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
	for _, item := range items {
		if item == value {
			return items
		}
	}
	return append(items, value)
}

